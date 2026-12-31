import Foundation
import XCTest
@testable import Monogrove

@MainActor
final class ProjectsTests: XCTestCase {
    private func overview(_ scope: ProjectScope = .starred, query: String = "", sort: ProjectSort = .lastCommit, descending: Bool = true) -> ProjectOverview {
        ProjectOverview(snapshot: PreviewFixtures.workspace(starred: true), scope: scope, query: query, sort: sort, descending: descending)
    }

    private func names(_ overview: ProjectOverview, _ group: ProjectGroup) -> [String] {
        overview.sections.first { $0.group == group }?.rows.map(\.repository.name) ?? []
    }

    func testProjectsAreGroupedByWhatIsMostUrgent() {
        let overview = overview()
        XCTAssertEqual(overview.sections.map(\.group), [.critical, .high, .starredPackage, .otherUpdates, .upToDate])
        XCTAssertEqual(names(overview, .critical), ["bakery-orders", "market-stalls", "bike-hire", "garden-diary"])
        XCTAssertEqual(names(overview, .high), ["tide-times", "choir-rota", "recipe-box"])
        XCTAssertEqual(names(overview, .otherUpdates), ["ski-school", "book-club"])
        XCTAssertEqual(overview.hiddenCritical, 13)
        XCTAssertEqual(self.overview(.all).hiddenCritical, 0)
    }

    func testAHeldProjectStaysInItsOldGroupWithItsNewContents() throws {
        let fixed = try XCTUnwrap(overview().sections.first { $0.group == .upToDate }?.rows.first)
        let held = ProjectOverview(snapshot: PreviewFixtures.workspace(starred: true), scope: .starred, holding: [fixed.id: .critical])
        let row = try XCTUnwrap(held.sections.first { $0.group == .critical }?.rows.first { $0.id == fixed.id })
        XCTAssertEqual(row, fixed)
    }

    func testAnIgnoredOrUncheckedProjectIsNeverCalledUpToDate() {
        func repository(_ mark: ProjectMark?, unknown: Int? = nil, gaps: [String]? = nil) -> Repository {
            Repository(name: "a", path: "/a", mark: mark, inGit: false, projects: ["a"], updates: [], latestUnknown: unknown, securityGaps: gaps)
        }
        XCTAssertEqual(ProjectRow(repository(nil), starredPackages: []).group, .upToDate)
        XCTAssertEqual(ProjectRow(repository(nil, unknown: 1), starredPackages: []).group, .unchecked)
        XCTAssertEqual(ProjectRow(repository(nil, gaps: ["No lockfile"]), starredPackages: []).group, .unchecked)
        XCTAssertEqual(ProjectRow(repository(.ignored), starredPackages: []).group, .ignored)
    }

    func testStarredPackagesShowWhereEachProjectStands() throws {
        let overview = overview()
        XCTAssertEqual(overview.packages, ["typescript", "@acme/schema", "next"])
        XCTAssertEqual(overview.behind["typescript"], 7)
        let repositories = PreviewFixtures.workspace(starred: true).repositories
        let bakery = try XCTUnwrap(repositories.first { $0.name == "bakery-orders" })
        XCTAssertEqual(overview.standing(of: "next", in: bakery), .init(version: "16.0.4", level: .minor))
        XCTAssertEqual(overview.standing(of: "typescript", in: bakery), .init(version: "7.1.2", level: nil))
        XCTAssertNil(overview.standing(of: "@acme/schema", in: bakery))
    }

    func testSortingAndFilteringKeepTheGroups() {
        XCTAssertEqual(names(overview(sort: .updates), .critical).first, "market-stalls")
        XCTAssertEqual(names(overview(sort: .updates, descending: false), .critical).first, "garden-diary")
        XCTAssertEqual(names(overview(sort: .security), .critical).first, "market-stalls")
        XCTAssertEqual(names(overview(sort: .package("next")), .critical).first, "market-stalls")
        let filtered = overview(query: "packages/db")
        XCTAssertEqual(filtered.sections.flatMap(\.rows).map(\.repository.name), ["market-stalls"])
        XCTAssertEqual(filtered.behind["typescript"], 7, "a filter must not change the totals")
    }

    func testAProjectOpensWithItsFixesAndStarredPackagesTicked() throws {
        let snapshot = PreviewFixtures.workspace(starred: true)
        let groups = RepositoryGroups(snapshot.repositories[0], starredPackages: snapshot.starredPackages)
        XCTAssertEqual(groups.vulnerable.map(\.level), [.critical, .high])
        XCTAssertEqual(groups.suggested, ["minimist", "form-data", "jsonwebtoken", "@acme/schema", "next", "typescript"])
        XCTAssertEqual(groups.other.map(\.updates.count), [5, 22, 8])

        let unfixed = RepositoryUpdate(package: "left", severity: "CRITICAL", versions: [.init(from: "1.0.0")], projects: ["a"])
        let repository = Repository(name: "a", path: "/a", inGit: true, projects: ["a"], updates: [unfixed])
        XCTAssertEqual(RepositoryGroups(repository, starredPackages: []).suggested, [])
    }

