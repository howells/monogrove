import Foundation
import Security

protocol HelperVerifying: Sendable {
    func verify(executableURL: URL) throws
}

struct DevelopmentHelperVerifier: HelperVerifying {
    func verify(executableURL: URL) throws {}
}

struct StaticSignatureHelperVerifier: HelperVerifying {
    func verify(executableURL: URL) throws {
        var staticCode: SecStaticCode?
        let createStatus = SecStaticCodeCreateWithPath(executableURL as CFURL, [], &staticCode)
        guard createStatus == errSecSuccess, let staticCode else {
            throw CoreClientError.untrustedHelper("The helper signature could not be inspected.")
        }
        guard let applicationTeam = Self.teamIdentifierForSelf(),
              Self.isValidTeamIdentifier(applicationTeam),
              let helperTeam = Self.teamIdentifier(for: staticCode),
              applicationTeam == helperTeam else {
            throw CoreClientError.untrustedHelper("The helper and application signing teams do not match.")
        }

        var requirement: SecRequirement?
        let requirementStatus = SecRequirementCreateWithString(
            Self.developerIDRequirement(teamIdentifier: applicationTeam) as CFString,
            [],
            &requirement
        )
        guard requirementStatus == errSecSuccess, let requirement else {
            throw CoreClientError.untrustedHelper("The helper trust requirement could not be created.")
        }
        let flags = SecCSFlags(rawValue: kSecCSCheckAllArchitectures)
        let validity = SecStaticCodeCheckValidity(staticCode, flags, requirement)
        guard validity == errSecSuccess else {
            throw CoreClientError.untrustedHelper(
                "The helper is not signed for every architecture by the application's Developer ID team."
            )
        }
    }

    static func developerIDRequirement(teamIdentifier: String) -> String {
        """
        anchor apple generic \
        and certificate 1[field.1.2.840.113635.100.6.2.6] exists \
        and certificate leaf[field.1.2.840.113635.100.6.1.13] exists \
        and certificate leaf[subject.OU] = "\(teamIdentifier)"
        """
    }

    /// Reads the Developer Team ID embedded in a signed executable.
    ///
    /// This small URL-based seam exists so the unit suite can exercise the
    /// real Security.framework lookup against Xcode's Apple-signed executable.
    /// It guards the exact API behavior relied on by release builds without
    /// weakening the production verification path or inventing a mock result.
    static func teamIdentifier(at executableURL: URL) -> String? {
        var code: SecStaticCode?
        guard SecStaticCodeCreateWithPath(executableURL as CFURL, [], &code) == errSecSuccess,
              let code else { return nil }
        return teamIdentifier(for: code)
    }

    private static func isValidTeamIdentifier(_ value: String) -> Bool {
        !value.isEmpty && value.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber) }
    }

    private static func teamIdentifierForSelf() -> String? {
        guard let executableURL = Bundle.main.executableURL else { return nil }
        return teamIdentifier(at: executableURL)
    }

    private static func teamIdentifier(for code: SecStaticCode) -> String? {
        var information: CFDictionary?
        // Security.framework's default information dictionary intentionally
        // omits certificate-backed fields such as `teamid`. This differs from
        // `codesign -dv`, which made this easy to miss during development: the
        // bundle and helper could both display the right Team ID in Terminal
        // while a release build saw `nil` here and rejected the helper.
        //
        // Request signing information explicitly so Developer ID releases can
        // compare the two Team IDs before the helper process is launched.
        let flags = SecCSFlags(rawValue: kSecCSSigningInformation)
        guard SecCodeCopySigningInformation(code, flags, &information) == errSecSuccess else {
            return nil
        }
        return (information as? [String: Any])?[kSecCodeInfoTeamIdentifier as String] as? String
    }
}

enum HelperLocator {
    static func bundledHelperURL(bundle: Bundle = .main) throws -> URL {
        guard let resources = bundle.resourceURL else {
            throw CoreClientError.helperNotFound
        }
        let helper = resources.appending(path: "monogrove", directoryHint: .notDirectory)
        let canonicalResources = resources.resolvingSymlinksInPath().standardizedFileURL
        let canonicalParent = helper.deletingLastPathComponent().resolvingSymlinksInPath().standardizedFileURL
        guard canonicalParent == canonicalResources else {
            throw CoreClientError.untrustedHelper("The bundled helper is outside application resources.")
        }
        return helper
    }

    static var productionVerifier: any HelperVerifying {
#if DEBUG || MONOGROVE_UNSIGNED_BUILD
        DevelopmentHelperVerifier()
#else
        StaticSignatureHelperVerifier()
#endif
    }
}
