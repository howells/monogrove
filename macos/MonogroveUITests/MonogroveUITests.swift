import AppKit
import XCTest

@MainActor
final class MonogroveUITests: XCTestCase {
    private var app: XCUIApplication!
    private var isolatedConfigDirectory: URL!

    override func setUp() async throws {
        try await super.setUp()
        continueAfterFailure = false
        isolatedConfigDirectory = FileManager.default.temporaryDirectory
            .appending(path: "MonogroveUITests-\(UUID().uuidString)", directoryHint: .isDirectory)
        try FileManager.default.createDirectory(
            at: isolatedConfigDirectory,
            withIntermediateDirectories: true
        )
        app = XCUIApplication()
        app.launchEnvironment["XDG_CONFIG_HOME"] = isolatedConfigDirectory.path()
        app.launchEnvironment["HOME"] = isolatedConfigDirectory.path()
        // UI tests need a fresh scene on every launch. AppKit otherwise
        // remembers a previously closed test window outside our isolated HOME
        // and may start the next process with only its menu bar restored.
        app.launchArguments = ["-ApplePersistenceIgnoreState", "YES"]
    }

    override func tearDown() async throws {
        app?.terminate()
        if let isolatedConfigDirectory {
            try? FileManager.default.removeItem(at: isolatedConfigDirectory)
        }
        try await super.tearDown()
    }

    @MainActor
    func testApplicationLaunchesWithNativeTitlebar() {
        app.launch()
        let window = app.windows.firstMatch
        XCTAssertTrue(window.waitForExistence(timeout: 10))
        XCTAssertGreaterThanOrEqual(window.frame.width, 1_040)
    }

    @MainActor
    func testFirstLaunchExposesAccessibleOnboarding() {
        app.launch()

        XCTAssertTrue(
            app.staticTexts["Where are your projects?"]
                .waitForExistence(timeout: 10)
        )
        let chooseFolder = app.buttons["Choose a folder…"]
        XCTAssertTrue(chooseFolder.exists)
        XCTAssertTrue(chooseFolder.isEnabled)
        XCTAssertFalse(chooseFolder.label.isEmpty)
    }

    @MainActor
    func testNativeWorkspaceCommandsAreAvailable() {
        app.launch()
        XCTAssertTrue(app.menuBars.menuBarItems["Projects"].waitForExistence(timeout: 10))
        app.menuBars.menuBarItems["Projects"].click()
        XCTAssertTrue(app.menuItems["Choose Projects Folder…"].exists)
        XCTAssertTrue(app.menuItems["Rescan"].exists)
    }

    func testWorkspacePickerKeyboardAndAccessibilityStates() {
        launchFixture("workspace")

        let packageTable = app.tables["Packages"]
        XCTAssertTrue(packageTable.waitForExistence(timeout: 10))
        XCTAssertEqual(packageTable.elementType, .table)

        let trigger = app.buttons["Choose projects"]
        XCTAssertTrue(trigger.exists)
        trigger.click()

        let search = app.textFields["Search projects"]
        XCTAssertTrue(search.waitForExistence(timeout: 3))
        XCTAssertTrue(search.waitForKeyboardFocus(timeout: 3))
        search.typeText("scaffold")

        let scaffold = app.checkBoxes["scaffold"]
        XCTAssertTrue(scaffold.waitForExistence(timeout: 3))
        XCTAssertEqual(scaffold.elementType, .checkBox)
        XCTAssertFalse((scaffold.value as? String ?? "").isEmpty)
        scaffold.press(forDuration: 0)
        search.typeKey("a", modifierFlags: [.command])
        search.typeKey(.delete, modifierFlags: [])
        search.typeKey(.tab, modifierFlags: [])
        let tree = app.outlines["Project tree"]
        XCTAssertTrue(tree.waitForExistence(timeout: 3))
        tree.typeKey(.downArrow, modifierFlags: [])
        tree.typeKey(.space, modifierFlags: [])
        tree.typeKey(.return, modifierFlags: [])

        XCTAssertTrue(trigger.waitForExistence(timeout: 3))
        XCTAssertTrue(trigger.waitForKeyboardFocus(timeout: 3))
    }

    func testTabsSwitchTheWorkspaceView() {
        launchFixture("review")

        let packages = app.buttons["Packages"]
        let review = app.buttons["Review"]
        XCTAssertTrue(packages.waitForExistence(timeout: 10))
        XCTAssertTrue(review.isSelected)
        packages.click()
        XCTAssertTrue(app.tables["Packages"].waitForExistence(timeout: 3))
        XCTAssertTrue(packages.isSelected)
        review.click()
        XCTAssertTrue(app.staticTexts["Dependency review"].waitForExistence(timeout: 3))
    }

