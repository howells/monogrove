import AppKit
import SwiftUI
import XCTest
@testable import Monogrove

@MainActor
final class PackagesTests: XCTestCase {
    private func overview(_ filter: PackageFilter = .behind, scope: ProjectScope = .starred, query: String = "") -> PackageOverview {
        PackageOverview(snapshot: PreviewFixtures.workspace(), scope: scope, filter: filter, query: query, guidance: ["minimist", "uuid", "react-dom"])
    }

    private func page(_ name: String, scope: ProjectScope = .starred, in snapshot: Snapshot = PreviewFixtures.workspace()) throws -> PackagePage {
        try XCTUnwrap(PackagePage(name, snapshot: snapshot, scope: scope))
    }

    private func value(_ name: String, in overview: PackageOverview) -> String? {
        overview.sections.flatMap(\.rows).first { $0.name == name }?.value
    }

    // MARK: List

    func testEachPackageIsListedOnceUnderItsMostUrgentReason() {
        let overview = overview()
        XCTAssertEqual(overview.sections.map(\.title), ["Critical", "High", "Moderate", "Starred", "Major", "Minor", "Patch"])
        XCTAssertEqual(overview.sections[0].rows.map(\.name), ["form-data", "minimist"])
        XCTAssertEqual(overview.sections[3].rows.map(\.name), ["@acme/schema", "next", "typescript"])
        XCTAssertEqual(Set(overview.names).count, overview.names.count)
        XCTAssertEqual(overview.counts[.behind], overview.names.count)
        XCTAssertEqual(value("typescript", in: overview), "7")
        XCTAssertEqual(value("minimist", in: overview), "4")
        XCTAssertEqual(value("minimist", in: self.overview(scope: .all)), "17")
    }

    func testAStarredPackageWithASecurityProblemStaysWithTheProblems() {
        var snapshot = PreviewFixtures.workspace()
        snapshot.starredPackages = ["minimist"]
        let overview = PackageOverview(snapshot: snapshot, scope: .starred)
        XCTAssertTrue(overview.sections[0].rows.map(\.name).contains("minimist"))
        XCTAssertFalse(overview.sections.map(\.title).contains("Starred"))
    }

    func testFiltersAndSearch() {
        XCTAssertEqual(overview(.skipped).sections.flatMap(\.rows).map { [$0.name, $0.value] }, [["chokidar", "5.0.0"], ["uuid", "13.0.0"]])
        XCTAssertEqual(overview(.worthReplacing).names, ["minimist", "react-dom", "uuid"])
        XCTAssertTrue(overview(.all).names.contains("react"), "an up-to-date package is still listed under All")
        let searched = overview(query: " TYPE ")
        XCTAssertEqual(searched.names, ["typescript", "@types/node"])
        XCTAssertEqual(searched.counts, overview().counts, "a search must not change the totals")
    }

    func testAnIgnoredProjectIsNotCounted() {
        var snapshot = PreviewFixtures.workspace()
        snapshot.repositories[0].mark = .ignored
        XCTAssertEqual(value("minimist", in: PackageOverview(snapshot: snapshot, scope: .all)), "16")
        XCTAssertNil(PackagePage("form-data", snapshot: snapshot, scope: .all))
    }

    // MARK: Page

    func testAPageGroupsProjectsByVersion() throws {
        let page = try page("typescript")
        XCTAssertEqual(page.versions.map(\.version), ["5.9.3", "6.0.3", "7.0.2", "7.1.2"])
        XCTAssertEqual(page.versions.map { page.change(for: $0, with: .latest) }, ["Major update", "Major update", "Minor update", "Up to date"])
        XCTAssertEqual(page.versions[1].places.map(\.repository), ["bike-hire", "market-stalls", "tide-times"])
        XCTAssertEqual(page.behindCount, 7)
        XCTAssertEqual(page.projectCount, 12)
        XCTAssertEqual(page.strategies, [.latest, .nextMajor, .currentRange])
        XCTAssertEqual(page.title(of: .latest), "Latest version, 7.1.2")
    }

    func testAVulnerablePackageSuggestsItsFixAndSaysWhereItIs() throws {
        let page = try page("minimist")
        XCTAssertEqual(page.level, .critical)
        XCTAssertEqual(page.strategies.first, .security)
        XCTAssertEqual(page.title(of: .security), "Fixed version, 1.2.6")
        XCTAssertEqual(page.eligible(for: .security), ["bakery-orders", "bike-hire/apps/web", "garden-diary", "market-stalls/packages/db"])
        XCTAssertEqual(page.versions[0].places.map(\.detail), [nil, "apps/web", nil, "packages/db"])
    }

