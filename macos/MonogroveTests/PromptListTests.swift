import AppKit
import SwiftUI
import XCTest
@testable import Monogrove

/// Clicks through the Prompt tab's groups when they are longer than the window.
@MainActor
final class PromptListTests: XCTestCase {
    private var window: NSWindow!
    private var hosting: NSView!
    private var coordinator: AppCoordinator!
    private let suite = "monogrove.prompt-list-tests"

    override func setUp() async throws {
        coordinator = AppCoordinator(client: nil, guidanceDefaults: UserDefaults(suiteName: suite)!)
        let packages = ["CRITICAL", "HIGH", "MODERATE"].flatMap { severity in
            (0..<60).map { PromptPackage(name: "\(severity.lowercased())-\(String(format: "%02d", $0))", severity: severity, projects: 1) }
        }
        coordinator.prompt.receive(
            WrittenPrompt(
                packages: packages, projects: [], title: "", folders: [], heading: "", instructions: [], suggestions: [],
                endingHeading: "", ending: "", text: ""
            ),
            for: coordinator.promptRequest
        )
        hosting = NSHostingView(rootView: PromptView(coordinator: coordinator).environment(MonogroveTheme()))
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1_280, height: 780), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = hosting
        // Clicks need a window on screen, so it sits outside every display.
        window.setFrameOrigin(NSPoint(x: -20_000, y: -20_000))
        window.orderBack(nil)
        settle()
    }

    override func tearDown() async throws {
        window.orderOut(nil)
        window.contentView = nil
        UserDefaults.standard.removePersistentDomain(forName: suite)
    }

    /// Under the title and the filter, each with its divider.
    private let header = MonogroveMetrics.Layout.headerHeight + 1 + MonogroveMetrics.Layout.bandHeight + 1 + 16

    func testAGroupTicksAndClosesFromItsHeader() {
        click(x: 24, fromTop: header)
        XCTAssertEqual(coordinator.prompt.packages.count, 60)
        XCTAssertTrue(coordinator.prompt.packages.allSatisfy { $0.hasPrefix("critical") })
        XCTAssertEqual(coordinator.prompt.collapsed, [])
        click(x: 100, fromTop: header)
        XCTAssertEqual(coordinator.prompt.collapsed, ["Critical"])
        XCTAssertEqual(coordinator.prompt.packages.count, 60, "closing a group keeps its ticks")
        // High has moved up under Critical.
        click(x: 24, fromTop: header + 32)
        XCTAssertEqual(coordinator.prompt.packages.count, 120)
    }

    func testClosingAGroupFromFurtherDownKeepsItsHeaderInView() throws {
        let scroll = try XCTUnwrap(Self.lists(in: hosting).first)
        let row = MonogroveMetrics.Control.rowHeight, bar = MonogroveMetrics.Sidebar.headingHeight
        // Half way down High, whose header is held at the top.
        let high = bar + 60 * row
        scroll.contentView.scroll(to: NSPoint(x: 0, y: high + 30 * row))
        scroll.reflectScrolledClipView(scroll.contentView)
        settle()
        click(x: 100, fromTop: header)
        XCTAssertEqual(coordinator.prompt.collapsed, ["High"])
        // Moderate follows it, instead of whatever was further down.
        click(x: 24, fromTop: header + bar)
        XCTAssertTrue(coordinator.prompt.packages.allSatisfy { $0.hasPrefix("moderate") })
        XCTAssertEqual(coordinator.prompt.packages.count, 60)
    }

    /// The scrolling lists, from the left.
    private static func lists(in view: NSView) -> [NSScrollView] {
        (view as? NSScrollView).map { [$0] } ?? view.subviews.flatMap(lists)
            .sorted { $0.convert($0.bounds, to: nil).minX < $1.convert($1.bounds, to: nil).minX }
    }

    private func settle() {
        RunLoop.main.run(until: Date().addingTimeInterval(0.3))
        hosting.layoutSubtreeIfNeeded()
    }

    private func click(x: CGFloat, fromTop y: CGFloat) {
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            window.sendEvent(NSEvent.mouseEvent(
                with: type, location: NSPoint(x: x, y: hosting.bounds.height - y), modifierFlags: [],
                timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
                context: nil, eventNumber: 0, clickCount: 1, pressure: 1
            )!)
        }
        settle()
    }
}
