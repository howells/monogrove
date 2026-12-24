import Foundation
import AppKit
import SwiftUI
import XCTest
@testable import Monogrove

@MainActor
final class PerformanceTests: XCTestCase {
    private struct PerformanceAck: Codable, Sendable {
        let value: String
    }

    private actor ProgressRecorder {
        private var delivered = 0
        private var ordered = true
        private var lastDone = 0
        private var publications: [(Int, Int)] = []
        private let started = Date.timeIntervalSinceReferenceDate

        func recordDelivery(_ event: DesktopEvent) throws {
            guard event.name == "loadProgress" else { return }
            let progress = try event.payload.decode(LoadProgress.self)
            delivered += 1
            ordered = ordered && progress.done == lastDone + 1
            lastDone = progress.done
        }

        func recordPublication(_ progress: LoadProgress) {
            publications.append((progress.done, progress.total))
        }

        func result() -> (delivered: Int, ordered: Bool, lastDone: Int, publications: Int, elapsed: TimeInterval) {
            (delivered, ordered, lastDone, publications.count, Date.timeIntervalSinceReferenceDate - started)
        }
    }

    func testTwentyThousandProgressEventsStayAtTenHertzAndKeepFinalTotal() {
        var limiter = ProgressRateLimiter(maximumHertz: 10)
        var publications: [(Int, Int)] = []
        for done in 0..<20_000 {
            let total = 20_000
            let now = Double(done) / 1_000
            if limiter.shouldPublish(done: done, total: total, now: now) {
                publications.append((done, total))
            }
        }
        if limiter.shouldPublish(done: 20_000, total: 20_000, now: 20) {
            publications.append((20_000, 20_000))
        }

        XCTAssertLessThanOrEqual(publications.count, 202)
        XCTAssertEqual(publications.first?.0, 0)
        XCTAssertEqual(publications.last?.0, 20_000)
        XCTAssertEqual(publications.last?.1, 20_000)
    }

    func testLargeSnapshotSearchAndSelectionP95StayBelowFiftyMilliseconds() throws {
        let snapshot = try makeLargeSnapshot(packageCount: 2_500, advisorySummaryBytes: 8)
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = snapshot
        coordinator.selection.showOnlyOutdated = false
        var samples: [TimeInterval] = []

        for index in 0..<100 {
            let expected = String(format: "package-%05d", (index * 23) % 2_500)
            let started = CFAbsoluteTimeGetCurrent()
            coordinator.setPackageSearch(expected)
            let matches = coordinator.filteredPackages
            coordinator.selectPackage(matches.first?.id)
            samples.append(CFAbsoluteTimeGetCurrent() - started)
            XCTAssertEqual(matches.map(\.name), [expected])
        }

        samples.sort()
        let p95 = samples[min(Int(Double(samples.count) * 0.95), samples.count - 1)]
        XCTAssertLessThan(p95, 0.05)
    }

    func testTenThousandProjectPickerSearchesStayBelowFiftyMillisecondsP95() {
        let projects = (0..<10_000).map { index in
            let root = "/workspace/mono-\(index / 20)"
            return ProjectListing(
                name: String(format: "mono-%04d/apps/project-%05d", index / 20, index),
                path: "\(root)/apps/project-\(index)",
                packageManager: "pnpm",
                monorepoRoot: root,
                isMonorepoRoot: false,
                group: "Sites"
            )
        }
        let searchIndex = ProjectPickerSearchIndex(projects: projects)
        var samples: [TimeInterval] = []
        for index in 0..<100 {
            let query = String(format: "project-%05d", index * 97)
            let started = CFAbsoluteTimeGetCurrent()
            let matches = searchIndex.filter(query: query)
            samples.append(CFAbsoluteTimeGetCurrent() - started)
            XCTAssertFalse(matches.isEmpty)
        }
        samples.sort()
        let p95 = samples[min(Int(Double(samples.count) * 0.95), samples.count - 1)]
        XCTAssertLessThan(p95, 0.05)
    }