    func testAPackageInstalledByAnotherSaysWhich() throws {
        let page = try page("form-data")
        XCTAssertFalse(page.isListed)
        XCTAssertEqual(page.installers, ["axios"])
        XCTAssertEqual(page.versions[0].places.map(\.detail), ["Installed by axios"])
        XCTAssertEqual(page.strategies, [.security], "the latest version is only for projects that list it")
    }

    func testAPackageWithNoFixCanOnlyGoInAPrompt() throws {
        var snapshot = PreviewFixtures.workspace()
        for index in snapshot.repositories.indices {
            let repository = snapshot.repositories[index]
            snapshot.repositories[index] = Repository(
                name: repository.name, path: repository.path, mark: repository.mark, inGit: true, projects: repository.projects,
                updates: repository.updates.map { update in
                    update.package == "form-data"
                        ? RepositoryUpdate(package: "form-data", severity: "CRITICAL", versions: [.init(from: "4.0.3")], projects: update.projects)
                        : update
                }
            )
        }
        let page = try page("form-data", in: snapshot)
        XCTAssertEqual(page.strategies, [])
        XCTAssertEqual(page.change(for: page.versions[0], with: .latest), "No fix yet")
        XCTAssertEqual(page.eligible(for: .latest), ["market-stalls/apps/api"])
    }

    func testASkippedVersionIsNamed() throws {
        let page = try page("chokidar")
        XCTAssertTrue(page.isSkipped)
        XCTAssertEqual(page.release?.version, "5.0.0")
        XCTAssertFalse(try self.page("typescript").isSkipped)
    }

    // MARK: Choosing

    private func open(_ package: String, client: CoreClient? = nil) -> AppCoordinator {
        let coordinator = AppCoordinator(client: client)
        coordinator.workspace.snapshot = PreviewFixtures.workspace()
        coordinator.workspace.phase = .ready
        coordinator.choosePane(.packages)
        coordinator.selectPackage(package)
        return coordinator
    }

    func testEveryProjectThatIsBehindStartsTickedAndAChangeDiscardsThePreview() throws {
        let coordinator = open("typescript")
        let page = try XCTUnwrap(coordinator.packagePage)
        XCTAssertEqual(coordinator.tickedProjects(on: page).count, 7)
        coordinator.update.plan = PreviewFixtures.updatePlan
        coordinator.toggleProjects(["tide-times"])
        XCTAssertNil(coordinator.update.plan, "a preview must describe what is ticked")
        XCTAssertFalse(coordinator.tickedProjects(on: page).contains("tide-times"))

        coordinator.update.plan = PreviewFixtures.updatePlan
        coordinator.chooseStrategy(.currentRange)
        XCTAssertNil(coordinator.update.plan)
        XCTAssertEqual(coordinator.tickedProjects(on: page).count, 7)

        coordinator.update.isExecuting = true
        coordinator.selectPackage("next")
        XCTAssertTrue(coordinator.update.isExecuting, "a run in progress keeps its panel")
    }

    func testTheTabOpensOnThePackageThatMattersMost() {
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = PreviewFixtures.workspace()
        XCTAssertNil(coordinator.packages.selected)
        coordinator.choosePane(.packages)
        XCTAssertEqual(coordinator.packages.selected, "form-data")
        coordinator.showPackages(.skipped)
        XCTAssertEqual(coordinator.packages.selected, "chokidar")
    }

