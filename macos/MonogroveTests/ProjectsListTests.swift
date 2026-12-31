import AppKit
import SwiftUI
import XCTest
@testable import Monogrove

/// Clicks through the Projects tab's groups when they are longer than the window.
@MainActor
final class ProjectsListTests: XCTestCase {
    private var window: NSWindow!
    private var hosting: NSView!
    private var coordinator: AppCoordinator!

    override func setUp() async throws {
        coordinator = AppCoordinator(client: nil)
        var snapshot = PreviewFixtures.workspace(starred: false)
        snapshot.repositories = ["CRITICAL", "HIGH", "major"].flatMap { severity in
            (0..<60).map { index in
                let name = "\(severity.lowercased())-\(String(format: "%02d", index))"
                return Repository(
                    name: name, path: "/\(name)", inGit: true, lastCommit: 1_000_000 - index, weeklyCommits: Array(0..<52), projects: [name],
                    updates: [RepositoryUpdate(package: "next", severity: severity, versions: [.init(from: "1.0.0", to: "2.0.0")], projects: [name])]
                )
            }
        }
        coordinator.workspace.snapshot = snapshot
        hosting = NSHostingView(rootView: ProjectsView(coordinator: coordinator).environment(MonogroveTheme()))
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
    }

    private let bar = MonogroveMetrics.Sidebar.headingHeight
    private let row = MonogroveMetrics.Projects.rowHeight
    /// The middle of the first group's header.
    private let first = MonogroveMetrics.Layout.headerHeight + 1 + MonogroveMetrics.Sidebar.headingHeight / 2

    func testAGroupClosesAndOpensFromItsHeader() {
        click(fromTop: first)
        XCTAssertEqual(coordinator.projects.collapsed, [.critical])
        // High has moved up under Critical.
        click(fromTop: first + bar + bar / 2 + row / 2)
        XCTAssertEqual(coordinator.projects.selectedPath, "/high-00")
        click(fromTop: first)
        XCTAssertEqual(coordinator.projects.collapsed, [])
        click(fromTop: first + bar / 2 + row / 2)
        XCTAssertEqual(coordinator.projects.selectedPath, "/critical-00")
    }

    func testClosingAGroupFromFurtherDownKeepsItsHeaderInView() throws {
        let scroll = try XCTUnwrap(Self.lists(in: hosting).first)
        // Half way down High, whose header is held at the top.
        scroll.contentView.scroll(to: NSPoint(x: 0, y: bar + 60 * row + 30 * row))
        scroll.reflectScrolledClipView(scroll.contentView)
        settle()
        click(fromTop: first)
        XCTAssertEqual(coordinator.projects.collapsed, [.high])
        // Other updates follows it, instead of whatever was further down.
        click(fromTop: first + bar + bar / 2 + row / 2)
        XCTAssertEqual(coordinator.projects.selectedPath, "/major-00")
    }

    private static func lists(in view: NSView) -> [NSScrollView] {
        (view as? NSScrollView).map { [$0] } ?? view.subviews.flatMap(lists)
    }

    private func settle() {
        RunLoop.main.run(until: Date().addingTimeInterval(0.4))
        hosting.layoutSubtreeIfNeeded()
    }

    private func click(fromTop y: CGFloat) {
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            window.sendEvent(NSEvent.mouseEvent(
                with: type, location: NSPoint(x: 120, y: hosting.bounds.height - y), modifierFlags: [],
                timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
                context: nil, eventNumber: 0, clickCount: 1, pressure: 1
            )!)
        }
        settle()
    }
}