    @MainActor
    func testArrowKeysMoveBetweenTabs() throws {
        // Buttons only take keyboard focus with this on, and only the system setting turns it on.
        try XCTSkipUnless(
            NSApplication.shared.isFullKeyboardAccessEnabled,
            "Turn on Keyboard navigation in System Settings > Keyboard to run this test"
        )
        launchFixture("review")
        let review = app.buttons["Review"]
        let packages = app.buttons["Packages"]
        XCTAssertTrue(review.waitForExistence(timeout: 10))
        XCTAssertTrue(review.isSelected)

        // UI tests can't see which SwiftUI button has focus, so go back
        // from Rescan, where focus starts, until the arrow moves the choice.
        for _ in 0..<3 where !packages.isSelected {
            app.typeKey(.tab, modifierFlags: .shift)
            app.typeKey(.rightArrow, modifierFlags: [])
        }
        XCTAssertTrue(packages.isSelected)
        app.typeKey(.leftArrow, modifierFlags: [])
        XCTAssertTrue(review.isSelected)
    }

    func testProjectTargetCollectionKeyboardSelectionContract() {
        launchFixture("workspace")

        let table = app.tables["Projects to update"]
        XCTAssertTrue(table.waitForExistence(timeout: 10))
        let checkboxes = table.checkBoxes
        let checkboxCount = checkboxes.count
        XCTAssertGreaterThanOrEqual(checkboxCount, 2)
        let before = (0..<checkboxCount).map {
            checkboxes.element(boundBy: $0).value as? String
        }

        table.click()
        table.typeKey(.downArrow, modifierFlags: [])
        let afterPlainArrow = (0..<checkboxCount).map {
            checkboxes.element(boundBy: $0).value as? String
        }
        XCTAssertEqual(afterPlainArrow, before, "Plain arrow navigation must not toggle targets")

        table.typeKey(.space, modifierFlags: [])
        let afterSpace = (0..<checkboxCount).map {
            checkboxes.element(boundBy: $0).value as? String
        }
        XCTAssertNotEqual(afterSpace, before)

        table.typeKey("a", modifierFlags: [.command])
        let firstEligible = (0..<checkboxCount)
            .map { checkboxes.element(boundBy: $0) }
            .first(where: \.isEnabled)
        XCTAssertTrue(firstEligible?.waitForValue("checked", timeout: 3) == true)
        for index in 0..<checkboxCount {
            let checkbox = checkboxes.element(boundBy: index)
            if checkbox.isEnabled {
                XCTAssertEqual(checkbox.value as? String, "checked")
            }
        }
    }

    func testSplitterHasNativeRoleValueAndKeyboardActions() {
        launchFixture("workspace")

        let splitter = app.descendants(matching: .splitter)
            .matching(identifier: "Package detail pane splitter")
            .firstMatch
        XCTAssertTrue(splitter.waitForExistence(timeout: 10))
        XCTAssertEqual(splitter.elementType, .splitter)
        let originalValue = splitter.value.map { String(describing: $0) }
        XCTAssertNotNil(originalValue)
        splitter.click()
        splitter.typeKey(.downArrow, modifierFlags: [])
        XCTAssertNotEqual(splitter.value.map { String(describing: $0) }, originalValue)
        splitter.typeKey(.upArrow, modifierFlags: [.shift])
        splitter.typeKey(.home, modifierFlags: [])
        XCTAssertNotNil(splitter.value)
    }

    func testDestructiveConfirmationRequiresAcknowledgementAndCountdown() {
        launchFixture("plan")

        let planRun = app.buttons["Run update…"]
        XCTAssertTrue(planRun.waitForExistence(timeout: 10))
        planRun.click()

        let cancel = app.sheets.buttons["Cancel"]
        let acknowledge = app.sheets.checkBoxes[
            "I reviewed the commands and understand these project files will change."
        ]
        let run = app.sheets.buttons["Run update"]
        XCTAssertTrue(cancel.waitForExistence(timeout: 3))
        XCTAssertTrue(cancel.waitForKeyboardFocus(timeout: 3))
        XCTAssertFalse(run.isEnabled)

        acknowledge.click()
        // The state-level test uses a deterministic clock to prove that
        // acknowledgement alone is insufficient. UI automation can take
        // longer than the three-second countdown on a loaded CI host, so this
        // test verifies the observable transition without racing wall time.
        XCTAssertTrue(run.waitForEnabled(timeout: 5))

        // XCUITest cannot deliver Command-period; StateTests covers that key.
        app.typeKey(.escape, modifierFlags: [])
        XCTAssertFalse(app.sheets.firstMatch.exists)
        XCTAssertTrue(planRun.waitForKeyboardFocus(timeout: 3))
    }

