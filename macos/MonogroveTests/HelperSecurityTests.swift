import Foundation
import Testing
@testable import Monogrove

@Suite("Release helper security")
struct HelperSecurityTests {
    @Test("Security.framework returns a certificate Team ID")
    func readsTeamIdentifierFromSignedExecutable() throws {
        // The native build requires Xcode, so every supported development and
        // CI machine has at least one Apple-signed Xcode executable available.
        // Reading its Team ID exercises SecCodeCopySigningInformation for real;
        // a mock would not catch accidentally omitting kSecCSSigningInformation.
        let applications = URL(fileURLWithPath: "/Applications", isDirectory: true)
        let candidates = try FileManager.default.contentsOfDirectory(
            at: applications,
            includingPropertiesForKeys: nil,
            options: [.skipsHiddenFiles]
        )
            .filter { $0.lastPathComponent.hasPrefix("Xcode") && $0.pathExtension == "app" }
            .map { $0.appending(path: "Contents/MacOS/Xcode", directoryHint: .notDirectory) }

        let teamIdentifier = candidates.lazy.compactMap {
            StaticSignatureHelperVerifier.teamIdentifier(at: $0)
        }.first

        #expect(teamIdentifier == "59GAB85EFG")
    }
}
