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
        prompt.toggle(project: "beta")
        prompt.toggle(instruction: "commit")
        prompt.addInstruction("  Use a new branch. ")

        XCTAssertEqual(prompt.request, PromptRequest(
            task: .update,
            strategy: .latest,
            packages: ["react", "zod"],
            exceptProjects: ["beta"],
            exceptInstructions: ["commit"],
            addedInstructions: ["Use a new branch."]
        ))
    }

    func testInstructionsAreKeptBetweenLaunches() {
        let first = PromptState(defaults: defaults)
        first.toggle(instruction: "push")
        first.addInstruction("Use a new branch.")
        first.addInstruction("Use a new branch.")
        first.task = .investigate
        first.addInstruction("Keep it short.")

        let second = PromptState(defaults: defaults)
        XCTAssertEqual(second.exceptInstructions, ["push"])
        XCTAssertEqual(second.request.addedInstructions, ["Use a new branch."])
        second.task = .investigate
        XCTAssertEqual(second.request.addedInstructions, ["Keep it short."])
        second.removeInstruction("Keep it short.")
        XCTAssertEqual(PromptState(defaults: defaults).addedInstructions["investigate"], [])
    }

    func testOpeningFromAPackageStartsAFreshSelection() {
        let coordinator = AppCoordinator(client: nil, guidanceDefaults: defaults)
        coordinator.prompt.packages = ["zod"]
        coordinator.prompt.exceptProjects = ["alpha"]
        coordinator.prompt.packageSearch = "zo"

        coordinator.openPrompt(.investigate, strategy: .security, package: "react")

        // Prompt stays open without an installed graph, unlike Review.
        XCTAssertEqual(coordinator.pane, .prompt)
        XCTAssertEqual(coordinator.prompt.packages, ["react"])
        XCTAssertEqual(coordinator.prompt.exceptProjects, [])
        XCTAssertEqual(coordinator.prompt.packageSearch, "")
        XCTAssertEqual(coordinator.prompt.task, .investigate)
        XCTAssertEqual(coordinator.prompt.strategy, .security)
    }

    /// Another version of the package can be vulnerable in far more projects.
    func testOpeningFromAFindingLeavesOutProjectsOnOtherVersions() {
        func finding(_ version: String, _ projects: [String]) -> ReviewFinding {
            ReviewFinding(
                package: "cross-spawn", version: version, severity: "HIGH", advisories: [], fixedIn: ["7.0.6"], installs: projects.count,
                exposures: projects.map { Exposure(project: $0, path: ["cross-spawn@\(version)"], otherRoutes: 0) },
                check: CheckOutcome(status: "complete", reason: nil, lastAttempt: nil, lastSuccess: nil, stale: false)
            )
        }
        let coordinator = AppCoordinator(client: nil, guidanceDefaults: defaults)
        var snapshot = PreviewFixtures.workspace
        snapshot.findings = [finding("6.0.5", ["alpha", "beta"]), finding("7.0.3", ["gamma", "delta"])]
        coordinator.workspace.snapshot = snapshot

        coordinator.openPrompt(.investigate, strategy: .security, package: "cross-spawn", projects: ["alpha"])

        XCTAssertEqual(coordinator.prompt.exceptProjects, ["beta", "gamma", "delta"])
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
