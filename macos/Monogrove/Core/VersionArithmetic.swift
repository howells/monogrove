import Foundation

/// Enough of semver to say how far an upgrade travels. Ranges and prefixes
/// such as `^` or `v` are ignored; anything unparseable yields no jump.
struct LooseVersion: Comparable {
    let parts: [Int]
    /// A prerelease such as `1.2.3-beta.1` sorts before `1.2.3`.
    let isPrerelease: Bool

    init?(_ raw: String) {
        let trimmed = raw.drop { !$0.isNumber }
        let core = trimmed.prefix { $0 != "-" && $0 != "+" }
        let parts = core.split(separator: ".").prefix(3).compactMap { Int($0.prefix { $0.isNumber }) }
        guard !parts.isEmpty else { return nil }
        self.parts = parts + Array(repeating: 0, count: 3 - parts.count)
        isPrerelease = trimmed.dropFirst(core.count).first == "-"
    }

    var major: Int { parts[0] }
    var minor: Int { parts[1] }

    static func < (lhs: Self, rhs: Self) -> Bool {
        if lhs.parts != rhs.parts { return lhs.parts.lexicographicallyPrecedes(rhs.parts) }
        return lhs.isPrerelease && !rhs.isPrerelease
    }
}

/// One step of a helper dependency path, written `name@version`.
enum DependencyPathStep {
    /// `name@version` → `name`, keeping a scope's leading `@`.
    static func name(_ step: String) -> String {
        let name = step.hasPrefix("workspace:") ? String(step.dropFirst("workspace:".count)) : step
        guard let at = name.lastIndex(of: "@"), at != name.startIndex else { return name }
        return String(name[..<at])
    }
}

enum VersionJump {
    case patch, minor, major

    init?(from: String, to: String) {
        guard let from = LooseVersion(from), let to = LooseVersion(to), to > from else { return nil }
        if from.major != to.major { self = .major } else if from.minor != to.minor { self = .minor } else { self = .patch }
    }

    var title: String {
        switch self {
        case .patch: "Patch"
        case .minor: "Minor"
        case .major: "Major"
        }
    }

    var severity: Severity {
        switch self {
        case .patch: .patch
        case .minor: .minor
        case .major: .major
        }
    }
}
