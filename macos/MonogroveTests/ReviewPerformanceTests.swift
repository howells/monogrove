import AppKit
import SwiftUI
import XCTest
@testable import Monogrove

/// Clicks through a review as large as a real one: hundreds of findings, one of
/// them reaching 181 projects.
@MainActor
final class ReviewPerformanceTests: XCTestCase {
    private var window: NSWindow!
    private var hosting: NSView!
    private var coordinator: AppCoordinator!

    override func setUp() async throws {
        coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = Self.snapshot()
        hosting = NSHostingView(
            rootView: DependencyReview(coordinator: coordinator).environment(MonogroveTheme())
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

    func testOpeningAnItemCostsTheSameHoweverManyProjectsItReaches() {
        let small = "finding:package-000@1.0.0"
        for wide in ["finding:cross-spawn@7.0.6", "release:typescript@8.0.0"] {
            var opensWide: [TimeInterval] = []
            var opensSmall: [TimeInterval] = []
            coordinator.reviewSelectionID = "finding:package-004@1.0.0"
            settle()
            for _ in 0..<9 {
                opensWide.append(time { coordinator.reviewSelectionID = wide })
                _ = time { coordinator.reviewSelectionID = "finding:package-004@1.0.0" }
                opensSmall.append(time { coordinator.reviewSelectionID = small })
                _ = time { coordinator.reviewSelectionID = "finding:package-004@1.0.0" }
            }
            // Compared with each other, so a busy Mac slows both alike.
            XCTAssertLessThan(opensWide.sorted()[4], 2 * opensSmall.sorted()[4], wide)
        }
    }

    func testClickingAQueueRowOpensIt() {
        // Rows start below the header band and the section title.
        click(x: 100, fromTop: 89 + 30)
        settle()
        XCTAssertEqual(coordinator.reviewSelectionID, "finding:package-000@1.0.0")
        click(x: 100, fromTop: 89)
        settle()
        XCTAssertEqual(coordinator.reviewSelectionID, "finding:cross-spawn@7.0.6")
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
        let check = CheckOutcome(status: "checked", reason: nil, lastAttempt: nil, lastSuccess: "2026-12-28T08:00:00Z", stale: false)
        func finding(_ package: String, _ version: String, severity: String, projects: Int) -> ReviewFinding {
            ReviewFinding(
                package: package, version: version, severity: severity,
                advisories: (0..<3).map {
                    ReviewAdvisory(id: "GHSA-\(package)-\($0)", summary: "Regular expression denial of service in \(package)", severity: severity, url: nil, fixedIn: ["8.0.0"])
                },
                fixedIn: ["8.0.0"], installs: projects,
                exposures: (0..<projects).map {
                    Exposure(project: String(format: "workspace-%03d/apps/web", $0), path: ["eslint@9.0.0", "execa@5.0.0", "\(package)@\(version)"], otherRoutes: $0 % 4)
                },
                check: check
            )
        }
        var snapshot = PreviewFixtures.reviewWorkspace
        snapshot.findings = (0..<300).map {
            finding(String(format: "package-%03d", $0), "1.0.0", severity: ["CRITICAL", "HIGH", "MODERATE", "LOW"][$0 % 4], projects: 1 + $0 % 7)
        } + [finding("cross-spawn", "7.0.6", severity: "CRITICAL", projects: 181)]
        let projects = snapshot.packages.first { $0.name == "typescript" }!.versionSpread.flatMap(\.projects)
        snapshot.releases = [ReleaseEvidence(
            title: nil, reviewCandidate: true, package: "typescript", version: "8.0.0", source: nil, publishedAt: nil,
            excerpt: nil, qualifier: "", check: check, projects: Array(projects.prefix(181)), deferredProjects: []
        )]
        return snapshot
    }
}
