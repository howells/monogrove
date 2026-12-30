import Darwin
import Foundation
import XCTest
@testable import Monogrove

private struct EchoResponse: Codable, Equatable, Sendable {
    let value: String
}

private actor DesktopEventRecorder {
    private var events: [DesktopEvent] = []

    func append(_ event: DesktopEvent) {
        events.append(event)
    }

    func loadProgressEvents() -> [LoadProgress] {
        events.compactMap { event in
            guard event.name == "loadProgress" else { return nil }
            return try? event.payload.decode(LoadProgress.self)
        }
    }
}

/// The fake helper built beside the tests.
func adversarialHelperURL() throws -> URL {
    var directory = Bundle(for: CoreClientTests.self).bundleURL.deletingLastPathComponent()
    for _ in 0..<6 {
        let candidate = directory.appending(path: "AdversarialHelper")
        if FileManager.default.isExecutableFile(atPath: candidate.path(percentEncoded: false)) {
            return candidate
        }
        directory.deleteLastPathComponent()
    }
    throw CocoaError(.fileNoSuchFile)
}

final class CoreClientTests: XCTestCase {
    func testFragmentedFrameIsReassembled() async throws {
        let client = try makeClient(mode: "fragmented")
        let result: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())
        XCTAssertEqual(result, EchoResponse(value: "bootstrap"))
        await client.stop()
    }

    func testCoalescedFramesResolveIndependentRequests() async throws {
        let client = try makeClient(mode: "coalesced")
        let eventReceived = expectation(description: "coalesced event")
        await client.setEventHandler { event in
            if event.name == "loadProgress" {
                eventReceived.fulfill()
            }
        }
        let value: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())
        XCTAssertEqual(value.value, "bootstrap")
        await fulfillment(of: [eventReceived], timeout: 1)
        await client.stop()
    }

    func testReverseOrderResolvesFiftyConcurrentIDsExactlyOnce() async throws {
        let client = try makeClient(mode: "reverse", expected: 50)
        let values = try await withThrowingTaskGroup(of: EchoResponse.self) { group in
            for _ in 0..<50 {
                group.addTask {
                    try await client.request(.bootstrap, params: EmptyParams())
                }
            }
            return try await group.reduce(into: []) { $0.append($1) }
        }
        XCTAssertEqual(values.count, 50)
        XCTAssertTrue(values.allSatisfy { $0.value == "bootstrap" })
        await client.stop()
    }

    func testMalformedFrameFailsRequest() async throws {
        let client = try makeClient(mode: "malformed")
        do {
            let _: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())
            XCTFail("Expected malformed-frame failure")
        } catch let error as CoreClientError {
            guard case .invalidFrame = error else {
                return XCTFail("Unexpected error: \(error)")
            }
        }
        await client.stop()
    }

    func testOversizedFrameFailsBeforeDecode() async throws {
        let client = try makeClient(mode: "oversized", frameLimit: 1_024)
        do {
            let _: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())
            XCTFail("Expected frame-too-large failure")
        } catch let error as CoreClientError {
            XCTAssertEqual(error, .frameTooLarge)
        }
        await client.stop()
    }

    func testMidFrameExitFailsPendingRequest() async throws {
        let client = try makeClient(mode: "midframe")
        do {
            let _: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())
            XCTFail("Expected helper exit")
        } catch let error as CoreClientError {
            switch error {
            case .invalidFrame, .helperExited: break
            default: XCTFail("Unexpected error: \(error)")
            }
        }
        await client.stop()
    }

    func testCleanEOFBeforeResponseFailsPendingRequestWithoutProcessStateCrash() async throws {
        let client = try makeClient(mode: "exit-without-frame")
        do {
            let _: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())
            XCTFail("Expected helper exit")
        } catch let error as CoreClientError {
            guard case .helperExited(let status) = error else {
                return XCTFail("Unexpected error: \(error)")
            }
            XCTAssertTrue(status == 7 || status == -1)
        }
        await client.stop()
    }

    func testTaskCancellationResolvesContinuation() async throws {
        let client = try makeClient(mode: "delayed")
        let task = Task {
            let value: EchoResponse = try await client.request(.load, params: EmptyParams())
            return value
        }
        try await Task.sleep(for: .milliseconds(20))
        task.cancel()
        do {
            _ = try await task.value
            XCTFail("Expected cancellation")
        } catch is CancellationError {
            // Expected.
        }
        await client.stop()
    }

    func testCancellationOfNonLoadRequestAwaitsTerminalResponse() async throws {
        let client = try makeClient(mode: "delayed")
        let task = Task {
            let value: EchoResponse = try await client.request(.runUpdate, params: EmptyParams())
            return value
        }
        try await Task.sleep(for: .milliseconds(20))
        task.cancel()

        let value = try await task.value
        XCTAssertEqual(value, EchoResponse(value: "runUpdate"))
        await client.stop()
    }

    func testDelayedResponseWithHeavyStderrDoesNotDeadlock() async throws {
        let client = try makeClient(mode: "heavy-stderr-delayed")
        let request = Task {
            let value: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())
            return value
        }
        let finished = expectation(description: "response after draining heavy stderr")
        Task {
            _ = await request.result
            finished.fulfill()
        }

        await fulfillment(of: [finished], timeout: 3)
        await client.stop()
        let value = try await request.value
        XCTAssertEqual(value, EchoResponse(value: "bootstrap"))
    }

    func testRestartRejectsOldEpochAndDoesNotReplay() async throws {
        let client = try makeClient(mode: "delayed")
        let old = Task {
            let value: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())
            return value
        }
        try await Task.sleep(for: .milliseconds(20))
        try await client.restart()
        do {
            _ = try await old.value
            XCTFail("Old epoch must fail")
        } catch {
            // Expected: restart rejects pending work.
        }
        let fresh: EchoResponse = try await client.request(.installCLI, params: EmptyParams())
        XCTAssertEqual(fresh.value, "installCLI")
        await client.stop()
    }

    func testSymlinkedHelperIsRejected() async throws {
        let destination = try adversarialHelperURL()
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let link = directory.appending(path: "helper")
        try FileManager.default.createSymbolicLink(at: link, withDestinationURL: destination)
        defer { try? FileManager.default.removeItem(at: directory) }
        let client = CoreClient(executableURL: link)
        do {
            try await client.start()
            XCTFail("Expected symlink rejection")
        } catch let error as CoreClientError {
            XCTAssertEqual(error, .helperIsSymlink)
        }
    }

    func testStopWaitsForGracefulEOFExit() async throws {
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: directory) }
        let marker = directory.appending(path: "graceful-exit")
        let client = try makeClient(
            mode: "basic",
            environment: ["GRACEFUL_EXIT_MARKER": marker.path(percentEncoded: false)]
        )
        let _: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())

        let started = ContinuousClock.now
        await client.stop()
        let elapsed = started.duration(to: .now)

        XCTAssertTrue(FileManager.default.fileExists(atPath: marker.path(percentEncoded: false)))
        XCTAssertGreaterThanOrEqual(elapsed, .milliseconds(150))
        XCTAssertLessThan(elapsed, .seconds(4))
    }

    func testProtocolFailureAlsoAllowsGracefulEOFExit() async throws {
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: directory) }
        let marker = directory.appending(path: "protocol-failure-exit")
        let client = try makeClient(
            mode: "malformed",
            environment: ["GRACEFUL_EXIT_MARKER": marker.path(percentEncoded: false)]
        )

        do {
            let _: EchoResponse = try await client.request(.bootstrap, params: EmptyParams())
            XCTFail("Expected malformed-frame failure")
        } catch let error as CoreClientError {
            guard case .invalidFrame = error else {
                return XCTFail("Unexpected error: \(error)")
            }
        }

        let deadline = ContinuousClock.now.advanced(by: .seconds(4))
        while !FileManager.default.fileExists(atPath: marker.path(percentEncoded: false)),
              ContinuousClock.now < deadline {
            try await Task.sleep(for: .milliseconds(20))
        }
        XCTAssertTrue(FileManager.default.fileExists(atPath: marker.path(percentEncoded: false)))
        await client.stop()
    }

    func testRealBundledGoHelperBootstrapsWithIsolatedEnvironmentAndRestarts() async throws {
        let helper = try bundledGoHelperURL()
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: directory) }
        let client = CoreClient(
            executableURL: helper,
            environment: [
                "HOME": directory.path(percentEncoded: false),
                "XDG_CONFIG_HOME": directory.appending(path: "config").path(percentEncoded: false),
                "PATH": "/usr/bin:/bin:/usr/sbin:/sbin"
            ]
        )

        let initial = try await client.bootstrap()
        XCTAssertEqual(initial.protocolVersion, 1)
        XCTAssertTrue(initial.needsSetup)
        XCTAssertEqual(initial.rootDir, "")

        try await client.restart()
        let restarted = try await client.bootstrap()
        XCTAssertEqual(restarted.protocolVersion, initial.protocolVersion)
        XCTAssertTrue(restarted.needsSetup)
        await client.stop()
    }

    func testRealBundledGoHelperSetsRootLoadsWorkspaceAndEmitsProgress() async throws {
        let helper = try bundledGoHelperURL()
        let directory = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        let workspace = directory.appending(path: "workspace")
        let project = workspace.appending(path: "fixture")
        try FileManager.default.createDirectory(at: project, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: directory) }

        let manifest = """
        {
          "name": "fixture",
          "version": "1.0.0",
          "dependencies": {
            "@fixture/progress": "1.0.0"
          }
        }
        """
        try Data(manifest.utf8).write(to: project.appending(path: "package.json"))
        // A closed loopback port makes the registry lookup deterministic and
        // keeps this private package out of the public advisory service.
        try Data("registry=http://127.0.0.1:1\n".utf8)
            .write(to: workspace.appending(path: ".npmrc"))

        let recorder = DesktopEventRecorder()
        let client = CoreClient(
            executableURL: helper,
            environment: [
                "HOME": directory.path(percentEncoded: false),
                "XDG_CONFIG_HOME": directory.appending(path: "config").path(percentEncoded: false),
                "PATH": "/usr/bin:/bin:/usr/sbin:/sbin"
            ]
        )
        await client.setEventHandler { event in
            await recorder.append(event)
        }

        guard let resolvedWorkspace = Darwin.realpath(
            workspace.path(percentEncoded: false),
            nil
        ) else {
            return XCTFail("Could not canonicalize workspace fixture")
        }
        defer { free(resolvedWorkspace) }
        let canonicalWorkspace = String(cString: resolvedWorkspace)
        let root = try await client.setRoot(workspace.path(percentEncoded: false))
        XCTAssertEqual(root.rootDir, canonicalWorkspace)

        let snapshot = try await client.load(projectFilter: [])
        XCTAssertEqual(snapshot.rootDir, canonicalWorkspace)
        XCTAssertEqual(snapshot.stats.totalProjects, 1)
        XCTAssertTrue(snapshot.availableProjects.contains { $0.name == "fixture" })
        XCTAssertTrue(snapshot.packages.contains { $0.name == "@fixture/progress" })

        let progress = await recorder.loadProgressEvents()
        XCTAssertEqual(progress.last, LoadProgress(done: 1, total: 1))
        await client.stop()
    }

    private func makeClient(
        mode: String,
        expected: Int = 1,
        frameLimit: Int = CoreClient.maximumIncomingFrameBytes,
        environment extraEnvironment: [String: String] = [:]
    ) throws -> CoreClient {
        var environment = extraEnvironment
        environment["ADVERSARIAL_MODE"] = mode
        environment["EXPECTED_REQUESTS"] = String(expected)
        return CoreClient(
            executableURL: try adversarialHelperURL(),
            environment: environment,
            maximumIncomingFrameBytes: frameLimit
        )
    }

    private func bundledGoHelperURL() throws -> URL {
        var directory = Bundle(for: Self.self).bundleURL
        for _ in 0..<8 {
            let candidate = directory
                .appending(path: "Monogrove.app")
                .appending(path: "Contents/Resources/monogrove")
            if FileManager.default.isExecutableFile(atPath: candidate.path(percentEncoded: false)) {
                return candidate
            }
            directory.deleteLastPathComponent()
        }
        throw CocoaError(.fileNoSuchFile)
    }
}
