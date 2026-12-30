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
                for fixture in [
                    "onboarding", "loading", "workspace", "review", "prompt", "prompt-empty", "plan", "progress", "result", "error"
                ] {
                    let image = render(fixture: fixture, width: width, appearance: appearance)
                    guard let data = image.pngData else {
                        return XCTFail("Could not encode \(fixture) at \(width)")
                    }
                    let appearanceName = appearance == .dark ? "dark" : "light"
                    try data.write(
                        to: output.appending(path: "\(fixture)-\(width)-\(appearanceName).png"),
                        options: .atomic
                    )
                }
            }
        }
    }

    private func render(
        fixture: String,
        width: Int,
        appearance: ColorScheme
    ) -> NSImage {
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
        hosting.layoutSubtreeIfNeeded()
        // NSSplitView applies its deterministic 45/55 initial position over the
        // next main-loop turns, and controls settle into the appearance after
        // that. A second covers both, so the image is the first settled frame.
        RunLoop.main.run(until: Date().addingTimeInterval(1))
        hosting.layoutSubtreeIfNeeded()

        // The frame view includes the title bar and its window buttons.
        guard let frame = hosting.superview,
              let representation = frame.bitmapImageRepForCachingDisplay(in: frame.bounds) else {
            XCTFail("Could not allocate baseline bitmap")
            return NSImage(size: hosting.bounds.size)
        }
        frame.cacheDisplay(in: frame.bounds, to: representation)
        let image = NSImage(size: frame.bounds.size)
        image.addRepresentation(representation)
        window.contentView = nil
        return image
    }
}
#endif

private extension NSImage {
    var pngData: Data? {
        guard let tiffRepresentation,
              let representation = NSBitmapImageRep(data: tiffRepresentation) else {
            return nil
        }
        return representation.representation(
            using: NSBitmapImageRep.FileType.png,
            properties: [:]
        )
    }
}
