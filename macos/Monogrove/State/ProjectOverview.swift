import Foundation

/// How urgent an update is. Every security problem comes before every other
/// update.
enum UpdateLevel: Int, CaseIterable, Comparable {
    case unknown, patch, minor, major, unrated, low, moderate, high, critical

    init(severity: String) {
        self = switch severity {
        case "CRITICAL": .critical
        case "HIGH": .high
        case "MODERATE": .moderate
        case "LOW": .low
        case "UNRATED": .unrated
        case "major": .major
        case "minor": .minor
        case "patch": .patch
        default: .unknown
        }
    }

    var isVulnerability: Bool { self >= .unrated }

    var title: String {
        switch self {
        case .critical: "Critical"
        case .high: "High"
        case .moderate: "Moderate"
        case .low: "Low"
        case .unrated: "Unrated"
        case .major: "Major"
        case .minor: "Minor"
        case .patch: "Patch"
        case .unknown: "Unknown"
        }
    }

    /// The colour of its alert square.
    var tone: Severity {
        switch self {
        case .critical: .critical
        case .high: .major
        case .moderate: .minor
        default: .unknown
        }
    }

    static func < (lhs: Self, rhs: Self) -> Bool { lhs.rawValue < rhs.rawValue }
}

extension RepositoryUpdate {
    var level: UpdateLevel { UpdateLevel(severity: severity) }
    /// False while a vulnerable package has no version without the problem.
    var canUpdate: Bool { versions.contains { $0.to != nil } }
}

enum ProjectScope: Hashable {
    case starred, all
}

enum ProjectSort: Hashable {
    case security, updates, major, minor, patch, commits, lastCommit
    case package(String)
}

enum ProjectGroup: Int, CaseIterable {
    case critical, high, starredPackage, otherUpdates, unchecked, upToDate, ignored

    var title: String {
        switch self {
        case .critical: "Critical"
        case .high: "High"
        case .starredPackage: "Behind on a starred package"
        case .otherUpdates: "Other updates"
        case .unchecked: "Not fully checked"
        case .upToDate: "Up to date"
        case .ignored: "Ignored"
        }
    }

    /// The colour of its alert square, for a security problem.
    var tone: Severity? {
        switch self {
        case .critical: UpdateLevel.critical.tone
        case .high: UpdateLevel.high.tone
        default: nil
        }
    }
}

struct ProjectRow: Identifiable, Equatable {
    let repository: Repository
    let counts: [UpdateLevel: Int]
    let group: ProjectGroup
    var id: String { repository.path }

    init(_ repository: Repository, starredPackages: Set<String>) {
        self.repository = repository
        let counts = Dictionary(repository.updates.map { ($0.level, 1) }, uniquingKeysWith: +)
        self.counts = counts
        group = if repository.mark == .ignored {
            .ignored
        } else if counts[.critical] != nil {
            .critical
        } else if counts[.high] != nil {
            .high
        } else if repository.updates.contains(where: { starredPackages.contains($0.package) }) {
            .starredPackage
        } else if !repository.updates.isEmpty {
            .otherUpdates
        } else if repository.latestUnknown != nil || repository.securityGaps != nil {
            .unchecked
        } else {
            .upToDate
        }
    }

    /// The two worst ratings, such as "2 critical, 1 high".
    var security: String? {
        let rated = UpdateLevel.allCases.reversed().filter { $0.isVulnerability && counts[$0] != nil }
        guard !rated.isEmpty else { return nil }
        return rated.prefix(2).map { "\(counts[$0] ?? 0) \($0.title.lowercased())" }.joined(separator: ", ")
    }

    /// The vulnerable packages, worst first.
    var vulnerable: [String] {
        repository.updates.filter(\.level.isVulnerability).map(\.package)
    }

    /// As many of those as fit in a line of so many characters, and always one.
    func vulnerable(fitting characters: Int) -> ArraySlice<String> {
        let names = vulnerable
        var used = 0
        let fitting = names.prefix { name in
            used += name.count + 2
            return used <= characters
        }
        return names.prefix(max(1, fitting.count))
    }

    /// Commits in the last year. Nil when Git couldn't say.
    var commits: Int? { repository.weeklyCommits?.reduce(0, +) }

    /// Such as "3 security, 5 major, 22 minor".
    var updatesBySize: String {
        let security = counts.filter { $0.key.isVulnerability }.values.reduce(0, +)
        let sizes = [UpdateLevel.major, .minor, .patch, .unknown].map { (counts[$0] ?? 0, $0.title.lowercased()) }
        return ([(security, "security")] + sizes).filter { $0.0 > 0 }.map { "\($0.0) \($0.1)" }.joined(separator: ", ")
    }

    var worstVulnerability: UpdateLevel? {
        counts.keys.filter(\.isVulnerability).max()
    }
}

/// The Projects tab's rows, in their groups and order. Plain values, so the rules
/// can be tested without a view.
struct ProjectOverview {
    struct Section: Identifiable {
        let group: ProjectGroup
        let rows: [ProjectRow]
        var id: Int { group.rawValue }
    }

    /// Where a project stands on a starred package it uses.
    struct Standing: Equatable {
        let version: String
        /// Nil when it is up to date.
        let level: UpdateLevel?
    }

    let sections: [Section]
    /// The most updates any project in scope has.
    let mostUpdates: Int
    /// Projects with critical problems that a starred list leaves out.
    let hiddenCritical: Int
    /// How many projects in scope are behind on each starred package.
    let behind: [String: Int]
    /// The starred packages that the projects in scope use, most behind first.
    let packages: [String]
    private let versions: [String: [String: String]]