    func testArrowKeysMovePastAGroupHeading() throws {
        let coordinator = open("typescript")
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1_280, height: 820), styleMask: [.titled], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: RootView(coordinator: coordinator).environment(MonogroveTheme()))
        defer { window.contentView = nil }
        func settle() {
            window.contentView?.layoutSubtreeIfNeeded()
            RunLoop.main.run(until: Date().addingTimeInterval(0.1))
        }
        settle()
        let table = try XCTUnwrap(Self.table(in: try XCTUnwrap(window.contentView)))
        func press(_ code: UInt16, _ key: Int) throws {
            let characters = String(UnicodeScalar(UInt32(key))!)
            table.keyDown(with: try XCTUnwrap(NSEvent.keyEvent(
                with: .keyDown, location: .zero, modifierFlags: [.function, .numericPad], timestamp: 0, windowNumber: window.windowNumber,
                context: nil, characters: characters, charactersIgnoringModifiers: characters, isARepeat: false, keyCode: code
            )))
            settle()
        }

        // typescript is the last package before a heading.
        try press(125, NSDownArrowFunctionKey)
        XCTAssertEqual(coordinator.packages.selected, "commander")
        try press(126, NSUpArrowFunctionKey)
        XCTAssertEqual(coordinator.packages.selected, "typescript")
    }

    func testOpeningAPackageOpensItsGroup() {
        let coordinator = open("typescript")
        coordinator.packages.collapsed = ["Critical", "High"]
        coordinator.openPackage("minimist", from: ReturnPoint(pane: .projects, title: "Projects"))
        XCTAssertEqual(coordinator.packages.collapsed, ["High"])
    }

    private static func table(in view: NSView) -> NSTableView? {
        view as? NSTableView ?? view.subviews.lazy.compactMap(table).first
    }

    func testWritingAPromptTakesTheTickedProjectsAndLeavesAWayBack() throws {
        let coordinator = open("minimist")
        coordinator.toggleProjects(["garden-diary"])
        coordinator.writePackagePrompt(try XCTUnwrap(coordinator.packagePage))
        XCTAssertEqual(coordinator.pane, .prompt)
        XCTAssertEqual(coordinator.returnPoint, ReturnPoint(pane: .packages, title: "minimist"))
        XCTAssertEqual(coordinator.prompt.packages, ["minimist"])
        XCTAssertEqual(coordinator.prompt.strategy, .security)
        XCTAssertTrue(coordinator.prompt.exceptProjects.contains("/Users/sample/Sites/garden-diary"))
        XCTAssertFalse(coordinator.prompt.exceptProjects.contains("/Users/sample/Sites/bakery-orders"))
    }

    // MARK: Updating

    private func workflow(_ extra: [String: String] = [:]) async throws -> (AppCoordinator, CoreClient) {
        let client = CoreClient(executableURL: try adversarialHelperURL(), environment: ["ADVERSARIAL_MODE": "ui-workflow"].merging(extra) { $1 })
        let coordinator = AppCoordinator(client: client)
        await coordinator.load()
        coordinator.choosePane(.packages)
        XCTAssertEqual(coordinator.packages.selected, "react")
        return (coordinator, client)
    }

    func testAnUpdateRunsOnlyAfterItsPreviewAndKeepsItsResult() async throws {
        let (coordinator, client) = try await workflow()
        await coordinator.previewUpdate()
        XCTAssertEqual(coordinator.update.plan?.projects.map(\.project), ["alpha", "beta"])
        XCTAssertNil(coordinator.update.result)
        XCTAssertTrue(coordinator.runNeedsConfirmation)

        coordinator.requestRun()
        await coordinator.runConfirmedPlan()
        XCTAssertNil(coordinator.update.result, "nothing runs before the commands are acknowledged")

        coordinator.confirmation.acknowledged = true
        for _ in 0..<500 where !coordinator.confirmation.isReady { try await Task.sleep(for: .milliseconds(10)) }
        await coordinator.runConfirmedPlan()
        XCTAssertEqual(coordinator.update.result?.updated, 2)
        XCTAssertNil(coordinator.update.plan)
        XCTAssertEqual(coordinator.workspace.phase, .ready)
        await client.stop()
    }

    func testAProjectWithoutItsPackageManagerIsLeftOutOfThePlan() async throws {
        let (coordinator, client) = try await workflow(["UI_MISSING_MANAGER": "beta"])
        await coordinator.previewUpdate()
        XCTAssertEqual(coordinator.update.plan?.projects.map(\.project), ["alpha"])
        XCTAssertEqual(coordinator.update.blocked.map(\.project), ["beta"])

        coordinator.toggleProjects(["alpha"])
        await coordinator.previewUpdate()
        XCTAssertNil(coordinator.update.plan)
        XCTAssertEqual(coordinator.update.blocked.map(\.project), ["beta"])
        await client.stop()
    }

    func testAPreviewForAnEarlierChoiceIsDropped() async throws {
        let (coordinator, client) = try await workflow()
        let early = Task { await coordinator.previewUpdate() }
        while !coordinator.update.isPlanning { await Task.yield() }
        coordinator.toggleProjects(["beta"])
        await early.value
        XCTAssertNil(coordinator.update.plan)
        XCTAssertFalse(coordinator.update.hasContent)
        await client.stop()
    }

    func testSkippingAVersionUpdatesTheListWithoutARescan() async throws {
        let (coordinator, client) = try await workflow()
        let release = ReleaseEvidence(
            package: "react", version: "19.1.0", source: nil, publishedAt: nil, excerpt: nil, qualifier: "",
            check: .init(status: "checked", reason: nil, lastAttempt: nil, lastSuccess: nil, stale: false), projects: ["alpha", "beta"], deferredProjects: []
        )
        await coordinator.skip(release, true)
        XCTAssertEqual(coordinator.packageOverview?.counts[.behind], 0)
        XCTAssertEqual(coordinator.packageOverview?.counts[.skipped], 1)
        await coordinator.skip(release, false)
        XCTAssertEqual(coordinator.packageOverview?.counts[.behind], 1)
        await client.stop()
    }
}
