import AppKit
import SwiftUI
import XCTest
@testable import Monogrove

/// Renders every major state off screen, so the design can be reviewed without
/// taking over the Mac. These are not the UI baselines: an off-screen window has
/// no rounded corners or active controls, so MonogroveUITests records its own.
#if DEBUG
@MainActor
final class VisualBaselineRecorderTests: XCTestCase {
    func testRecordDeterministicMajorStateBaselines() throws {
        guard let path = ProcessInfo.processInfo.environment["MONOGROVE_RECORD_BASELINES"],
              !path.isEmpty else {
            throw XCTSkip("Set MONOGROVE_RECORD_BASELINES to a folder to render every state into it.")
        }
        let output = URL(fileURLWithPath: path, isDirectory: true)
        try FileManager.default.createDirectory(at: output, withIntermediateDirectories: true)

        for width in [1_280, 1_040] {
            for appearance in [ColorScheme.light, .dark] {
                let appearanceName = appearance == .dark ? "dark" : "light"
                let windows = [
                    "onboarding", "loading", "rescanning", "projects", "projects-open", "projects-unstarred", "projects-ignored", "projects-none", "banners", "couldnt-load",
                    "package-starred", "package-vulnerable", "package-installed", "package-skipped", "package-unchecked", "packages-none",
                    "planning", "plan", "blocked", "progress", "result", "failed", "error", "prompt", "prompt-project", "prompt-several", "prompt-empty"
                ].map { (name: "\($0)-\(width)-\(appearanceName)", window: window(fixture: $0, width: width, appearance: appearance)) }
                    + [(name: "confirm-\(width)-\(appearanceName)", window: confirmation(appearance))]
                // Controls settle into the appearance over the next main-loop turns,
                // every window at once.
                RunLoop.main.run(until: Date().addingTimeInterval(1))
                for (name, window) in windows {
                    guard let data = capture(window)?.representation(using: .png, properties: [:]) else {
                        return XCTFail("Could not render \(name)")
                    }
                    try data.write(to: output.appending(path: "\(name).png"), options: .atomic)
                    window.contentView = nil
                }
            }
        }
    }

    /// Sheets can't be captured with their window, so this one is drawn alone.
    private func confirmation(_ appearance: ColorScheme) -> NSWindow {
        let state = UpdateConfirmationState(seconds: 0)
        state.start()
        state.acknowledged = true
        let hosting = NSHostingView(
            rootView: UpdateConfirmationSheet(
                plan: PreviewFixtures.updatePlan, projectCount: PreviewFixtures.updatePlan.projects.count,
                confirmation: state, cancel: {}, run: {}
            )
            .environment(MonogroveTheme())
            .environment(\.colorScheme, appearance)
        )
        let window = NSWindow(contentRect: NSRect(origin: .zero, size: hosting.fittingSize), styleMask: [.borderless], backing: .buffered, defer: false)
        window.appearance = NSAppearance(named: appearance == .dark ? .darkAqua : .aqua)
        window.contentView = hosting
        window.isReleasedWhenClosed = false
        hosting.layoutSubtreeIfNeeded()
        return window
    }

    private func window(
        fixture: String,
        width: Int,
        appearance: ColorScheme
    ) -> NSWindow {
        let coordinator = AppCoordinator(client: nil)
        XCTAssertTrue(
            coordinator.prepareUITestFixtureIfRequested(
                environment: ["MONOGROVE_UI_FIXTURE": fixture]
            )
        )
        let root = RootView(coordinator: coordinator)
            .environment(MonogroveTheme())
            .environment(\.colorScheme, appearance)
            .frame(width: CGFloat(width), height: 820)
        let hosting = NSHostingView(rootView: root)
        hosting.frame = NSRect(x: 0, y: 0, width: width, height: 820)
        // The real window lays its content out under the title bar.
        hosting.safeAreaRegions = []
        let window = NSWindow(
            contentRect: hosting.bounds,
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        // The same chrome and appearance WindowConfigurator gives the real window.
        window.appearance = NSAppearance(named: appearance == .dark ? .darkAqua : .aqua)
        window.titlebarAppearsTransparent = true
        window.titleVisibility = .hidden
        window.contentView = hosting
        window.setFrame(NSRect(x: 0, y: 0, width: width, height: 820), display: false)
        window.isReleasedWhenClosed = false
        hosting.layoutSubtreeIfNeeded()
        return window
    }

    private func capture(_ window: NSWindow) -> NSBitmapImageRep? {
        window.contentView?.layoutSubtreeIfNeeded()
        // The frame view includes the title bar and its window buttons.
        guard let frame = window.contentView?.superview,
              let representation = frame.bitmapImageRepForCachingDisplay(in: frame.bounds) else { return nil }
        frame.cacheDisplay(in: frame.bounds, to: representation)
        return representation
    }
}
#endif
