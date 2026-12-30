import AppKit
import SwiftUI
import XCTest
@testable import Monogrove

private struct ImmediateCountdownClock: CountdownClock {
    func sleep(for duration: Duration) async throws {
        await Task.yield()
    }
}

@MainActor
final class StateTests: XCTestCase {
    func testProjectPickerSearchIndexPreservesMonorepoContextAndInputOrder() {
        let projects = [
            ProjectListing(
                name: "orchard",
                path: "/sites/orchard",
                packageManager: "pnpm",
                monorepoRoot: "/sites/orchard",
                isMonorepoRoot: true,
                group: "Sites"
            ),
            ProjectListing(
                name: "orchard/apps/web",
                path: "/sites/orchard/apps/web",
                packageManager: "pnpm",
                monorepoRoot: "/sites/orchard",
                isMonorepoRoot: false,
                group: "Sites"
            ),
            ProjectListing(
                name: "orchard/packages/ui",
                path: "/sites/orchard/packages/ui",
                packageManager: "pnpm",
                monorepoRoot: "/sites/orchard",
                isMonorepoRoot: false,
                group: "Sites"
            ),
            ProjectListing(
                name: "standalone",
                path: "/sites/standalone",
                packageManager: "npm",
                monorepoRoot: nil,
                isMonorepoRoot: false,
                group: "Experiments"
            ),
        ]
        let index = ProjectPickerSearchIndex(projects: projects)

        XCTAssertEqual(
            index.filter(query: "APPS/WEB").map(\.name),
            ["orchard", "orchard/apps/web", "orchard/packages/ui"]
        )
        XCTAssertEqual(index.filter(query: "experiments").map(\.name), ["standalone"])
        XCTAssertEqual(index.filter(query: "   ").map(\.name), projects.map(\.name))
    }

    func testInteractionFixtureKeepsAccessibilityTreeCompact() {
        let full = PreviewFixtures.workspace
        let interaction = PreviewFixtures.interactionWorkspace

        XCTAssertGreaterThan(full.packages.count, 600)
        XCTAssertLessThanOrEqual(interaction.packages.count, 24)
        XCTAssertLessThanOrEqual(interaction.availableProjects.count, 20)
        XCTAssertTrue(interaction.availableProjects.contains { $0.name == "ski-school" })
        XCTAssertTrue(
            interaction.packages
                .flatMap(\.versionSpread)
                .allSatisfy { $0.projects.count <= 2 }
        )
    }

    /// The footer counts packages, so it can't say more are outdated than exist.
    func testOutdatedCountMatchesTheOutdatedList() {
        let coordinator = AppCoordinator()
        coordinator.workspace.snapshot = PreviewFixtures.workspace
        coordinator.selection.showOnlyOutdated = true

        let snapshot = PreviewFixtures.workspace
        XCTAssertEqual(snapshot.outdatedPackageCount, coordinator.filteredPackages.count)
        XCTAssertLessThanOrEqual(snapshot.outdatedPackageCount, snapshot.packages.count)
        XCTAssertFalse(Severity.unknown.isOutdated)
        XCTAssertFalse(PackageProjectUsage(projectName: "alpha", version: "workspace:*", source: "range", severity: .unknown).isEligible)
        XCTAssertFalse(Severity.current.isOutdated)
        XCTAssertTrue(Severity.patch.isOutdated)
    }

    func testPlanNamesOnlyTheOtherProjectsAndWritesEachGitStatusOnce() {
        var plan = PreviewFixtures.updatePlan(for: PreviewFixtures.interactionWorkspace)
        let targets = plan.projects.map(\.project)
        plan.impactedProjects = targets
        XCTAssertEqual(plan.otherAffectedProjects, [])
        plan.impactedProjects = targets + ["neighbour"]
        XCTAssertEqual(plan.otherAffectedProjects, ["neighbour"])

        plan.gitStatus = ["/b": "Clean", "/a": "Clean", "/c": "Not a Git project"]
        XCTAssertEqual(plan.foldersByGitStatus.map(\.status), ["Clean", "Not a Git project"])
        XCTAssertEqual(plan.foldersByGitStatus.map(\.folders), [["/a", "/b"], ["/c"]])
    }

