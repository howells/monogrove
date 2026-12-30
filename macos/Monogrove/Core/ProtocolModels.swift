import Foundation

enum DesktopMethod: String, Codable, Sendable {
    case bootstrap
    case setRoot
    case load
    case writePrompt
    case deferRelease
    case setAdvisoryPermission
    case starPackage
    case markProject
    case dryRunUpdate
    case dryRunProjectUpdateAll
    case runUpdate
    case runProjectUpdateAll
    case checkForUpdate
    case installCLI
    case cancel
}

struct ProtocolRequest: Codable, Sendable {
    let id: UUID
    let method: DesktopMethod
    let params: JSONValue
}

struct ProtocolFailure: Codable, LocalizedError, Equatable, Sendable {
    let code: String
    let message: String

    var errorDescription: String? { message }
}

enum ProtocolFrame: Equatable, Sendable {
    // Keep the original response bytes so CoreClient can decode a large typed
    // result exactly once after routing it to the matching continuation.
    case response(id: UUID, frame: Data)
    case failure(id: UUID, error: ProtocolFailure)
    case event(name: String, requestID: UUID?, payload: JSONValue)

    static func decodeStrict(from data: Data) throws -> ProtocolFrame {
        let object = try StrictJSONObject(data: data)
        let keys = Set(object.fields.keys)
        if let eventData = object.value(for: "event") {
            guard keys.isSubset(of: ["event", "requestId", "payload"]),
                  keys.contains("payload"),
                  let name = try? JSONDecoder().decode(String.self, from: eventData),
                  !name.isEmpty else {
                throw CoreClientError.invalidFrame("Invalid event envelope.")
            }
            let requestID: UUID?
            if let rawID = object.value(for: "requestId") {
                if rawID == Data("null".utf8) {
                    requestID = nil
                } else if let stringID = try? JSONDecoder().decode(String.self, from: rawID),
                          let parsed = UUID(uuidString: stringID) {
                    requestID = parsed
                } else {
                    throw CoreClientError.invalidFrame("Invalid event requestId.")
                }
            } else {
                requestID = nil
            }
            return .event(
                name: name,
                requestID: requestID,
                payload: try JSONDecoder().decode(
                    JSONValue.self,
                    from: object.requiredValue(for: "payload")
                )
            )
        }

        guard keys.isSubset(of: ["id", "result", "error"]),
              let rawIDData = object.value(for: "id"),
              let rawID = try? JSONDecoder().decode(String.self, from: rawIDData),
              let id = UUID(uuidString: rawID) else {
            throw CoreClientError.invalidFrame("Invalid response envelope.")
        }
        let hasResult = keys.contains("result")
        let hasError = keys.contains("error")
        guard hasResult != hasError else {
            throw CoreClientError.invalidFrame("A response must contain exactly one of result or error.")
        }
        if hasResult {
            return .response(id: id, frame: data)
        }
        let errorData = try object.requiredValue(for: "error")
        let errorObject = try StrictJSONObject(data: errorData)
        guard Set(errorObject.fields.keys) == ["code", "message"],
              let code = try? JSONDecoder().decode(
                String.self,
                from: errorObject.requiredValue(for: "code")
              ),
              let message = try? JSONDecoder().decode(
                String.self,
                from: errorObject.requiredValue(for: "message")
              ) else {
            throw CoreClientError.invalidFrame("Invalid error envelope.")
        }
        return .failure(id: id, error: ProtocolFailure(code: code, message: message))
    }
}

/// Indexes field byte ranges without first deserializing an unconstrained
/// dictionary. This makes duplicate/unknown-field rejection explicit and lets
/// the client route a large response before decoding its typed payload once.
private struct StrictJSONObject {
    let data: Data
    let fields: [String: Range<Int>]

    init(data: Data) throws {
        self.data = data
        fields = try data.withUnsafeBytes { rawBuffer in
            var scanner = StrictJSONScanner(
                bytes: rawBuffer.bindMemory(to: UInt8.self)
            )
            return try scanner.parseTopLevelObject()
        }
    }

    func value(for key: String) -> Data? {
        fields[key].map { data.subdata(in: $0) }
    }

