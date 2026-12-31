import Foundation
import XCTest
@testable import Monogrove

@MainActor
final class PromptTests: XCTestCase {
    private var defaults: UserDefaults!
    private var suite = ""

    override func setUp() async throws {
        suite = "monogrove.prompt-tests.\(UUID().uuidString)"
        defaults = UserDefaults(suiteName: suite)
    }

    override func tearDown() async throws {
        defaults.removePersistentDomain(forName: suite)
    }

    func testTheRequestSaysWhatIsLeftOut() {
        let prompt = PromptState(defaults: defaults)
        prompt.packages = ["zod", "react"]
        prompt.toggle(project: "/beta")
        prompt.include(PromptInstruction(id: "commit", text: "Commit each update."), true)
        prompt.addOwnInstruction("  Use short names. ")

        XCTAssertEqual(prompt.request(in: ["/beta", "/alpha"]), PromptRequest(
            task: .update,
            strategy: .suggested,
            packages: ["react", "zod"],
            projects: ["/alpha", "/beta"],
            exceptProjects: ["/beta"],
            instructions: ["commit": true],
            ownInstructions: ["Use short names."]
        ))
    }

    func testInstructionsAreKeptBetweenLaunches() {
        let first = PromptState(defaults: defaults)
        first.include(PromptInstruction(id: "verify", text: "Run the tests."), false)
        first.addOwnInstruction("Use short names.")
        first.addOwnInstruction("Use short names.")
        first.task = .investigate
        first.addOwnInstruction("Keep it short.")

        let second = PromptState(defaults: defaults)
        XCTAssertEqual(second.instructions, ["verify": false])
        XCTAssertEqual(second.request(in: []).ownInstructions, ["Use short names."])
        second.task = .investigate
        XCTAssertEqual(second.request(in: []).ownInstructions, ["Keep it short."])
        second.include(PromptInstruction(id: "own:Keep it short.", text: "Keep it short.", isOwn: true), false)
        XCTAssertEqual(PromptState(defaults: defaults).ownInstructions["investigate"], [])
    }

    func testPackagesAreGroupedLikeThePackagesTab() {
        let snapshot = PreviewFixtures.workspace()
        let coordinator = AppCoordinator(client: nil, guidanceDefaults: defaults)
        coordinator.workspace.snapshot = snapshot
        let prompt = coordinator.prompt
        prompt.receive(PreviewFixtures.prompt(for: coordinator.promptRequest, in: snapshot), for: coordinator.promptRequest)

        let starred = Set(snapshot.starredPackages)
        let packages = PackageOverview(snapshot: snapshot, scope: .starred)
        XCTAssertEqual(prompt.groups(starred: starred).map(\.title), packages.sections.map(\.title))
        XCTAssertEqual(prompt.groups(starred: starred).flatMap(\.items).map(\.name), packages.names)
        prompt.packageFilter = .starred
        XCTAssertEqual(prompt.groups(starred: starred).flatMap(\.items).map(\.name), ["@acme/schema", "next", "typescript"])
        prompt.packageFilter = .security
        XCTAssertEqual(prompt.groups(starred: starred).map(\.title), ["Critical", "High", "Moderate"])
    }

    func testTickingAGroupTicksWhatIsLeftThenClearsIt() {
        let prompt = PromptState(defaults: defaults)
        prompt.packages = ["react", "zod"]
        prompt.toggle(group: ["react", "next"])
        XCTAssertEqual(prompt.packages, ["react", "next", "zod"])
        prompt.toggle(group: ["react", "next"])
        XCTAssertEqual(prompt.packages, ["zod"])
    }

    func testASearchOpensClosedGroups() {
        let prompt = PromptState(defaults: defaults)
        prompt.collapsed = ["High"]
        XCTAssertFalse(prompt.isOpen("High"))
        prompt.packageSearch = "re"
        XCTAssertTrue(prompt.isOpen("High"))
        prompt.packageSearch = ""
        XCTAssertFalse(prompt.isOpen("High"))
    }

