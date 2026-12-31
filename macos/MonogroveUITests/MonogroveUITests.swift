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

    func testTabsAndAShortcutSwitchTheView() {
        launchFixture("projects")

        let packages = app.buttons["Packages"]
        XCTAssertTrue(app.textFields["Filter projects"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Projects"].isSelected)
        packages.click()
        XCTAssertTrue(app.tables["Packages"].waitForExistence(timeout: 3))
        XCTAssertTrue(packages.isSelected)
        app.buttons["Projects"].click()
        XCTAssertTrue(app.textFields["Filter projects"].waitForExistence(timeout: 3))
        // Last, because a shortcut makes macOS read the Recent Items menu. When one of
        // those is on another drive, its permission prompt takes the keys that follow.
        // StateTests covers the other tabs' shortcuts.
        app.typeKey("3", modifierFlags: .command)
        XCTAssertTrue(app.buttons["Copy prompt"].waitForExistence(timeout: 3))
    }

    @MainActor
    func testArrowKeysMoveBetweenTabs() throws {
        // Buttons only take keyboard focus with this on, and only the system setting turns it on.
        try XCTSkipUnless(
            NSApplication.shared.isFullKeyboardAccessEnabled,
            "Turn on Keyboard navigation in System Settings > Keyboard to run this test"
        )
        launchFixture("package-starred")
        let packages = app.buttons["Packages"]
        let prompt = app.buttons["Prompt"]
        XCTAssertTrue(packages.waitForExistence(timeout: 10))
        XCTAssertTrue(packages.isSelected)

        // UI tests can't see which SwiftUI button has focus, so go back
        // from Rescan, where focus starts, until the arrow moves the choice.
        for _ in 0..<4 where !prompt.isSelected {
            app.typeKey(.tab, modifierFlags: .shift)
            app.typeKey(.rightArrow, modifierFlags: [])
        }
        XCTAssertTrue(prompt.isSelected)
        app.typeKey(.leftArrow, modifierFlags: [])
        XCTAssertTrue(packages.isSelected)
    }

    func testAProjectOpensItsPanelAndAPackageLeadsBackToIt() {
        launchFixture("projects")

        let project = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "market-stalls")).firstMatch
        XCTAssertTrue(project.waitForExistence(timeout: 10))
        project.click()
        let package = app.buttons["Show minimist"]
        XCTAssertTrue(package.waitForExistence(timeout: 3))
        package.click()
        XCTAssertTrue(app.staticTexts["minimist"].waitForExistence(timeout: 3))
        let back = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "market-stalls")).firstMatch
        XCTAssertTrue(back.exists)
        back.click()
        XCTAssertTrue(package.waitForExistence(timeout: 3))
    }

    func testArrowKeysChooseAPackageAndClicksTickItsProjects() {
        launchFixture("package-starred")

        let table = app.tables["Packages"]
        XCTAssertTrue(table.waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts["New in 7.1.2"].exists)

        let project = element("museum-map")
        XCTAssertEqual(project.value as? String, "selected")
        project.click()
        XCTAssertTrue(project.waitForValue("not selected", timeout: 3))
        XCTAssertEqual(element("Version 7.0.2, Minor update, 3 projects").value as? String, "partly selected")

        table.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@", "next,")).firstMatch.click()
        XCTAssertTrue(app.staticTexts["New in 7.1.2"].waitForNonExistence(timeout: 3))
        table.typeKey(.downArrow, modifierFlags: [])
        XCTAssertTrue(app.staticTexts["New in 7.1.2"].waitForExistence(timeout: 3))
    }

    func testUpdatingNeedsATickAndACountdown() {
        launchFixture("plan")

        let update = app.buttons["Update 3 projects…"]
        XCTAssertTrue(update.waitForExistence(timeout: 10))
        update.click()

        let cancel = app.sheets.buttons["Cancel"].firstMatch
        let run = app.sheets.buttons["Update 3 projects"]
        XCTAssertTrue(cancel.waitForExistence(timeout: 3))
        XCTAssertFalse(run.isEnabled)

        app.sheets.descendants(matching: .any)["I’ve read the 3 commands"].firstMatch.click()
        // The state-level test uses a deterministic clock to prove that the tick
        // alone is not enough. UI automation can take longer than the countdown,
        // so this checks the change without racing the clock.
        XCTAssertTrue(run.waitForEnabled(timeout: 5))

        // XCUITest cannot deliver Command-period; StateTests covers that key.
        app.typeKey(.escape, modifierFlags: [])
        XCTAssertTrue(app.sheets.firstMatch.waitForNonExistence(timeout: 3))
        XCTAssertTrue(update.exists)
    }

    func testAPreviewedUpdateRunsThroughTheHelper() throws {
        let marker = isolatedConfigDirectory.appending(path: "mutation-executed")
        app.launchEnvironment["MONOGROVE_TEST_HELPER_PATH"] = try adversarialHelperURL().path()
        app.launchEnvironment["ADVERSARIAL_MODE"] = "ui-workflow"
        app.launchEnvironment["UI_MUTATION_MARKER"] = marker.path()
        app.launch()

        XCTAssertTrue(app.buttons["Packages"].waitForExistence(timeout: 10))
        app.buttons["Packages"].click()
        let preview = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Preview update")).firstMatch
        XCTAssertTrue(preview.waitForExistence(timeout: 10))
        preview.click()

        let update = app.buttons["Update 2 projects…"]
        XCTAssertTrue(update.waitForExistence(timeout: 5))
        XCTAssertFalse(FileManager.default.fileExists(atPath: marker.path()), "A preview must not run anything")
        update.click()

        let read = app.sheets.descendants(matching: .any)["I’ve read the 2 commands"].firstMatch
        let run = app.sheets.buttons["Update 2 projects"]
        XCTAssertTrue(read.waitForExistence(timeout: 3))
        read.click()
        XCTAssertTrue(run.waitForEnabled(timeout: 5))
        run.click()

        XCTAssertTrue(app.staticTexts["react updated in 2 projects"].waitForExistence(timeout: 10))
        XCTAssertTrue(
            FileManager.default.fileExists(atPath: marker.path()),
            "The protocol-backed execution request did not reach the helper"
        )
    }

    func testProgressErrorsAndResultsCanBeReadAloud() throws {
        launchFixture("progress")
        let progress = app.progressIndicators["Progress"]
        XCTAssertTrue(progress.waitForExistence(timeout: 10))
        let done = try XCTUnwrap(progress.value.flatMap { Double(String(describing: $0)) })
        XCTAssertEqual(done, 1.0 / 3, accuracy: 0.01)
        // Text shown on screen reads as a value, not a label.
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "value == %@", "1 of 3 done")).firstMatch.exists)

        launchFixture("error")
        XCTAssertTrue(app.staticTexts["Can’t update typescript"].waitForExistence(timeout: 10))

        launchFixture("failed")
        XCTAssertTrue(app.staticTexts["typescript failed in 1 of 3 projects"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["Retry weather-desk"].exists)
        XCTAssertTrue(app.buttons["Done"].isEnabled)
    }

    func testMajorStatesMatchTheirPictures() {
        for width in [1_280, 1_040] {
            for appearance in ["Light", "Dark"] {
                for fixture in [
                    "onboarding", "loading", "projects", "projects-open", "package-vulnerable", "plan", "progress", "result", "failed", "error", "prompt"
                ] {
                    launchFixture(fixture, width: width, appearance: appearance)
                    XCTAssertTrue(app.windows.firstMatch.waitForExistence(timeout: 10))
                    XCTAssertGreaterThanOrEqual(app.windows.firstMatch.frame.width, CGFloat(width))
                    capture(name: "\(fixture)-\(width)-\(appearance.lowercased())")
                }
            }
        }
    }

    /// Whatever kind of control SwiftUI makes of it.
    private func element(_ label: String) -> XCUIElement {
        app.descendants(matching: .any)[label].firstMatch
    }

    private func launchFixture(_ fixture: String, width: Int = 1_280, appearance: String = "Light") {
        if app.state != .notRunning {
            app.terminate()
        }
        app.launchEnvironment["MONOGROVE_UI_FIXTURE"] = fixture
        app.launchEnvironment["MONOGROVE_UI_WIDTH"] = String(width)
        app.launchEnvironment["MONOGROVE_UI_APPEARANCE"] = appearance
        app.launch()
    }

    private func capture(name: String) {
        let window = app.windows.firstMatch
        // XCUITest leaves the pointer wherever the last launch or test finished,
        // and a hover state there would change the picture. Park it over the empty
        // centre of the title bar, as when the baselines are recorded.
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
    func waitForEnabled(timeout: TimeInterval) -> Bool {
        let predicate = NSPredicate(format: "enabled == true")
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