    /// `holding` keeps projects, by folder, in a group they no longer belong to.
    init(snapshot: Snapshot, scope: ProjectScope, query: String = "", sort: ProjectSort = .lastCommit, descending: Bool = true, holding: [String: ProjectGroup] = [:]) {
        let starred = Set(snapshot.starredPackages)
        let rows = snapshot.repositories.map { ProjectRow($0, starredPackages: starred) }
        let inScope = scope == .all ? rows : rows.filter { $0.repository.mark == .starred }
        mostUpdates = inScope.map(\.repository.updates.count).max() ?? 0
        hiddenCritical = scope == .all ? 0 : rows.count { $0.group == .critical && $0.repository.mark != .starred }

        var versions: [String: [String: String]] = [:]
        for package in snapshot.packages where starred.contains(package.name) {
            for usage in package.versionSpread {
                for project in usage.projects { versions[package.name, default: [:]][project] = usage.version }
            }
        }
        self.versions = versions
        var behind = Dictionary(uniqueKeysWithValues: starred.map { ($0, 0) })
        for row in inScope {
            for update in row.repository.updates where starred.contains(update.package) { behind[update.package, default: 0] += 1 }
        }
        self.behind = behind
        packages = starred
            .filter { package in
                behind[package, default: 0] > 0 || inScope.contains { $0.repository.projects.contains { versions[package]?[$0] != nil } }
            }
            .sorted { (behind[$1, default: 0], $0) < (behind[$0, default: 0], $1) }

        let query = query.trimmingCharacters(in: .whitespaces)
        let matching = query.isEmpty ? inScope : inScope.filter { row in
            row.repository.name.localizedStandardContains(query)
                || row.repository.projects.contains { $0.localizedStandardContains(query) }
        }
        let grouped = Dictionary(grouping: matching) { holding[$0.id] ?? $0.group }
        sections = ProjectGroup.allCases.compactMap { group in
            guard let rows = grouped[group] else { return nil }
            return Section(group: group, rows: Self.sorted(rows, by: sort, descending: descending))
        }
    }

    func standing(of package: String, in repository: Repository) -> Standing? {
        if let update = repository.updates.first(where: { $0.package == package }), let version = update.versions.first {
            return Standing(version: version.from, level: update.level)
        }
        guard let version = repository.projects.lazy.compactMap({ versions[package]?[$0] }).first else { return nil }
        return Standing(version: version, level: nil)
    }

    private static func sorted(_ rows: [ProjectRow], by sort: ProjectSort, descending: Bool) -> [ProjectRow] {
        rows.map { (row: $0, key: key($0, sort)) }
            .sorted { lhs, rhs in
                if lhs.key == rhs.key {
                    return lhs.row.repository.name.localizedStandardCompare(rhs.row.repository.name) == .orderedAscending
                }
                return lhs.key.lexicographicallyPrecedes(rhs.key) != descending
            }
            .map(\.row)
    }

    private static func key(_ row: ProjectRow, _ sort: ProjectSort) -> [Int] {
        switch sort {
        case .security: UpdateLevel.allCases.reversed().filter(\.isVulnerability).map { row.counts[$0] ?? 0 }
        case .updates: [row.repository.updates.count]
        case .major: [row.counts[.major] ?? 0]
        case .minor: [row.counts[.minor] ?? 0]
        case .patch: [row.counts[.patch] ?? 0]
        case .commits: [row.commits ?? -1]
        case .lastCommit: [row.repository.lastCommit ?? 0]
        case .package(let name): [row.repository.updates.first { $0.package == name }?.level.rawValue ?? -1]
        }
    }
}

/// A project's updates as its panel groups them.
struct RepositoryGroups {
    /// By rating, worst first.
    let vulnerable: [(level: UpdateLevel, updates: [RepositoryUpdate])]
    let starred: [RepositoryUpdate]
    let other: [(level: UpdateLevel, updates: [RepositoryUpdate])]

    init(_ repository: Repository, starredPackages: [String]) {
        let stars = Set(starredPackages)
        func byLevel(_ updates: [RepositoryUpdate]) -> [(level: UpdateLevel, updates: [RepositoryUpdate])] {
            let grouped = Dictionary(grouping: updates, by: \.level)
            return UpdateLevel.allCases.reversed().compactMap { level in grouped[level].map { (level, $0) } }
        }
        vulnerable = byLevel(repository.updates.filter(\.level.isVulnerability))
        let rest = repository.updates.filter { !$0.level.isVulnerability }
        starred = rest.filter { stars.contains($0.package) }
        other = byLevel(rest.filter { !stars.contains($0.package) })
    }

    var otherCount: Int { other.reduce(0) { $0 + $1.updates.count } }

    /// What starts ticked: every fix, and the starred packages.
    var suggested: Set<String> {
        Set((vulnerable.flatMap(\.updates) + starred).filter(\.canUpdate).map(\.package))
    }
}

enum CommitAge {
    /// How long ago a commit was, in calendar days.
    static func text(_ seconds: Int, now: Date = .now, calendar: Calendar = .current) -> String {
        let then = calendar.startOfDay(for: Date(timeIntervalSince1970: TimeInterval(seconds)))
        let gap = calendar.dateComponents([.day], from: then, to: calendar.startOfDay(for: now)).day ?? 0
        switch gap {
        case ...0: return "Today"
        case 1: return "Yesterday"
        case ..<14: return "\(gap) days ago"
        case ..<61: return "\(gap / 7) weeks ago"
        default: break
        }
        let months = calendar.dateComponents([.month], from: then, to: now).month ?? 0
        if months < 12 { return "\(max(months, 2)) months ago" }
        return months < 24 ? "1 year ago" : "\(months / 12) years ago"
    }
}