    func testProtocolBackedDryRunConfirmationAndExecution() throws {
        let marker = isolatedConfigDirectory.appending(path: "mutation-executed")
        app.launchEnvironment["MONOGROVE_TEST_HELPER_PATH"] = try adversarialHelperURL().path()
        app.launchEnvironment["ADVERSARIAL_MODE"] = "ui-workflow"
        app.launchEnvironment["UI_MUTATION_MARKER"] = marker.path()
        app.launch()

        let review = app.buttons["Dry run"]
        XCTAssertTrue(review.waitForExistence(timeout: 10))
        review.click()

        let planRun = app.buttons["Run update…"]
        XCTAssertTrue(planRun.waitForExistence(timeout: 5))
        planRun.click()

        let acknowledge = app.sheets.checkBoxes[
            "I reviewed the commands and understand these project files will change."
        ]
        let run = app.sheets.buttons["Run update"]
        XCTAssertTrue(acknowledge.waitForExistence(timeout: 3))
        acknowledge.click()
        XCTAssertTrue(run.waitForEnabled(timeout: 5))
        run.click()

        XCTAssertTrue(app.staticTexts["Update complete"].waitForExistence(timeout: 10))
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: marker.path()),
            "The protocol-backed execution request did not reach the helper"
        )
        XCTAssertTrue(app.staticTexts["2 of 2 updates applied."].exists)
    }

    func testProgressErrorAndResultsExposeMeaningfulAccessibleState() {
        launchFixture("progress")
        let progress = app.progressIndicators
            .matching(NSPredicate(format: "label CONTAINS %@", "Running update"))
            .firstMatch
        XCTAssertTrue(progress.waitForExistence(timeout: 10))
        XCTAssertEqual(progress.value.map { String(describing: $0) }, "0.5")

        launchFixture("error")
        XCTAssertTrue(
            app.staticTexts[
                "Update error: This plan is out of date. Run a new dry run."
            ].waitForExistence(timeout: 10)
        )

        launchFixture("result")
        XCTAssertTrue(app.staticTexts["Update finished with errors"].waitForExistence(timeout: 10))
        XCTAssertTrue(
            app.staticTexts[
                "pnpm is unavailable for 1 update. Install pnpm, then rescan and try again."
            ].exists
        )
        XCTAssertTrue(app.buttons["Done"].isEnabled)
    }

    func testDeterministicMajorStateScreenshotsAtBothWidthsAndAppearances() {
        for width in [1_280, 1_040] {
            for appearance in ["Light", "Dark"] {
                for fixture in [
                    "onboarding", "loading", "workspace", "plan", "progress", "result", "error"
                ] {
                    launchFixture(
                        fixture,
                        width: width,
                        appearance: appearance,
                        interactionSized: false
                    )
                    XCTAssertTrue(app.windows.firstMatch.waitForExistence(timeout: 10))
                    XCTAssertGreaterThanOrEqual(app.windows.firstMatch.frame.width, CGFloat(width))
                    capture(name: "\(fixture)-\(width)-\(appearance.lowercased())")
                }
            }
        }
    }

    /// Exercises the complete visual-state matrix on GitHub's Intel runner
    /// without comparing it to Apple-Silicon pixel baselines.
    ///
    /// AppKit text is rasterized differently on x86_64 and arm64, so an exact
    /// cross-architecture comparison reports widespread differences even when
    /// the rendered interface is correct. The hosted Intel runner also stalls
    /// for roughly a minute whenever XCUITest synthesizes a pointer or keyboard
    /// event. This smoke test deliberately uses only process launches and native
    /// window captures: it still proves that every fixture renders at both
    /// supported widths and appearances, while the full interaction and strict
    /// pixel suite remains the release gate on Apple Silicon.
    func testCIRendersEveryMajorStateAtBothWidthsAndAppearances() {
        for width in [1_280, 1_040] {
            for appearance in ["Light", "Dark"] {
                for fixture in [
                    "onboarding", "loading", "workspace", "review", "plan", "progress", "result", "error"
                ] {
                    launchFixture(
                        fixture,
                        width: width,
                        appearance: appearance,
                        interactionSized: false
                    )
                    let window = app.windows.firstMatch
                    XCTAssertTrue(
                        window.waitForExistence(timeout: 10),
                        "\(fixture) did not produce a native window"
                    )
                    XCTAssertGreaterThanOrEqual(window.frame.width, CGFloat(width))

                    let screenshot = window.screenshot()
                    XCTAssertGreaterThan(
                        screenshot.pngRepresentation.count,
                        10_000,
                        "\(fixture) produced an unexpectedly empty capture"
                    )
                    let attachment = XCTAttachment(screenshot: screenshot)
                    attachment.name = "ci-\(fixture)-\(width)-\(appearance.lowercased())"
                    attachment.lifetime = .keepAlways
                    add(attachment)
                }
            }
        }
    }

    private func launchFixture(
        _ fixture: String,
        width: Int = 1_280,
        appearance: String = "Light",
        interactionSized: Bool = true
    ) {
        if app.state != .notRunning {
            app.terminate()
        }
        app.launchEnvironment["MONOGROVE_UI_FIXTURE"] = fixture
        app.launchEnvironment["MONOGROVE_UI_WIDTH"] = String(width)
        app.launchEnvironment["MONOGROVE_UI_INTERACTION_FIXTURE"] = interactionSized ? "1" : "0"
        app.launchEnvironment["MONOGROVE_UI_APPEARANCE"] = appearance
        app.launch()
    }

    private func capture(name: String) {
        let window = app.windows.firstMatch
        // XCUITest leaves the pointer wherever the preceding launch or test
        // happened to finish. AppKit hover states are real UI, so capturing at
        // that arbitrary position makes an otherwise identical baseline flaky.
        // Park the pointer over the inert centre of the titlebar before every
        // visual assertion; this also mirrors how the baselines are recorded.
        window.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.02)).hover()
        let screenshot = window.screenshot()
        let attachment = XCTAttachment(screenshot: screenshot)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)

        guard let png = screenshot.image.pngData else {
            return XCTFail("Could not encode screenshot \(name)")
        }
        if let output = ProcessInfo.processInfo.environment["MONOGROVE_RECORD_BASELINES"] {
            // Hosted UI-test runners cannot always write outside their test
            // container. `attachments` keeps the already-added PNG in the
            // xcresult bundle so the baseline refresh can export it safely.
            if output == "attachments" {
                return
            }
            let directory = URL(fileURLWithPath: output, isDirectory: true)
            do {
                try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
                try png.write(to: directory.appending(path: "\(name).png"), options: .atomic)
            } catch {
                XCTFail("Could not record baseline \(name): \(error)")
            }
            return
        }

        let bundle = Bundle(for: Self.self)
        let baselineURL = bundle.url(forResource: name, withExtension: "png", subdirectory: "Baselines")
            ?? bundle.url(forResource: name, withExtension: "png")
        guard let baselineURL,
              let baseline = NSImage(contentsOf: baselineURL) else {
            return XCTFail("Missing checked-in screenshot baseline \(name).png")
        }
        let comparison = PixelComparison.compare(
            actual: screenshot.image,
            expected: baseline,
            channelThreshold: 12
        )
        if let diff = comparison.diffPNG {
            let diffAttachment = XCTAttachment(data: diff, uniformTypeIdentifier: "public.png")
            diffAttachment.name = "\(name)-diff-\(String(format: "%.3f", comparison.differenceRatio))"
            diffAttachment.lifetime = .keepAlways
            add(diffAttachment)
        }
        XCTAssertLessThanOrEqual(
            comparison.differenceRatio,
            0.01,
            "\(name) differs from its baseline by \(comparison.differenceRatio * 100)% of pixels"
        )
    }

    private func adversarialHelperURL() throws -> URL {
        var directory = Bundle(for: Self.self).bundleURL.deletingLastPathComponent()
        for _ in 0..<8 {
            let candidate = directory.appending(path: "AdversarialHelper")
            if FileManager.default.isExecutableFile(atPath: candidate.path()) {
                return candidate
            }
            directory.deleteLastPathComponent()
        }
        throw CocoaError(.fileNoSuchFile)
    }
}

