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
    func testPlanNamesOnlyTheOtherProjectsItAffects() {
        var plan = PreviewFixtures.updatePlan
        let targets = plan.projects.map(\.project)
        plan.impactedProjects = targets
        XCTAssertEqual(plan.otherAffectedProjects, [])
        plan.impactedProjects = targets + ["neighbour"]
        XCTAssertEqual(plan.otherAffectedProjects, ["neighbour"])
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

#if DEBUG
    func testAccessibilityTextSizeKeepsPrimaryWorkspaceCollectionsAvailable() {
        let coordinator = AppCoordinator(client: nil)
        XCTAssertTrue(
            coordinator.prepareUITestFixtureIfRequested(
                environment: ["MONOGROVE_UI_FIXTURE": "packages"]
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
    }
#endif

    func testUnknownUpdateOutcomeInvalidatesSnapshotAndReviewedPlan() {
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = PreviewFixtures.workspace()
        coordinator.workspace.phase = .ready
        coordinator.update.plan = PreviewFixtures.updatePlan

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
                    plan: PreviewFixtures.updatePlan,
                    projectCount: 3,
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
    func testEachTabHasItsNumberAsAShortcut() throws {
        let menus = try XCTUnwrap(NSApp.mainMenu).items.compactMap(\.submenu)
        let shortcuts = menus.flatMap(\.items).filter { $0.keyEquivalentModifierMask == .command }
        for (index, pane) in WorkspacePane.allCases.enumerated() {
            XCTAssertEqual(shortcuts.filter { $0.keyEquivalent == "\(index + 1)" }.map(\.title), [pane.title])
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