    func testConfirmationRequiresAcknowledgementAndElapsedTime() async {
        var announcements: [String] = []
        let state = UpdateConfirmationState(
            seconds: 2,
            clock: ImmediateCountdownClock(),
            announce: { announcements.append($0) }
        )
        state.start()
        XCTAssertFalse(state.isReady)

        state.acknowledged = true
        XCTAssertFalse(state.isReady, "Acknowledgement alone must not enable execution")
        XCTAssertTrue(announcements.isEmpty, "Acknowledgement alone must not announce readiness")

        for _ in 0..<20 where !state.hasElapsed {
            await Task.yield()
        }
        XCTAssertTrue(state.hasElapsed)
        XCTAssertTrue(state.isReady)
        XCTAssertEqual(announcements, ["Update is ready to run."])

        state.acknowledged = false
        state.acknowledged = true
        XCTAssertEqual(announcements.count, 1, "Readiness must be announced once per confirmation cycle")

        var elapsedFirstAnnouncements: [String] = []
        let elapsedOnly = UpdateConfirmationState(
            seconds: 1,
            clock: ImmediateCountdownClock(),
            announce: { elapsedFirstAnnouncements.append($0) }
        )
        elapsedOnly.start()
        for _ in 0..<20 where !elapsedOnly.hasElapsed {
            await Task.yield()
        }
        XCTAssertTrue(elapsedOnly.hasElapsed)
        XCTAssertFalse(elapsedOnly.isReady, "Elapsed time alone must not enable execution")
        XCTAssertTrue(elapsedFirstAnnouncements.isEmpty, "Elapsed time alone must not announce readiness")

        elapsedOnly.acknowledged = true
        XCTAssertTrue(elapsedOnly.isReady)
        XCTAssertEqual(elapsedFirstAnnouncements, ["Update is ready to run."])

        elapsedOnly.start()
        for _ in 0..<20 where !elapsedOnly.hasElapsed {
            await Task.yield()
        }
        elapsedOnly.acknowledged = true
        XCTAssertEqual(
            elapsedFirstAnnouncements.count,
            2,
            "A new confirmation cycle should receive its own single readiness announcement"
        )
    }

    func testProgressLimiterPublishesFirstMilestonesAndTerminal() {
        var limiter = ProgressRateLimiter(maximumHertz: 10)
        XCTAssertTrue(limiter.shouldPublish(done: 0, total: 100, now: 0))
        XCTAssertFalse(limiter.shouldPublish(done: 1, total: 100, now: 0.01))
        XCTAssertFalse(limiter.shouldPublish(done: 9, total: 100, now: 0.099))
        XCTAssertTrue(limiter.shouldPublish(done: 10, total: 100, now: 0.1))
        XCTAssertFalse(limiter.shouldPublish(done: 11, total: 100, now: 0.11))
        XCTAssertTrue(limiter.shouldPublish(done: 100, total: 100, now: 0.12))
    }

    func testProgressCoalescerRejectsStaleRequestAndBoundsTwentyThousandEvents() async throws {
        let coalescer = ProgressEventCoalescer()
        let activeID = UUID()
        let staleID = UUID()
        await coalescer.beginLoad(requestID: activeID)

        let stale = DesktopEvent(
            name: "loadProgress",
            requestID: staleID,
            payload: try JSONValue.encode(LoadProgress(done: 20_000, total: 20_000))
        )
        let stalePublication = await coalescer.publishable(stale, now: 0)
        XCTAssertNil(stalePublication)

        var publications: [LoadProgress] = []
        for done in 0...20_000 {
            let event = DesktopEvent(
                name: "loadProgress",
                requestID: activeID,
                payload: try JSONValue.encode(LoadProgress(done: done, total: 20_000))
            )
            if case .load(let progress) = await coalescer.publishable(
                event,
                now: Double(done) / 20_000
            ) {
                publications.append(progress)
            }
        }

        XCTAssertLessThanOrEqual(publications.count, 12)
        XCTAssertEqual(publications.first, LoadProgress(done: 0, total: 20_000))
        XCTAssertEqual(publications.last, LoadProgress(done: 20_000, total: 20_000))

        await coalescer.finishLoad(requestID: activeID)
        let afterFinish = DesktopEvent(
            name: "loadProgress",
            requestID: activeID,
            payload: try JSONValue.encode(LoadProgress(done: 20_000, total: 20_000))
        )
        let finishedPublication = await coalescer.publishable(afterFinish, now: 2)
        XCTAssertNil(finishedPublication)
    }