private extension XCUIElement {
    var hasKeyboardFocus: Bool {
        (value(forKey: "hasKeyboardFocus") as? Bool) == true
    }

    func waitForEnabled(timeout: TimeInterval) -> Bool {
        let predicate = NSPredicate(format: "enabled == true")
        let expectation = XCTNSPredicateExpectation(predicate: predicate, object: self)
        return XCTWaiter.wait(for: [expectation], timeout: timeout) == .completed
    }

    func waitForKeyboardFocus(timeout: TimeInterval) -> Bool {
        let predicate = NSPredicate { object, _ in
            (object as? XCUIElement)?.hasKeyboardFocus == true
        }
        let expectation = XCTNSPredicateExpectation(predicate: predicate, object: self)
        return XCTWaiter.wait(for: [expectation], timeout: timeout) == .completed
    }

    func waitForValue(_ expectedValue: String, timeout: TimeInterval) -> Bool {
        let predicate = NSPredicate { object, _ in
            (object as? XCUIElement)?.value as? String == expectedValue
        }
        let expectation = XCTNSPredicateExpectation(predicate: predicate, object: self)
        return XCTWaiter.wait(for: [expectation], timeout: timeout) == .completed
    }
}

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

private enum PixelComparison {
    struct Result {
        let differenceRatio: Double
        let diffPNG: Data?
    }