    func requiredValue(for key: String) throws -> Data {
        guard let value = value(for: key) else {
            throw CoreClientError.invalidFrame("Missing \(key) field.")
        }
        return value
    }
}

private struct StrictJSONScanner {
    let bytes: UnsafeBufferPointer<UInt8>
    var index = 0

    mutating func parseTopLevelObject() throws -> [String: Range<Int>] {
        skipWhitespace()
        guard take(0x7B) else { throw invalid("Top-level frame must be an object.") }
        skipWhitespace()
        var fields: [String: Range<Int>] = [:]
        if take(0x7D) {
            try requireEnd()
            return fields
        }

        while true {
            skipWhitespace()
            let keyRange = try parseString()
            let keyData = Data(bytes[keyRange])
            guard let key = try? JSONDecoder().decode(String.self, from: keyData),
                  fields[key] == nil else {
                throw invalid("Invalid or duplicate object key.")
            }
            skipWhitespace()
            guard take(0x3A) else { throw invalid("Expected a colon after object key.") }
            skipWhitespace()
            let valueStart = index
            try skipValue()
            fields[key] = valueStart..<index
            skipWhitespace()
            if take(0x7D) { break }
            guard take(0x2C) else { throw invalid("Expected a comma between object fields.") }
        }
        try requireEnd()
        return fields
    }

    mutating func skipValue() throws {
        guard index < bytes.count else { throw invalid("Missing JSON value.") }
        switch bytes[index] {
        case 0x22:
            _ = try parseString()
        case 0x7B:
            try skipObject()
        case 0x5B:
            try skipArray()
        case 0x74:
            try takeLiteral("true")
        case 0x66:
            try takeLiteral("false")
        case 0x6E:
            try takeLiteral("null")
        case 0x2D, 0x30...0x39:
            try skipNumber()
        default:
            throw invalid("Invalid JSON value.")
        }
    }

    mutating func skipObject() throws {
        guard take(0x7B) else { throw invalid("Expected object.") }
        skipWhitespace()
        if take(0x7D) { return }
        while true {
            _ = try parseString()
            skipWhitespace()
            guard take(0x3A) else { throw invalid("Expected object colon.") }
            skipWhitespace()
            try skipValue()
            skipWhitespace()
            if take(0x7D) { return }
            guard take(0x2C) else { throw invalid("Expected object comma.") }
            skipWhitespace()
        }
    }

    mutating func skipArray() throws {
        guard take(0x5B) else { throw invalid("Expected array.") }
        skipWhitespace()
        if take(0x5D) { return }
        while true {
            try skipValue()
            skipWhitespace()
            if take(0x5D) { return }
            guard take(0x2C) else { throw invalid("Expected array comma.") }
            skipWhitespace()
        }
    }

    mutating func parseString() throws -> Range<Int> {
        let start = index
        guard take(0x22) else { throw invalid("Expected JSON string.") }
        while index < bytes.count {
            let byte = bytes[index]
            index += 1
            switch byte {
            case 0x22:
                return start..<index
            case 0x5C:
                guard index < bytes.count else { throw invalid("Truncated JSON escape.") }
                let escaped = bytes[index]
                index += 1
                if escaped == 0x75 {
                    guard index + 4 <= bytes.count,
                          bytes[index..<(index + 4)].allSatisfy(isHexDigit) else {
                        throw invalid("Invalid Unicode escape.")
                    }
                    index += 4
                } else if ![0x22, 0x5C, 0x2F, 0x62, 0x66, 0x6E, 0x72, 0x74].contains(escaped) {
                    throw invalid("Invalid JSON escape.")
                }
            case 0x00...0x1F:
                throw invalid("Unescaped control character in string.")
            default:
                continue
            }
        }
        throw invalid("Unterminated JSON string.")
    }