    func testProgressCoalescerPublishesOnlyActiveUpdateEpoch() async throws {
        let coalescer = ProgressEventCoalescer()
        let oldID = UUID()
        let currentID = UUID()
        await coalescer.beginUpdate(requestID: oldID)
        await coalescer.beginUpdate(requestID: currentID)

        let oldEvent = DesktopEvent(
            name: "updateProgress",
            requestID: oldID,
            payload: try JSONValue.encode(UpdateProgress(
                package: "react",
                done: 1,
                total: 1,
                current: nil,
                finished: nil
            ))
        )
        let oldPublication = await coalescer.publishable(oldEvent, now: 0)
        XCTAssertNil(oldPublication)

        let currentEvent = DesktopEvent(
            name: "updateProgress",
            requestID: currentID,
            payload: try JSONValue.encode(UpdateProgress(
                package: "react",
                done: 1,
                total: 1,
                current: nil,
                finished: nil
            ))
        )
        guard case .update(let progress) = await coalescer.publishable(currentEvent, now: 0) else {
            return XCTFail("Active update progress was not published")
        }
        XCTAssertTrue(progress.isTerminal)
    }

    func testProjectTreeShowsMonorepoRootExactlyOnceWithWorkspaceChildren() {
        let rootPath = "/workspace/mono"
        let projects = [
            ProjectListing(
                name: "mono",
                path: rootPath,
                packageManager: "pnpm",
                monorepoRoot: nil,
                isMonorepoRoot: true,
                group: "Sites"
            ),
            ProjectListing(
                name: "mono/apps/web",
                path: "\(rootPath)/apps/web",
                packageManager: "pnpm",
                monorepoRoot: rootPath,
                isMonorepoRoot: false,
                group: "Sites"
            ),
            ProjectListing(
                name: "mono/packages/ui",
                path: "\(rootPath)/packages/ui",
                packageManager: "pnpm",
                monorepoRoot: rootPath,
                isMonorepoRoot: false,
                group: "Sites"
            )
        ]

        let roots = ProjectTreeBuilder.build(from: projects)
        let flattened = flatten(roots)
        XCTAssertEqual(flattened.filter { $0.title == "mono" }.count, 1)
        guard let monorepo = flattened.first(where: { $0.id == "monorepo:\(rootPath)" }) else {
            return XCTFail("Monorepo node was not built")
        }
        XCTAssertEqual(monorepo.projectName, "mono")
        XCTAssertEqual(monorepo.children.map(\.title), ["apps/web", "packages/ui"])
        XCTAssertEqual(
            monorepo.allProjectNames,
            ["mono", "mono/apps/web", "mono/packages/ui"]
        )
    }

#if DEBUG
    func testClickingATargetCheckboxTogglesItsProject() throws {
        let coordinator = AppCoordinator(client: nil)
        XCTAssertTrue(
            coordinator.prepareUITestFixtureIfRequested(
                environment: ["MONOGROVE_UI_FIXTURE": "workspace"]
            )
        )
        let usage = try XCTUnwrap(coordinator.selectedPackageProjectUsages.first(where: \.isEligible))
        var clicks = 0
        let cell = UsageProjectPairCell(identifier: .init("Pair"))
        cell.frame = NSRect(x: 0, y: 0, width: 400, height: MonogroveMetrics.Targets.rowHeight)
        cell.configure(
            first: .init(usage: usage, checked: true, keyboardFocused: false) { clicks += 1 },
            second: nil,
            columns: 1
        )
        cell.layoutSubtreeIfNeeded()

        // The checkbox starts on the shared edge.
        let point = NSPoint(
            x: MonogroveMetrics.Layout.edge + MonogroveMetrics.Control.checkboxSize / 2,
            y: cell.bounds.midY
        )
        let event = try XCTUnwrap(NSEvent.mouseEvent(
            with: .leftMouseDown,
            location: point,
            modifierFlags: [],
            timestamp: 0,
            windowNumber: 0,
            context: nil,
            eventNumber: 0,
            clickCount: 1,
            pressure: 1
        ))
        let target = try XCTUnwrap(cell.hitTest(point))
        XCTAssertFalse(target is CheckboxButton)
        target.mouseDown(with: event)
        XCTAssertEqual(clicks, 1)
    }

