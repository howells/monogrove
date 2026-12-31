import CoreServices
import Foundation

/// Notices when the packages in a projects folder may have changed, because someone
/// or their agent saved a package.json or a lockfile.
enum ProjectsWatcher {
    /// The files that say which packages a project has.
    private static let names: Set<String> = [
        "package.json", "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "pnpm-workspace.yaml",
        "yarn.lock", "bun.lock", "bun.lockb"
    ]

    /// Yields after a change. Several at once, or while the last is being dealt with,
    /// count as one. Ends early only if the folder can't be watched.
    static func changes(in root: String) -> AsyncStream<Void> {
        AsyncStream(bufferingPolicy: .bufferingNewest(1)) { continuation in
            // Events name real paths, even when the folder was chosen through a link.
            guard let root = try? URL(filePath: root).resourceValues(forKeys: [.canonicalPathKey]).canonicalPath else {
                continuation.finish()
                return
            }
            let receiver = Receiver(root: root, continuation: continuation)
            var context = FSEventStreamContext(
                version: 0, info: Unmanaged.passUnretained(receiver).toOpaque(),
                retain: { info in info.map { UnsafeRawPointer(Unmanaged<Receiver>.fromOpaque($0).retain().toOpaque()) } },
                release: { info in info.map { Unmanaged<Receiver>.fromOpaque($0).release() } },
                copyDescription: nil
            )
            guard let stream = FSEventStreamCreate(
                nil,
                { _, info, count, paths, flags, _ in
                    guard let info, let paths = unsafeBitCast(paths, to: CFArray.self) as? [String] else { return }
                    let missed = (0..<count).contains { flags[$0] & FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs) != 0 }
                    Unmanaged<Receiver>.fromOpaque(info).takeUnretainedValue().receive(paths, missedSome: missed)
                },
                &context, [root] as CFArray, FSEventStreamEventId(kFSEventStreamEventIdSinceNow), 1,
                FSEventStreamCreateFlags(kFSEventStreamCreateFlagFileEvents | kFSEventStreamCreateFlagUseCFTypes)
            ) else {
                continuation.finish()
                return
            }
            FSEventStreamSetDispatchQueue(stream, DispatchQueue(label: "monogrove.projects-watcher", qos: .utility))
            let started = StartedStream(stream: stream)
            continuation.onTermination = { _ in started.stop() }
            if !FSEventStreamStart(stream) { continuation.finish() }
        }
    }

    /// Whether a path under the projects folder is one a scan reads. An install writes
    /// thousands of package.json files inside node_modules, which it doesn't.
    static func isPackageFile(_ path: String, in root: String) -> Bool {
        guard path.hasPrefix(root) else { return false }
        let parts = path.dropFirst(root.count).split(separator: "/")
        guard let name = parts.last, names.contains(String(name)) else { return false }
        return !parts.contains { $0.hasPrefix(".") || $0 == "node_modules" }
    }

    private final class Receiver: Sendable {
        let root: String
        let continuation: AsyncStream<Void>.Continuation

        init(root: String, continuation: AsyncStream<Void>.Continuation) {
            self.root = root
            self.continuation = continuation
        }

        func receive(_ paths: [String], missedSome: Bool) {
            if missedSome || paths.contains(where: { ProjectsWatcher.isPackageFile($0, in: root) }) { continuation.yield() }
        }
    }

    /// Only touched when the sequence ends, which happens once.
    private struct StartedStream: @unchecked Sendable {
        let stream: FSEventStreamRef

        func stop() {
            FSEventStreamStop(stream)
            FSEventStreamInvalidate(stream)
            FSEventStreamRelease(stream)
        }
    }
}