    mutating func skipNumber() throws {
        if take(0x2D), index >= bytes.count { throw invalid("Invalid JSON number.") }
        if take(0x30) {
            if index < bytes.count, isDigit(bytes[index]) {
                throw invalid("JSON numbers cannot have a leading zero.")
            }
        } else {
            guard index < bytes.count, (0x31...0x39).contains(bytes[index]) else {
                throw invalid("Invalid JSON number.")
            }
            while index < bytes.count, isDigit(bytes[index]) { index += 1 }
        }
        if take(0x2E) {
            guard index < bytes.count, isDigit(bytes[index]) else {
                throw invalid("Invalid JSON fraction.")
            }
            while index < bytes.count, isDigit(bytes[index]) { index += 1 }
        }
        if index < bytes.count, bytes[index] == 0x65 || bytes[index] == 0x45 {
            index += 1
            if index < bytes.count, bytes[index] == 0x2B || bytes[index] == 0x2D {
                index += 1
            }
            guard index < bytes.count, isDigit(bytes[index]) else {
                throw invalid("Invalid JSON exponent.")
            }
            while index < bytes.count, isDigit(bytes[index]) { index += 1 }
        }
    }

    mutating func takeLiteral(_ literal: StaticString) throws {
        let expected = Array("\(literal)".utf8)
        guard index + expected.count <= bytes.count else {
            throw invalid("Invalid JSON literal.")
        }
        for offset in expected.indices where bytes[index + offset] != expected[offset] {
            throw invalid("Invalid JSON literal.")
        }
        index += expected.count
    }

    mutating func skipWhitespace() {
        while index < bytes.count, [0x20, 0x09, 0x0A, 0x0D].contains(bytes[index]) {
            index += 1
        }
    }

    mutating func requireEnd() throws {
        skipWhitespace()
        guard index == bytes.count else { throw invalid("Trailing JSON value.") }
    }

    mutating func take(_ byte: UInt8) -> Bool {
        guard index < bytes.count, bytes[index] == byte else { return false }
        index += 1
        return true
    }

    func isDigit(_ byte: UInt8) -> Bool {
        (0x30...0x39).contains(byte)
    }

    func isHexDigit(_ byte: UInt8) -> Bool {
        isDigit(byte) || (0x41...0x46).contains(byte) || (0x61...0x66).contains(byte)
    }

    func invalid(_ message: String) -> CoreClientError {
        .invalidFrame(message)
    }
}

struct BootstrapResponse: Codable, Equatable, Sendable {
    let protocolVersion: Int
    let rootDir: String
    let needsSetup: Bool
    let suggestedRoots: [String]
    let helperVersion: String
    let installedViaHomebrew: Bool
}

struct SetRootParams: Codable, Sendable { let rootDir: String }
struct SetRootResponse: Codable, Equatable, Sendable { let rootDir: String }
struct LoadParams: Codable, Sendable { let projectFilter: [String]; var force: Bool = false }
struct CancelParams: Codable, Sendable { let requestId: UUID }

enum UpdateStrategy: String, Codable, CaseIterable, Sendable {
    case currentRange
    case security
    case nextMajor
    case latest
    /// A vulnerable package's fixed version, or the latest. Only for prompts.
    case suggested
}

struct UpdateRequest: Codable, Sendable {
    var planId: String?
    let package: String
    /// The affected version a security fix is for.
    var version: String?
    let projects: [String]
    let strategy: UpdateStrategy?
}

struct ProjectUpdateRequest: Codable, Sendable {
    var planId: String?
    let projects: [String]
    let strategy: UpdateStrategy?
}

struct CheckForUpdateParams: Codable, Sendable {
    let currentVersion: String
    let currentOS: String
}

struct EmptyParams: Codable, Sendable {}

struct AdvisoryPermissionParams: Codable, Sendable { let package: String; let allowed: Bool }

struct StarPackageParams: Codable, Sendable { let package: String; let starred: Bool }

/// `mark` is empty to remove one.
struct MarkProjectParams: Codable, Sendable { let path: String; let mark: String }

struct DeferReleaseParams: Codable, Sendable {
    let package: String
    let version: String
    let projects: [String]
    let deferred: Bool
}

/// Every project's updates, now that a version is or isn't skipped.
struct DeferReleaseResponse: Codable, Equatable, Sendable { let repositories: [Repository] }

struct PromptRequest: Codable, Equatable, Sendable {
    let task: PromptTask
    let strategy: UpdateStrategy
    let packages: [String]
    /// The folders of the projects to choose from.
    let projects: [String]
    let exceptProjects: [String]
    /// Which standard instructions were added or taken out, by ID.
    let instructions: [String: Bool]
    let ownInstructions: [String]
}