    func testARowNamesTheVulnerablePackagesThatFit() throws {
        let update = { (name: String, severity: String) in
            RepositoryUpdate(package: name, severity: severity, versions: [.init(from: "1.0.0", to: "2.0.0")], projects: ["a"])
        }
        let updates = [update("minimist", "CRITICAL"), update("form-data", "HIGH"), update("next", "major"), update("a", "minor"), update("b", "minor")]
        let row = ProjectRow(
            Repository(name: "a", path: "/a", inGit: true, weeklyCommits: [0, 4, 2], projects: ["a"], updates: updates), starredPackages: []
        )
        XCTAssertEqual(row.vulnerable, ["minimist", "form-data"])
        XCTAssertEqual(row.vulnerable(fitting: 21), ["minimist", "form-data"])
        XCTAssertEqual(row.vulnerable(fitting: 20), ["minimist"])
        XCTAssertEqual(row.vulnerable(fitting: 3), ["minimist"], "one is always named")
        XCTAssertEqual(row.updatesBySize, "2 security, 1 major, 2 minor")
        XCTAssertEqual(row.commits, 6)
        XCTAssertNil(ProjectRow(Repository(name: "a", path: "/a", inGit: false, projects: ["a"], updates: []), starredPackages: []).commits)
    }

    func testProjectsSortByTheirCommits() {
        for section in overview(.all, sort: .commits).sections {
            let commits = section.rows.map { $0.commits ?? -1 }
            XCTAssertEqual(commits, commits.sorted(by: >))
        }
        XCTAssertEqual(overview(.all).mostUpdates, 41)
    }

    func testASearchLooksInsideClosedGroups() {
        let state = ProjectsState()
        state.toggle(.critical)
        XCTAssertFalse(state.isOpen(.critical))
        XCTAssertTrue(state.isOpen(.high))
        state.search = "bakery"
        XCTAssertTrue(state.isOpen(.critical))
        state.search = " "
        state.toggle(.critical)
        XCTAssertTrue(state.isOpen(.critical))
    }

    func testTheFirstStarKeepsTheListAndIsTakenBackIfItCannotBeSaved() async throws {
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = PreviewFixtures.workspace(starred: false)
        XCTAssertEqual(coordinator.projectScope, .all)
        let first = try XCTUnwrap(coordinator.workspace.snapshot?.repositories.first)
        await coordinator.mark(first, as: .starred)
        XCTAssertEqual(coordinator.workspace.snapshot?.repositories.first?.mark, .starred)
        XCTAssertEqual(coordinator.projectScope, .all)

        let failing = AppCoordinator(client: CoreClient(executableURL: try adversarialHelperURL(), environment: ["ADVERSARIAL_MODE": "failing"]))
        failing.workspace.snapshot = PreviewFixtures.workspace(starred: false)
        await failing.mark(first, as: .starred)
        XCTAssertNil(failing.workspace.snapshot?.repositories.first?.mark)
        XCTAssertNotNil(failing.workspace.statusMessage)
    }

    func testALinkLeavesAWayBackAndATabDoesNot() throws {
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = PreviewFixtures.workspace(starred: true)
        let origin = ReturnPoint(pane: .projects, title: "market-stalls")
        coordinator.openPackage("typescript", from: origin)
        XCTAssertEqual(coordinator.pane, .packages)
        XCTAssertEqual(coordinator.packages.selected, "typescript")
        coordinator.goBack()
        XCTAssertEqual(coordinator.pane, .projects)
        XCTAssertNil(coordinator.returnPoint)

        coordinator.openPrompt(.update, strategy: .suggested, packages: ["next"], projects: ["/Users/sample/Sites/bakery-orders"], from: origin)
        XCTAssertEqual(coordinator.returnPoint, origin)
        XCTAssertFalse(coordinator.prompt.exceptProjects.contains("/Users/sample/Sites/bakery-orders"))
        XCTAssertTrue(coordinator.prompt.exceptProjects.isSuperset(of: ["/Users/sample/Sites/market-stalls", "/Users/sample/Sites/choir-rota"]))
        coordinator.choosePane(.prompt)
        XCTAssertNil(coordinator.returnPoint)
    }

    func testCommitAges() throws {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = try XCTUnwrap(TimeZone(identifier: "UTC"))
        let now = try XCTUnwrap(calendar.date(from: DateComponents(year: 2026, month: 12, day: 30, hour: 9)))
        func age(_ year: Int, _ month: Int, _ day: Int, hour: Int = 12) throws -> String {
            let date = try XCTUnwrap(calendar.date(from: DateComponents(year: year, month: month, day: day, hour: hour)))
            return CommitAge.text(Int(date.timeIntervalSince1970), now: now, calendar: calendar)
        }
        XCTAssertEqual(try age(2026, 12, 30, hour: 8), "Today")
        XCTAssertEqual(try age(2026, 12, 29, hour: 23), "Yesterday")
        XCTAssertEqual(try age(2026, 12, 18), "12 days ago")
        XCTAssertEqual(try age(2026, 12, 9), "3 weeks ago")
        XCTAssertEqual(try age(2026, 9, 25), "3 months ago")
        XCTAssertEqual(try age(2025, 11, 2), "1 year ago")
        XCTAssertEqual(try age(2024, 6, 1), "2 years ago")
    }
}