    func testThePromptKeepsToTheProjectsOnShow() {
        let coordinator = AppCoordinator(client: nil, guidanceDefaults: defaults)
        coordinator.workspace.snapshot = PreviewFixtures.workspace()
        XCTAssertEqual(coordinator.promptRequest.projects.count, 12)
        coordinator.projects.chosenScope = .all
        XCTAssertEqual(coordinator.promptRequest.projects.count, 25)

        coordinator.workspace.snapshot?.repositories[0].mark = .ignored
        let ignored = "/Users/sample/Sites/market-stalls"
        XCTAssertFalse(coordinator.promptRequest.projects.contains(ignored))
        coordinator.openPrompt(.update, strategy: .suggested, packages: ["next"], projects: [ignored])
        XCTAssertTrue(coordinator.promptRequest.projects.contains(ignored), "a prompt opened from an ignored project must still cover it")
    }

    func testOpeningFromAPackageStartsAFreshSelection() {
        let coordinator = AppCoordinator(client: nil, guidanceDefaults: defaults)
        coordinator.prompt.packages = ["zod"]
        coordinator.prompt.exceptProjects = ["/alpha"]
        coordinator.prompt.packageSearch = "zo"

        coordinator.openPrompt(.investigate, strategy: .security, packages: ["react"])

        XCTAssertEqual(coordinator.pane, .prompt)
        XCTAssertEqual(coordinator.prompt.packages, ["react"])
        XCTAssertEqual(coordinator.prompt.exceptProjects, [])
        XCTAssertEqual(coordinator.prompt.packageSearch, "")
        XCTAssertEqual(coordinator.prompt.task, .investigate)
        XCTAssertEqual(coordinator.prompt.strategy, .security)
    }

    func testOpeningFromSomeProjectsLeavesTheOthersOut() {
        let coordinator = AppCoordinator(client: nil, guidanceDefaults: defaults)
        coordinator.workspace.snapshot = PreviewFixtures.workspace()
        coordinator.projects.chosenScope = .all
        coordinator.selectPackage("form-data")
        coordinator.openPrompt(.update, strategy: .suggested, packages: ["form-data", "zod"], projects: ["/Users/sample/Sites/tide-times"])
        XCTAssertEqual(coordinator.prompt.exceptProjects, Set(["market-stalls", "bakery-orders", "bike-hire"].map { "/Users/sample/Sites/\($0)" }))

        coordinator.selectPackage("typescript")
        coordinator.toggleProjects(["choir-rota"])
        coordinator.writePackagePrompt(coordinator.packagePage!)
        XCTAssertTrue(coordinator.prompt.exceptProjects.contains("/Users/sample/Sites/choir-rota"))
        XCTAssertFalse(coordinator.prompt.exceptProjects.contains("/Users/sample/Sites/market-stalls"))
    }

    func testAnAnswerToAnEarlierTickIsDropped() async throws {
        let client = try makeClient()
        let coordinator = AppCoordinator(client: client, guidanceDefaults: defaults)
        coordinator.prompt.packages = ["react"]
        let early = Task { await coordinator.writePrompt() }
        await Task.yield()
        coordinator.prompt.packages = ["react", "zod"]
        await early.value
        XCTAssertNil(coordinator.prompt.written)

        await coordinator.writePrompt()
        XCTAssertEqual(coordinator.prompt.written?.text, "react zod")
        await client.stop()
    }

    func testAnErrorGoesWhenTheTickThatCausedItIsUndone() async throws {
        let client = try makeClient()
        let coordinator = AppCoordinator(client: client, guidanceDefaults: defaults)
        coordinator.prompt.packages = ["react"]
        await coordinator.writePrompt()

        coordinator.prompt.toggle(package: "broken")
        await coordinator.writePrompt()
        XCTAssertEqual(coordinator.prompt.errorMessage, "Couldn't read the last scan.")
        let copied = await coordinator.copyPrompt()
        XCTAssertFalse(copied)

        coordinator.prompt.toggle(package: "broken")
        await coordinator.writePrompt()
        XCTAssertNil(coordinator.prompt.errorMessage)
        XCTAssertEqual(coordinator.prompt.written?.text, "react")
        await client.stop()
    }

    private func makeClient() throws -> CoreClient {
        CoreClient(executableURL: try adversarialHelperURL(), environment: ["ADVERSARIAL_MODE": "prompt"])
    }
}
