import AppKit
import Foundation
import XCTest
@testable import Monogrove

final class ProtocolAndSafetyTests: XCTestCase {
    func testSharedGoContractCorpusDecodesInSwift() throws {
        let directory = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appending(path: "contracts/desktop-v1")

        let requestLines = try lines(in: directory.appending(path: "requests.ndjson"))
        XCTAssertEqual(requestLines.count, 14)
        for line in requestLines {
            _ = try JSONDecoder().decode(ProtocolRequest.self, from: line)
        }

        let responseLines = try lines(in: directory.appending(path: "responses.ndjson"))
        XCTAssertEqual(responseLines.count, 14)
        try assertTypedResponse(responseLines[0], as: BootstrapResponse.self)
        try assertTypedResponse(responseLines[1], as: SetRootResponse.self)
        try assertTypedResponse(responseLines[2], as: Snapshot.self)
        try assertTypedResponse(responseLines[3], as: UpdatePlan.self)
        try assertTypedResponse(responseLines[4], as: UpdatePlan.self)
        try assertTypedResponse(responseLines[5], as: UpdateRun.self)
        try assertTypedResponse(responseLines[6], as: UpdateRun.self)
        try assertTypedResponse(responseLines[7], as: AppUpdateInfo.self)
        try assertTypedResponse(responseLines[8], as: JSONValue.self)
        try assertTypedResponse(responseLines[9], as: JSONValue.self)
        guard case .failure(
            id: UUID(uuidString: "00000000-0000-0000-0000-000000000011")!,
            error: ProtocolFailure(
                code: "desktop/stale-plan",
                message: "The update plan must be reviewed again."
            )
        ) = try ProtocolFrame.decodeStrict(from: responseLines[10]) else {
            return XCTFail("Expected the typed stale-plan failure")
        }
        try assertTypedResponse(responseLines[11], as: WrittenPrompt.self)
        try assertTypedResponse(responseLines[12], as: EmptyParams.self)
        try assertTypedResponse(responseLines[13], as: EmptyParams.self)

        let eventLines = try lines(in: directory.appending(path: "events.ndjson"))
        XCTAssertEqual(eventLines.count, 2)
        guard case .event(
            name: "loadProgress",
            requestID: UUID(uuidString: "00000000-0000-0000-0000-000000000003"),
            payload: let loadPayload
        ) = try ProtocolFrame.decodeStrict(from: eventLines[0]) else {
            return XCTFail("Expected the typed load progress event")
        }
        XCTAssertEqual(
            try loadPayload.decode(LoadProgress.self),
            LoadProgress(done: 10, total: 100)
        )
        guard case .event(
            name: "updateProgress",
            requestID: UUID(uuidString: "00000000-0000-0000-0000-000000000006"),
            payload: let updatePayload
        ) = try ProtocolFrame.decodeStrict(from: eventLines[1]) else {
            return XCTFail("Expected the typed update progress event")
        }
        let updateProgress = try updatePayload.decode(UpdateProgress.self)
        XCTAssertNil(updateProgress.current)
        XCTAssertEqual(updateProgress.finished?.project, "alpha")
        XCTAssertEqual(updateProgress.done, 1)
        XCTAssertEqual(updateProgress.total, 2)
    }

    func testStrictProtocolRejectsUnknownEnvelopeField() throws {
        let id = UUID()
        let data = Data("{\"id\":\"\(id.uuidString)\",\"result\":{},\"surprise\":true}".utf8)
        XCTAssertThrowsError(try ProtocolFrame.decodeStrict(from: data))
    }

    func testStrictProtocolRejectsResultAndErrorTogether() throws {
        let id = UUID()
        let data = Data("{\"id\":\"\(id.uuidString)\",\"result\":{},\"error\":{\"code\":\"x\",\"message\":\"x\"}}".utf8)
        XCTAssertThrowsError(try ProtocolFrame.decodeStrict(from: data))
    }

    func testStrictProtocolRejectsNonStringEventRequestID() throws {
        let data = Data("""
        {"event":"loadProgress","requestId":42,"payload":{"done":1,"total":1}}
        """.utf8)
        XCTAssertThrowsError(try ProtocolFrame.decodeStrict(from: data))
    }