    func testFirstPackageRowAppearsWithinTwoHundredMilliseconds() throws {
        let snapshot = try makeLargeSnapshot(packageCount: 2_500, advisorySummaryBytes: 8)
        let hostingView = NSHostingView(
            rootView: PackageTableView(
                packages: snapshot.packages,
                selectedID: .constant(snapshot.packages.first?.id)
            )
        )
        hostingView.frame = NSRect(x: 0, y: 0, width: 280, height: 700)

        let started = CFAbsoluteTimeGetCurrent()
        hostingView.layoutSubtreeIfNeeded()
        guard let table = descendant(of: NSTableView.self, in: hostingView) else {
            return XCTFail("PackageTableView did not publish an NSTableView")
        }
        let firstRow = table.view(atColumn: 0, row: 0, makeIfNecessary: true)
        let elapsed = CFAbsoluteTimeGetCurrent() - started

        XCTAssertEqual(table.numberOfRows, 2_500)
        XCTAssertNotNil(firstRow)
        XCTAssertLessThan(elapsed, 0.2)
    }

    func testSnapshotPublicationMaterializesFirstWorkspaceRowWithinTwoHundredMilliseconds() throws {
        let snapshot = try makeLargeSnapshot(packageCount: 2_500, advisorySummaryBytes: 8)
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.phase = .loading
        let hostingView = NSHostingView(
            rootView: RootView(coordinator: coordinator)
                .environment(MonogroveTheme())
        )
        hostingView.frame = NSRect(x: 0, y: 0, width: 1_280, height: 820)
        hostingView.layoutSubtreeIfNeeded()

        let publicationStarted = CFAbsoluteTimeGetCurrent()
        coordinator.workspace.snapshot = snapshot
        coordinator.workspace.phase = .ready
        coordinator.selection.showOnlyOutdated = false
        _ = coordinator.selection.selectInitialPackage(from: snapshot.packages)
        let publicationElapsed = CFAbsoluteTimeGetCurrent() - publicationStarted
        XCTAssertLessThan(publicationElapsed, 0.016)

        let visibleStarted = CFAbsoluteTimeGetCurrent()
        let deadline = visibleStarted + 0.2
        var packageTable: NSTableView?
        repeat {
            hostingView.layoutSubtreeIfNeeded()
            RunLoop.main.run(until: Date().addingTimeInterval(0.001))
            packageTable = descendantTable(label: "Packages", in: hostingView)
        } while (packageTable?.numberOfRows ?? 0) == 0
            && CFAbsoluteTimeGetCurrent() < deadline

        XCTAssertEqual(packageTable?.numberOfRows, 2_500)
        XCTAssertNotNil(packageTable?.view(atColumn: 0, row: 0, makeIfNecessary: true))
        XCTAssertLessThan(CFAbsoluteTimeGetCurrent() - visibleStarted, 0.2)
    }

    func testReleaseTenMegabyteDecodeAndMainActorPublicationBudgets() async throws {
#if DEBUG
        throw XCTSkip("This performance gate runs in Release configuration.")
#else
        let client = try performanceClient(mode: "large-snapshot")
        let productionSnapshot: Snapshot = try await client.request(.bootstrap, params: EmptyParams())
        await client.stop()
        XCTAssertGreaterThanOrEqual(
            productionSnapshot.packages.first?.advisories?.first?.summary.utf8.count ?? 0,
            10_000_000,
            "The 10 MB fixture must traverse CoreClient's real pipe, framer, router, and typed decoder."
        )

        let requestID = UUID()
        let snapshotData = try makeLargeSnapshotData(
            packageCount: 1,
            advisorySummaryBytes: 10_100_000
        )
        var frame = Data("{\"id\":\"\(requestID.uuidString)\",\"result\":".utf8)
        frame.append(snapshotData)
        frame.append(Data("}".utf8))
        let measurements = try await Task.detached(priority: .userInitiated) {
            var samples: [TimeInterval] = []
            var decoded: Snapshot?
            for _ in 0..<20 {
                let started = CFAbsoluteTimeGetCurrent()
                guard case .response(let routedID, _) = try ProtocolFrame.decodeStrict(from: frame) else {
                    throw CoreClientError.invalidFrame("Large fixture did not route as a response.")
                }
                decoded = try CoreClient.decodeTypedResponse(
                    from: frame,
                    expectedID: routedID,
                    as: Snapshot.self
                )
                samples.append(CFAbsoluteTimeGetCurrent() - started)
            }
            return (samples, decoded)
        }.value
        let samples = measurements.0.sorted()
        let decoded = measurements.1
        let p95 = samples[min(Int(Double(samples.count) * 0.95), samples.count - 1)]
        XCTAssertLessThan(p95, 0.1, "10 MB production decode p95 exceeded 100 ms")

        let state = WorkspaceState()
        let publicationStarted = CFAbsoluteTimeGetCurrent()
        state.snapshot = decoded
        let publication = CFAbsoluteTimeGetCurrent() - publicationStarted
        XCTAssertLessThan(publication, 0.016, "Main-actor publication exceeded one frame")
#endif
    }