    func testAccessibilityTextSizeKeepsPrimaryWorkspaceCollectionsAvailable() {
        let coordinator = AppCoordinator(client: nil)
        XCTAssertTrue(
            coordinator.prepareUITestFixtureIfRequested(
                environment: ["MONOGROVE_UI_FIXTURE": "workspace"]
            )
        )
        let hosting = NSHostingView(
            rootView: RootView(coordinator: coordinator)
                .environment(MonogroveTheme())
                .environment(\.dynamicTypeSize, .accessibility3)
        )
        hosting.frame = NSRect(x: 0, y: 0, width: 1_040, height: 820)
        hosting.layoutSubtreeIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.02))

        XCTAssertNotNil(descendantTable(label: "Packages", in: hosting))
        XCTAssertNotNil(descendantTable(label: "Projects to update", in: hosting))
    }
#endif

    func testUnknownUpdateOutcomeInvalidatesSnapshotAndReviewedPlan() {
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = PreviewFixtures.workspace
        coordinator.workspace.phase = .ready
        coordinator.update.plan = PreviewFixtures.updatePlan(for: PreviewFixtures.workspace)

        coordinator.invalidateAfterUnknownUpdateOutcome(CoreClientError.helperExited(9))

        XCTAssertNil(coordinator.workspace.snapshot)
        XCTAssertNil(coordinator.update.plan)
        guard case .failed(let message) = coordinator.workspace.phase else {
            return XCTFail("An unknown outcome must force the rescan screen")
        }
        XCTAssertTrue(message.localizedCaseInsensitiveContains("outcome unknown"))
    }

    func testEscapeAndCommandPeriodBothCancelTheConfirmationSheet() throws {
        let keys: [(characters: String, modifiers: NSEvent.ModifierFlags, code: UInt16)] = [
            ("\u{1B}", [], 53),
            (".", .command, 47)
        ]
        for key in keys {
            var cancelled = false
            let window = NSWindow(
                contentRect: NSRect(x: 0, y: 0, width: 500, height: 350),
                styleMask: [.titled],
                backing: .buffered,
                defer: false
            )
            window.isReleasedWhenClosed = false
            window.contentView = NSHostingView(
                rootView: UpdateConfirmationSheet(
                    plan: PreviewFixtures.updatePlan(for: PreviewFixtures.interactionWorkspace),
                    confirmation: UpdateConfirmationState(clock: ImmediateCountdownClock()),
                    cancel: { cancelled = true },
                    run: { XCTFail("A cancel key must never run the update") }
                )
                .environment(MonogroveTheme())
            )
            window.contentView?.layoutSubtreeIfNeeded()

            let event = try XCTUnwrap(NSEvent.keyEvent(
                with: .keyDown,
                location: .zero,
                modifierFlags: key.modifiers,
                timestamp: 0,
                windowNumber: window.windowNumber,
                context: nil,
                characters: key.characters,
                charactersIgnoringModifiers: key.characters,
                isARepeat: false,
                keyCode: key.code
            ))
            XCTAssertTrue(window.performKeyEquivalent(with: event))
            XCTAssertTrue(cancelled, "Key code \(key.code) did not cancel the sheet")
            window.contentView = nil
        }
    }

    @MainActor
    func testWindowFrameIsSavedUnderAFixedName() async throws {
        var window: NSWindow?
        for _ in 0..<50 where window == nil {
            window = NSApp.windows.first { !$0.frameAutosaveName.isEmpty }
            try await Task.sleep(for: .milliseconds(100))
        }
        XCTAssertEqual(try XCTUnwrap(window).frameAutosaveName, "main-AppWindow-1")
    }

    func testUnreachableWindowFramesAreRemoved() {
        let suite = "MonogroveTests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set("1", forKey: "NSWindow Frame SwiftUI.WindowGroup<A.(unknown context at $1067f7ba4).B>-1-AppWindow-1")
        defaults.set("2", forKey: "NSWindow Frame main-AppWindow-1")
        MonogroveApp.removeUnreachableWindowFrames(from: defaults)
        XCTAssertEqual(
            defaults.persistentDomain(forName: suite) as? [String: String],
            ["NSWindow Frame main-AppWindow-1": "2"]
        )
    }

    func testGuidanceDismissalPersistsInUserDefaults() {
        let suite = "MonogroveTests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defer { defaults.removePersistentDomain(forName: suite) }

        let first = AppCoordinator(client: nil, guidanceDefaults: defaults)
        first.dismissGuidance("guidance-1")

        let restored = AppCoordinator(client: nil, guidanceDefaults: defaults)
        XCTAssertTrue(restored.dismissedGuidanceIDs.contains("guidance-1"))
    }

    /// AppKit puts the window buttons back whenever the window resizes, its
    /// title changes or its appearance changes.
    func testWindowButtonsStayCentredOnTheContentEdge() throws {
        let appeared = Date().addingTimeInterval(5)
        while !NSApp.windows.contains(where: \.isVisible), Date() < appeared {
            RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        }
        let window = try XCTUnwrap(NSApp.windows.first { $0.isVisible })
        let originalFrame = window.frame
        let originalTitle = window.title
        defer {
            window.setFrame(originalFrame, display: true)
            window.title = originalTitle
            NSApp.appearance = nil
        }

        func assertAligned(_ change: String, line: UInt = #line) throws {
            RunLoop.main.run(until: Date().addingTimeInterval(0.3))
            let close = try XCTUnwrap(window.standardWindowButton(.closeButton))
            let frame = close.convert(close.bounds, to: nil)
            XCTAssertEqual(frame.minX, MonogroveMetrics.Layout.edge, change, line: line)
            XCTAssertEqual(
                window.frame.height - frame.midY,
                MonogroveMetrics.Workspace.titlebarHeight / 2,
                change,
                line: line
            )
        }

        try assertAligned("at launch")
        window.setContentSize(NSSize(width: 1_100, height: 700))
        try assertAligned("after a resize")
        window.title = "Another title"
        // The app's event loop does this after every event; a test has none.
        NSApp.updateWindows()
        try assertAligned("after a title change")
        NSApp.appearance = NSAppearance(named: .darkAqua)
        try assertAligned("after an appearance change")
    }

    func testAnEmptyFindingsListNamesTheProjectsItCannotSpeakFor() throws {
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = PreviewFixtures.reviewWorkspace
        XCTAssertEqual(ReviewQueue(coordinator: coordinator, order: .severity).findingsCount, 2)

        coordinator.workspace.snapshot?.findings = []
        let partial = ReviewQueue(coordinator: coordinator, order: .severity)
        XCTAssertNil(partial.findingsCount)
        XCTAssertEqual(partial.emptyFindingsSummary, "None found in the 2 projects checked")
        XCTAssertEqual(partial.incompleteSummary, "Incomplete: 2 projects, 2 packages")

        coordinator.workspace.snapshot?.graph = DependencyGraph(coverage: [
            .init(project: "ski-school", status: "missing", reason: nil)
        ])
        XCTAssertEqual(
            ReviewQueue(coordinator: coordinator, order: .severity).emptyFindingsSummary,
            "No project could be fully checked"
        )

        coordinator.workspace.snapshot?.graph = DependencyGraph(coverage: [
            .init(project: "ski-school", status: "checked", reason: nil)
        ])
        coordinator.workspace.snapshot?.advisoryChecks = [:]
        XCTAssertEqual(ReviewQueue(coordinator: coordinator, order: .severity).findingsCount, 0)

        coordinator.workspace.snapshot?.advisoryChecks = [
            "lib": CheckOutcome(status: "failed", reason: nil, lastAttempt: nil, lastSuccess: nil, stale: false)
        ]
        let unanswered = ReviewQueue(coordinator: coordinator, order: .severity)
        XCTAssertNil(unanswered.findingsCount)
        XCTAssertEqual(unanswered.emptyFindingsSummary, "None found in the packages checked")
        XCTAssertEqual(unanswered.incompleteSummary, "1 package not checked")
    }

    func testTheReviewQueueSortsBySeverityOrByProjects() {
        let check = CheckOutcome(status: "checked", reason: nil, lastAttempt: nil, lastSuccess: nil, stale: false)
        func finding(_ package: String, _ severity: String, projects: Int) -> ReviewFinding {
            ReviewFinding(
                package: package, version: "1.0.0", severity: severity, advisories: [], fixedIn: [], installs: projects,
                exposures: (0..<projects).map { Exposure(project: "project-\($0)", path: [], otherRoutes: 0) },
                check: check
            )
        }
        func release(_ package: String, projects: [String], deferred: [String] = []) -> ReleaseEvidence {
            ReleaseEvidence(
                reviewCandidate: true, package: package, version: "2.0.0", source: nil, publishedAt: nil, excerpt: nil,
                qualifier: "", check: check, projects: projects, deferredProjects: deferred
            )
        }
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = PreviewFixtures.reviewWorkspace
        coordinator.workspace.snapshot?.findings = [
            finding("low-wide", "LOW", projects: 9),
            finding("high-narrow", "HIGH", projects: 1),
            finding("critical-narrow", "CRITICAL", projects: 1)
        ]
        coordinator.workspace.snapshot?.releases = [
            release("deferred", projects: ["a", "b", "c"], deferred: ["a", "b", "c"]),
            release("one", projects: ["a"]),
            release("two", projects: ["a", "b"])
        ]

        let severity = ReviewQueue(coordinator: coordinator, order: .severity)
        XCTAssertEqual(severity.findings.map(\.package), ["critical-narrow", "high-narrow", "low-wide"])
        XCTAssertEqual(severity.releases.map(\.package), ["one", "two", "deferred"])

        let projects = ReviewQueue(coordinator: coordinator, order: .projects)
        XCTAssertEqual(projects.findings.map(\.package), ["low-wide", "critical-narrow", "high-narrow"])
        XCTAssertEqual(projects.releases.map(\.package), ["two", "one", "deferred"])
    }

    func testChoosingAProjectUpdatesEveryFolderAboveIt() throws {
        let projects = ["web", "api"].map { name in
            ProjectListing(
                name: "mono/\(name)",
                path: "/Sites/Work/mono/\(name)",
                packageManager: "pnpm",
                monorepoRoot: "/Sites/Work/mono",
                isMonorepoRoot: nil,
                group: "Work"
            )
        }
        let picker = ProjectPickerPopover(projects: projects, selection: .constant([]), commit: {})
            .environment(MonogroveTheme())
        let window = NSWindow(contentViewController: NSHostingController(rootView: picker))
        window.isReleasedWhenClosed = false
        defer { window.close() }
        window.layoutIfNeeded()

        let outline = try XCTUnwrap(descendants(of: window.contentView, as: NSOutlineView.self).first)
        outline.expandItem(nil, expandChildren: true)
        XCTAssertEqual(outline.numberOfRows, 4)
        func checkbox(_ row: Int) throws -> CheckboxButton {
            let cell = outline.view(atColumn: 0, row: row, makeIfNecessary: true)
            return try XCTUnwrap(descendants(of: cell, as: CheckboxButton.self).first)
        }

        try checkbox(2).performClick(nil)
        XCTAssertEqual(try (0..<4).map { try checkbox($0).state }, [.mixed, .mixed, .on, .off])
        try checkbox(3).performClick(nil)
        XCTAssertEqual(try (0..<4).map { try checkbox($0).state }, [.on, .on, .on, .on])
    }

    private func descendants<View: NSView>(of view: NSView?, as type: View.Type) -> [View] {
        guard let view else { return [] }
        return (view as? View).map { [$0] } ?? view.subviews.flatMap { descendants(of: $0, as: type) }
    }

    private func flatten(_ nodes: [ProjectNode]) -> [ProjectNode] {
        nodes.flatMap { [$0] + flatten($0.children) }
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
}