    func testStrictProtocolRejectsUnknownErrorField() throws {
        let id = UUID()
        let data = Data("""
        {"id":"\(id.uuidString)","error":{"code":"core/internal","message":"failed","extra":true}}
        """.utf8)
        XCTAssertThrowsError(try ProtocolFrame.decodeStrict(from: data))
    }

    func testStrictProtocolPreservesBooleanAndNumericEventPayloads() throws {
        let data = Data("""
        {"event":"loadProgress","payload":{"enabled":true,"done":1}}
        """.utf8)
        guard case .event(_, _, let payload) = try ProtocolFrame.decodeStrict(from: data),
              case .object(let object) = payload else {
            return XCTFail("Expected an event object payload")
        }
        XCTAssertEqual(object["enabled"], .bool(true))
        XCTAssertEqual(object["done"], .number(1))
    }

    func testHTTPSURLValidation() {
        XCTAssertTrue(URLSafety.isSafeHTTPS(URL(string: "https://monogrove.com/update")!))
        XCTAssertFalse(URLSafety.isSafeHTTPS(URL(string: "http://monogrove.com/update")!))
        XCTAssertFalse(URLSafety.isSafeHTTPS(URL(string: "file:///tmp/update")!))
    }

    func testAdvisoryURLRejectsCredentialsAndMissingHost() {
        XCTAssertTrue(URLSafety.isSafeAdvisory(URL(string: "https://github.com/advisories/GHSA-123")!))
        XCTAssertFalse(URLSafety.isSafeAdvisory(URL(string: "https://user:pass@example.com/advisory")!))
        XCTAssertFalse(URLSafety.isSafeAdvisory(URL(string: "https:///advisory")!))
    }

    func testSnapshotDecodesMissingOptionalCollections() throws {
        let json = """
        {
          "rootDir":"/tmp",
          "stats":{"totalProjects":0,"totalDependencies":0,"uniqueDependencies":0,"currentCount":0,"patchCount":0,"minorCount":0,"majorCount":0,"criticalCount":0,"scanTimeMs":1},
          "packages":[],"projects":[],"availableProjects":[],"repositories":[],"starredPackages":[],"projectFilter":[],
          "registryErrors":0,"advisoryErrors":0
        }
        """
        let snapshot = try JSONDecoder().decode(Snapshot.self, from: Data(json.utf8))
        XCTAssertNil(snapshot.registryErrorDetails)
        XCTAssertNil(snapshot.advisoryErrorDetails)
    }

    func testRequestsEncodeProjectNamesRatherThanFilesystemPaths() throws {
        let load = ProtocolRequest(
            id: UUID(),
            method: .load,
            params: try JSONValue.encode(LoadParams(projectFilter: ["alpha", "web"]))
        )
        let run = ProtocolRequest(
            id: UUID(),
            method: .runUpdate,
            params: try JSONValue.encode(UpdateRequest(
                planId: "plan-1",
                package: "react",
                projects: ["alpha", "web"],
                strategy: .latest
            ))
        )
        let bulk = ProtocolRequest(
            id: UUID(),
            method: .dryRunProjectUpdateAll,
            params: try JSONValue.encode(ProjectUpdateRequest(
                planId: nil,
                projects: ["alpha", "web"],
                strategy: .nextMajor
            ))
        )
        for request in [load, run, bulk] {
            let encoded = try JSONEncoder().encode(request)
            let text = String(decoding: encoded, as: UTF8.self)
            XCTAssertTrue(text.contains("\"alpha\""))
            XCTAssertTrue(text.contains("\"web\""))
            XCTAssertFalse(text.contains("/Users/"))
        }
    }

    func testUpdateInfoDecodesGoRFC3339Timestamp() throws {
        let json = """
        {"version":"0.3.1","releaseNotesHtml":"Notes","downloadUrl":"https://monogrove.com/a.dmg","downloadSizeBytes":12,"publishedAt":"2026-07-30T17:00:00Z","minimumOsVersion":"26.0"}
        """
        let info = try JSONDecoder().decode(AppUpdateInfo.self, from: Data(json.utf8))
        XCTAssertEqual(info.publishedAt, "2026-07-30T17:00:00Z")
    }

