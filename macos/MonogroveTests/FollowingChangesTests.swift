import Foundation
import XCTest
@testable import Monogrove

/// The list keeps up while someone, or their agent, updates the projects.
@MainActor
final class FollowingChangesTests: XCTestCase {
    private var root: URL!

    override func setUp() async throws {
        root = FileManager.default.temporaryDirectory.appending(path: "monogrove-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: root.appending(path: "alpha/node_modules/react"), withIntermediateDirectories: true)
    }

    override func tearDown() async throws {
        try FileManager.default.removeItem(at: root)
    }

    private func save(_ path: String) throws {
        try Data("{}".utf8).write(to: root.appending(path: path))
    }

    func testOnlyFilesAScanReadsCount() {
        func counts(_ path: String) -> Bool { ProjectsWatcher.isPackageFile("/Users/a/.work/" + path, in: "/Users/a/.work") }
        XCTAssertTrue(counts("shop/package.json"))
        XCTAssertTrue(counts("shop/apps/web/package.json"))
        XCTAssertTrue(counts("shop/pnpm-lock.yaml"))
        XCTAssertFalse(counts("shop/node_modules/react/package.json"))
        XCTAssertFalse(counts("shop/.next/package.json"))
        XCTAssertFalse(counts("shop/src/index.ts"))
    }

    func testAnInstallIsNoticedButNotWhatItPutsInNodeModules() async throws {
        var seen = 0
        let changes = ProjectsWatcher.changes(in: root.path(percentEncoded: false))
        let watching = Task { for await _ in changes { seen += 1 } }
        try await Task.sleep(for: .seconds(1.5))
        seen = 0
        try save("alpha/node_modules/react/package.json")
        try await Task.sleep(for: .seconds(2))
        XCTAssertEqual(seen, 0)
        try save("alpha/pnpm-lock.yaml")
        for _ in 0..<50 where seen == 0 { try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertEqual(seen, 1)
        watching.cancel()
    }

    func testAChangeWaitsForAPreviewAndLeavesWhatIsOpenAlone() async throws {
        let client = CoreClient(
            executableURL: try adversarialHelperURL(),
            environment: ["ADVERSARIAL_MODE": "ui-workflow", "UI_ROOT": root.path(percentEncoded: false)]
        )
        let coordinator = AppCoordinator(client: client)
        coordinator.isInView = { true }
        await coordinator.load()
        let first = try XCTUnwrap(coordinator.workspace.scannedAt)
        let open = try XCTUnwrap(coordinator.workspace.snapshot?.repositories.first)
        coordinator.projects.open(open, starredPackages: [])
        coordinator.choosePane(.packages)
        await coordinator.previewUpdate()
        XCTAssertNotNil(coordinator.update.plan)

        try await Task.sleep(for: .seconds(1))
        try save("alpha/package.json")
        try await Task.sleep(for: .seconds(2.5))
        XCTAssertEqual(coordinator.workspace.scannedAt, first, "a scan would throw the preview away")
        XCTAssertNotNil(coordinator.update.plan)

        coordinator.resetUpdate()
        for _ in 0..<50 where coordinator.workspace.scannedAt == first { try await Task.sleep(for: .milliseconds(100)) }
        XCTAssertNotEqual(coordinator.workspace.scannedAt, first)
        XCTAssertEqual(coordinator.workspace.phase, .ready)
        XCTAssertEqual(coordinator.projects.selectedPath, open.path)
        await client.stop()
    }
}
