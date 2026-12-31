import AppKit
import SwiftUI
import XCTest
@testable import Monogrove

/// Clicks through as many packages as a real folder has, one of them in 181 projects.
@MainActor
final class PackagePerformanceTests: XCTestCase {
    private var window: NSWindow!
    private var hosting: NSView!
    private var coordinator: AppCoordinator!

    override func setUp() async throws {
        coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = Self.snapshot()
        hosting = NSHostingView(
            rootView: PackagesView(coordinator: coordinator).environment(MonogroveTheme())
        )
        window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 1_280, height: 780),
            styleMask: [.borderless], backing: .buffered, defer: false
        )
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
        window = nil
        hosting = nil
        coordinator = nil
    }

    func testProjectsOutOfViewCostNothing() {
        var opensWide: [TimeInterval] = []
        var opensFull: [TimeInterval] = []
        func open(_ name: String) -> TimeInterval { time { coordinator.selectPackage(name) } }
        _ = open("package-004")
        settle()
        for _ in 0..<9 {
            opensWide.append(open("cross-spawn"))
            _ = open("package-004")
            opensFull.append(open("debug"))
            _ = open("package-004")
        }
        // One fills the page and the other runs far below it. Compared with each other, so a busy Mac slows both alike.
        XCTAssertLessThan(opensWide.sorted()[4], 1.5 * opensFull.sorted()[4])
    }

    func testClickingAPackageOpensItAndAHeadingClosesItsGroup() {
        // Under the header: Critical's heading, then its packages by name.
        let first = 52 + MonogroveMetrics.Sidebar.headingHeight + 15
        click(x: 100, fromTop: first + MonogroveMetrics.Sidebar.packageRowHeight)
        settle()
        XCTAssertEqual(coordinator.packages.selected, "package-000")
        click(x: 100, fromTop: first - 30)
        settle()
        XCTAssertEqual(coordinator.packages.selected, "package-000")
        XCTAssertEqual(coordinator.packages.collapsed, ["Critical"])
        // High's heading has moved up under Critical's.
        click(x: 100, fromTop: first + 30)
        settle()
        XCTAssertEqual(coordinator.packages.selected, "package-001")
        click(x: 100, fromTop: first - 30)
        settle()
        XCTAssertEqual(coordinator.packages.collapsed, [])
        click(x: 100, fromTop: first)
        settle()
        XCTAssertEqual(coordinator.packages.selected, "cross-spawn")
    }

    private func time(_ change: () -> Void) -> TimeInterval {
        let started = CFAbsoluteTimeGetCurrent()
        change()
        RunLoop.main.run(until: Date())
        hosting.layoutSubtreeIfNeeded()
        hosting.displayIfNeeded()
        return CFAbsoluteTimeGetCurrent() - started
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
    }

    private static func snapshot() -> Snapshot {
        let severities = ["CRITICAL", "HIGH", "MODERATE", "LOW"]
        let packages = [(name: "cross-spawn", severity: "CRITICAL", projects: 181), (name: "debug", severity: "LOW", projects: 60)]
            + (0..<300).map { (name: String(format: "package-%03d", $0), severity: severities[$0 % 4], projects: 1 + $0 % 7) }
        let check = CheckOutcome(status: "checked", reason: nil, lastAttempt: nil, lastSuccess: "2026-12-28T08:00:00Z", stale: false)
        var snapshot = PreviewFixtures.workspace(starred: false)
        snapshot.repositories = (0..<181).map { index in
            let project = String(format: "workspace-%03d", index)
            return Repository(
                name: project, path: "/Sites/\(project)", inGit: true, projects: [project, "\(project)/apps/web"],
                updates: packages.filter { $0.projects > index }.map {
                    RepositoryUpdate(package: $0.name, severity: $0.severity, versions: [.init(from: "1.0.0", to: "8.0.0")], projects: ["\(project)/apps/web"])
                }
            )
        }
        snapshot.findings = packages.map { package in
            ReviewFinding(
                package: package.name, version: "1.0.0", severity: package.severity,
                advisories: (0..<3).map {
                    ReviewAdvisory(id: "GHSA-\(package.name)-\($0)", summary: "Regular expression denial of service in \(package.name)", severity: package.severity, url: nil, fixedIn: ["8.0.0"])
                },
                fixedIn: ["8.0.0"], installs: package.projects,
                exposures: (0..<package.projects).map {
                    Exposure(project: String(format: "workspace-%03d/apps/web", $0), path: ["eslint@9.0.0", "execa@5.0.0", "\(package.name)@1.0.0"], otherRoutes: $0 % 4)
                },
                check: check
            )
        }
        return snapshot
    }
}