    func testUpdateTargetDecodesOutcomeAndOutputBudgetMetadata() throws {
        let json = """
        {"project":"alpha","path":"/tmp/alpha","packageManager":"pnpm","kind":"dependency","oldVersion":"1","newVersion":"2","severity":"major","command":"pnpm add x@2","outputTruncated":true,"outputOmitted":true,"mutationApplied":true,"outcomeUnknown":false}
        """
        let target = try JSONDecoder().decode(UpdateTarget.self, from: Data(json.utf8))
        XCTAssertEqual(target.outputTruncated, true)
        XCTAssertEqual(target.outputOmitted, true)
        XCTAssertEqual(target.mutationApplied, true)
        XCTAssertEqual(target.outcomeUnknown, false)
    }

    func testTextColorsMeetContrastInLightAndDarkAppearances() throws {
        // Muted text turns to secondary ink on a selected row and on the tab groove.
        let backgrounds: [(name: String, background: NSColor, text: [NSColor])] = [
            ("surface", MonogroveColors.surface, [MonogroveColors.ink, MonogroveColors.ink2, MonogroveColors.muted]),
            ("surface2", MonogroveColors.surface2, [MonogroveColors.ink, MonogroveColors.ink2, MonogroveColors.muted]),
            ("hover", MonogroveColors.hover, [MonogroveColors.ink, MonogroveColors.ink2, MonogroveColors.muted]),
            ("selection", MonogroveColors.selection, [MonogroveColors.ink, MonogroveColors.ink2]),
            ("tabTrack", MonogroveColors.tabTrack, [MonogroveColors.ink, MonogroveColors.ink2]),
            ("raisedTab", MonogroveColors.raisedTab, [MonogroveColors.ink])
        ]
        for appearanceName in [NSAppearance.Name.aqua, .darkAqua] {
            let appearance = try XCTUnwrap(NSAppearance(named: appearanceName))
            appearance.performAsCurrentDrawingAppearance {
                for (name, background, text) in backgrounds {
                    for (index, color) in text.enumerated() {
                        guard let foreground = color.usingColorSpace(.sRGB), let behind = background.usingColorSpace(.sRGB) else {
                            XCTFail("Could not resolve the colours for \(name)")
                            continue
                        }
                        XCTAssertGreaterThanOrEqual(
                            contrastRatio(foreground, behind), 4.5,
                            "Text \(index) on \(name) failed WCAG contrast in \(appearanceName.rawValue)"
                        )
                    }
                }
            }
        }
    }

    private func lines(in url: URL) throws -> [Data] {
        try String(contentsOf: url, encoding: .utf8)
            .split(whereSeparator: \.isNewline)
            .map { Data($0.utf8) }
    }

    private func assertTypedResponse<Value: Decodable & Sendable>(
        _ line: Data,
        as type: Value.Type
    ) throws {
        guard case .response(let id, let frame) = try ProtocolFrame.decodeStrict(from: line) else {
            return XCTFail("Response corpus contained a non-response frame")
        }
        _ = try CoreClient.decodeTypedResponse(from: frame, expectedID: id, as: type)
    }

    private func contrastRatio(_ lhs: NSColor, _ rhs: NSColor) -> Double {
        let brighter = max(relativeLuminance(lhs), relativeLuminance(rhs))
        let darker = min(relativeLuminance(lhs), relativeLuminance(rhs))
        return (brighter + 0.05) / (darker + 0.05)
    }

    private func relativeLuminance(_ color: NSColor) -> Double {
        func channel(_ value: CGFloat) -> Double {
            let component = Double(value)
            return component <= 0.04045
                ? component / 12.92
                : pow((component + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * channel(color.redComponent)
            + 0.7152 * channel(color.greenComponent)
            + 0.0722 * channel(color.blueComponent)
    }
}