    func testTwentyThousandEventsTraverseCoreClientInOrderAndKeepFinalTotal() async throws {
        let client = try performanceClient(mode: "progress-burst")
        let recorder = ProgressRecorder()
        let coalescer = ProgressEventCoalescer()
        let requestID = UUID()
        await coalescer.beginLoad(requestID: requestID)
        await client.setEventHandler { event in
            try? await recorder.recordDelivery(event)
            if case .load(let progress) = await coalescer.publishable(event) {
                await recorder.recordPublication(progress)
            }
        }

        let response: PerformanceAck = try await client.request(
            .bootstrap,
            params: EmptyParams(),
            requestID: requestID
        )
        let result = await recorder.result()
        XCTAssertEqual(response.value, "complete")
        XCTAssertEqual(result.delivered, 20_000)
        XCTAssertTrue(result.ordered)
        XCTAssertEqual(result.lastDone, 20_000)
        XCTAssertLessThanOrEqual(result.publications, Int(ceil(result.elapsed * 12)) + 2)
        await coalescer.finishLoad(requestID: requestID)
        await client.stop()
    }

    private func makeLargeSnapshot(packageCount: Int, advisorySummaryBytes: Int) throws -> Snapshot {
        try JSONDecoder().decode(
            Snapshot.self,
            from: makeLargeSnapshotData(
                packageCount: packageCount,
                advisorySummaryBytes: advisorySummaryBytes
            )
        )
    }

    private func makeLargeSnapshotData(packageCount: Int, advisorySummaryBytes: Int) throws -> Data {
        let summary = String(repeating: "x", count: advisorySummaryBytes)
        let packages: [[String: Any]] = (0..<packageCount).map { index in
            [
                "name": String(format: "package-%05d", index),
                "latestVersion": "2.0.0",
                "projectCount": 5,
                "isInternal": false,
                "worstSeverity": "major",
                "versionSpread": [[
                    "version": "1.0.0",
                    "source": "lockfile",
                    "projects": ["alpha", "beta"],
                    "severity": "major"
                ]],
                "advisories": [[
                    "id": "GHSA-\(index)",
                    "summary": summary,
                    "severity": "HIGH",
                    "url": "https://github.com/advisories/GHSA-\(index)"
                ]]
            ]
        }
        let snapshot: [String: Any] = [
            "rootDir": "/Users/example/Sites",
            "stats": [
                "totalProjects": 827,
                "totalDependencies": 12_500,
                "uniqueDependencies": packageCount,
                "currentCount": 0,
                "patchCount": 0,
                "minorCount": 0,
                "majorCount": packageCount,
                "criticalCount": 0,
                "scanTimeMs": 3_000
            ],
            "packages": packages,
            "projects": [],
            "availableProjects": [],
            "projectFilter": [],
            "registryErrors": 0,
            "advisoryErrors": 0
        ]
        return try JSONSerialization.data(withJSONObject: snapshot)
    }

    private func performanceClient(mode: String, expectedRequests: Int = 1) throws -> CoreClient {
        CoreClient(
            executableURL: try adversarialHelperURL(),
            environment: [
                "ADVERSARIAL_MODE": mode,
                "EXPECTED_REQUESTS": String(expectedRequests)
            ]
        )
    }

    private func descendant<View: NSView>(
        of type: View.Type,
        in root: NSView
    ) -> View? {
        if let match = root as? View {
            return match
        }
        for child in root.subviews {
            if let match = descendant(of: type, in: child) {
                return match
            }
        }
        return nil
    }

    private func descendantTable(label: String, in root: NSView) -> NSTableView? {
        if let table = root as? NSTableView,
           table.accessibilityLabel() == label {
            return table
        }
        for child in root.subviews {
            if let match = descendantTable(label: label, in: child) {
                return match
            }
        }
        return nil
    }

    private func adversarialHelperURL() throws -> URL {
        var directory = Bundle(for: Self.self).bundleURL.deletingLastPathComponent()
        for _ in 0..<6 {
            let candidate = directory.appending(path: "AdversarialHelper")
            if FileManager.default.isExecutableFile(atPath: candidate.path(percentEncoded: false)) {
                return candidate
            }
            directory.deleteLastPathComponent()
        }
        throw CocoaError(.fileNoSuchFile)
    }
}