    static func compare(
        actual: NSImage,
        expected: NSImage,
        channelThreshold: UInt8
    ) -> Result {
        guard let actualImage = actual.cgImage(forProposedRect: nil, context: nil, hints: nil),
              let expectedImage = expected.cgImage(forProposedRect: nil, context: nil, hints: nil),
              actualImage.width == expectedImage.width,
              actualImage.height == expectedImage.height else {
            return Result(differenceRatio: 1, diffPNG: nil)
        }

        let width = actualImage.width
        let height = actualImage.height
        let actualPixels = rgbaPixels(from: actualImage)
        let expectedPixels = rgbaPixels(from: expectedImage)
        guard actualPixels.count == expectedPixels.count else {
            return Result(differenceRatio: 1, diffPNG: nil)
        }

        var different = 0
        var diffPixels = [UInt8](repeating: 0, count: actualPixels.count)
        for pixel in 0..<(width * height) {
            let offset = pixel * 4
            let differs = (0..<4).contains { channel in
                abs(Int(actualPixels[offset + channel]) - Int(expectedPixels[offset + channel]))
                    > Int(channelThreshold)
            }
            if differs {
                different += 1
                diffPixels[offset] = 255
                diffPixels[offset + 1] = 32
                diffPixels[offset + 2] = 32
                diffPixels[offset + 3] = 255
            } else {
                diffPixels[offset] = expectedPixels[offset] / 3
                diffPixels[offset + 1] = expectedPixels[offset + 1] / 3
                diffPixels[offset + 2] = expectedPixels[offset + 2] / 3
                diffPixels[offset + 3] = 255
            }
        }
        return Result(
            differenceRatio: Double(different) / Double(max(width * height, 1)),
            diffPNG: png(from: diffPixels, width: width, height: height)
        )
    }

    private static func rgbaPixels(from image: CGImage) -> [UInt8] {
        let width = image.width
        let height = image.height
        var pixels = [UInt8](repeating: 0, count: width * height * 4)
        pixels.withUnsafeMutableBytes { bytes in
            guard let context = CGContext(
                data: bytes.baseAddress,
                width: width,
                height: height,
                bitsPerComponent: 8,
                bytesPerRow: width * 4,
                space: CGColorSpace(name: CGColorSpace.sRGB)!,
                bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
            ) else { return }
            context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
        }
        return pixels
    }

    private static func png(from pixels: [UInt8], width: Int, height: Int) -> Data? {
        guard let representation = NSBitmapImageRep(
            bitmapDataPlanes: nil,
            pixelsWide: width,
            pixelsHigh: height,
            bitsPerSample: 8,
            samplesPerPixel: 4,
            hasAlpha: true,
            isPlanar: false,
            colorSpaceName: .deviceRGB,
            bitmapFormat: [],
            bytesPerRow: width * 4,
            bitsPerPixel: 32
        ), let destination = representation.bitmapData else {
            return nil
        }
        pixels.withUnsafeBytes { source in
            destination.update(from: source.bindMemory(to: UInt8.self).baseAddress!, count: pixels.count)
        }
        return representation.representation(
            using: NSBitmapImageRep.FileType.png,
            properties: [:]
        )
    }
}
