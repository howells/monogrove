import Foundation

/// Which packages the Packages tab lists.
enum PackageFilter: CaseIterable {
    case behind, worthReplacing, skipped, all

    var title: String {
        switch self {
        case .behind: "Behind"
        case .worthReplacing: "Worth replacing"
        case .skipped: "Skipped versions"
        case .all: "All packages"
        }
    }
}

struct PackageRow: Identifiable, Equatable {
    let name: String
    /// How many projects are behind, or have it. A skipped package shows its version.
    let value: String
    let detail: String
    var id: String { name }
}

extension UpdateLevel {
    /// Ratings arrive as free text from OSV and GitHub.
    init(advisory rating: String) {
        self = switch rating.lowercased() {
        case "critical": .critical
        case "high": .high
        case "moderate", "medium": .moderate
        case "low": .low
        default: .unrated
        }
    }
}

extension Snapshot {
    /// The projects the tabs count. An ignored one is only listed in Projects.
    func repositories(in scope: ProjectScope) -> [Repository] {
        repositories.filter { scope == .starred ? $0.mark == .starred : $0.mark != .ignored }
    }
}

extension Repository {
    /// Where one of its projects is, such as "apps/web". Nil for the root.
    func folder(of project: String) -> String? {
        if project == name { return nil }
        let prefix = name + "/"
        return project.hasPrefix(prefix) ? String(project.dropFirst(prefix.count)) : project
    }
}

/// Packages in the order both lists show them: security problems, then starred
/// packages, then the size of the change.
struct PackageGroup<Item> {
    let title: String
    /// The colour of its alert square, for a security problem.
    let tone: Severity?
    let items: [Item]

    static func groups(_ items: [Item], starred: Set<String>, name: (Item) -> String, level: (Item) -> UpdateLevel) -> [PackageGroup] {
        let items = items.sorted { name($0).localizedStandardCompare(name($1)) == .orderedAscending }
        func isStarred(_ item: Item) -> Bool { starred.contains(name(item)) && !level(item).isVulnerability }
        let byLevel = Dictionary(grouping: items.filter { !isStarred($0) }, by: level)
        let levels = UpdateLevel.allCases.reversed()
        let groups = levels.filter(\.isVulnerability).map { PackageGroup(title: $0.title, tone: $0.tone, items: byLevel[$0] ?? []) }
            + [PackageGroup(title: "Starred", tone: nil, items: items.filter(isStarred))]
            + levels.filter { !$0.isVulnerability }.map { PackageGroup(title: $0.title, tone: nil, items: byLevel[$0] ?? []) }
        return groups.filter { !$0.items.isEmpty }
    }
}

/// The Packages tab's list, in its groups and order.
struct PackageOverview {
    struct Section: Identifiable, Equatable {
        /// Nil for a list that isn't grouped.
        let title: String?
        /// The colour of its alert square, for a security problem.
        let tone: Severity?
        let rows: [PackageRow]
        var id: String { title ?? "" }
    }

    let sections: [Section]
    let counts: [PackageFilter: Int]

    init(snapshot: Snapshot, scope: ProjectScope, filter: PackageFilter = .behind, query: String = "", guidance: Set<String> = []) {
        let repositories = snapshot.repositories(in: scope)
        let query = query.trimmingCharacters(in: .whitespaces)
        let matches = { (name: String) in query.isEmpty || name.localizedStandardContains(query) }

        var behind: [String: (level: UpdateLevel, projects: Int)] = [:]
        var skipped: [String: String] = [:]
        for repository in repositories {
            for update in repository.updates {
                let known = behind[update.package]
                behind[update.package] = (max(known?.level ?? .unknown, update.level), (known?.projects ?? 0) + 1)
            }
            for update in repository.skipped ?? [] { skipped[update.package] = update.versions.first?.to ?? "" }
        }
        skipped = skipped.filter { behind[$0.key] == nil }

        var owners: [String: Int] = [:]
        for (index, repository) in repositories.enumerated() {
            for project in repository.projects { owners[project] = index }
        }
        var using = behind.mapValues(\.projects)
        for package in snapshot.packages {
            let count = Set(package.versionSpread.flatMap(\.projects).compactMap { owners[$0] }).count
            if count > 0 { using[package.name] = max(count, using[package.name] ?? 0) }
        }
        let replaceable = guidance.filter { using[$0] != nil }
        counts = [.behind: behind.count, .worthReplacing: replaceable.count, .skipped: skipped.count, .all: using.count]

        func rows(_ names: some Sequence<String>, _ row: (String) -> PackageRow) -> [PackageRow] {
            names.filter(matches).sorted { $0.localizedStandardCompare($1) == .orderedAscending }.map(row)
        }
        func usage(_ name: String) -> PackageRow {
            let count = using[name] ?? 0
            return PackageRow(name: name, value: "\(count)", detail: count == 1 ? "in 1 project" : "in \(count) projects")
        }
        switch filter {
        case .behind:
            sections = PackageGroup.groups(
                behind.keys.filter(matches), starred: Set(snapshot.starredPackages), name: { $0 }, level: { behind[$0]?.level ?? .unknown }
            ).map { group in
                Section(title: group.title, tone: group.tone, rows: group.items.map { name in
                    let count = behind[name]?.projects ?? 0
                    return PackageRow(name: name, value: "\(count)", detail: "\(group.title), \(count == 1 ? "1 project" : "\(count) projects") behind")
                })
            }
        case .worthReplacing, .skipped, .all:
            let rows = switch filter {
            case .worthReplacing: rows(replaceable, usage)
            case .skipped: rows(skipped.keys) { PackageRow(name: $0, value: skipped[$0] ?? "", detail: "skipped \(skipped[$0] ?? "")") }
            default: rows(using.keys, usage)
            }
            sections = rows.isEmpty ? [] : [Section(title: nil, tone: nil, rows: rows)]
        }
    }

    var names: [String] { sections.flatMap(\.rows).map(\.name) }
}

/// One package's page: what is wrong with it or new in it, and which projects are
/// on which version.
struct PackagePage {
    /// A project that has one version of the package.
    struct Place: Identifiable, Equatable {
        let repository: String
        let path: String
        /// The workspace, or what installed it, when the name alone doesn't say.
        let detail: String?
        /// The projects in it to update.
        let projects: [String]
        /// False when another package installs it.
        let isListed: Bool
        var id: String { path }
    }

    struct Version: Identifiable, Equatable {
        let version: String
        let isVulnerable: Bool
        /// The version with the fix, if there is one.
        let fix: String?
        let isBehindLatest: Bool
        let isUnknown: Bool
        let places: [Place]
        var id: String { version }
        var isBehind: Bool { isVulnerable || isBehindLatest }
    }

    let name: String
    let latestVersion: String
    /// Oldest first.
    let versions: [Version]
    let findings: [ReviewFinding]
    /// The packages that install it where no project lists it.
    let installers: [String]
    /// False when another package installs it everywhere.
    let isListed: Bool
    let projectCount: Int
    let behindCount: Int
    let release: ReleaseEvidence?
    let isSkipped: Bool
    /// Checks that didn't finish, so the page can't be called clean.
    let unchecked: [DependencyCheck]
    let registryName: String
    /// Something else could do its job, so it can go in a prompt even when up to date.
    let isReplaceable: Bool

    init?(_ name: String, snapshot: Snapshot, scope: ProjectScope, isReplaceable: Bool = false) {
        self.isReplaceable = isReplaceable
        let package = snapshot.packages.first { $0.name == name }
        let registryName = package?.registryName ?? name
        self.name = name
        self.registryName = registryName
        let latestVersion = package?.latestVersion ?? ""
        self.latestVersion = latestVersion

        let repositories = snapshot.repositories(in: scope)
        var owners: [String: Int] = [:]
        for (index, repository) in repositories.enumerated() {
            for project in repository.projects { owners[project] = index }
        }

        // Every copy, by version and then by project.
        var copies: [String: [String: (isListed: Bool, installer: String?)]] = [:]
        var severities: [String: Severity] = [:]
        for usage in package?.versionSpread ?? [] {
            for project in usage.projects where owners[project] != nil {
                copies[usage.version, default: [:]][project] = (true, nil)
            }
            severities[usage.version] = max(severities[usage.version] ?? .unknown, usage.severity)
        }
        let all = (snapshot.findings ?? []).filter { $0.package == name || $0.package == registryName }
        for finding in all {
            for exposure in finding.exposures where owners[exposure.project] != nil && copies[finding.version]?[exposure.project] == nil {
                let installer = exposure.path.count > 1 ? DependencyPathStep.name(exposure.path[exposure.path.count - 2]) : nil
                copies[finding.version, default: [:]][exposure.project] = (installer == nil, installer)
            }
        }
        guard !copies.isEmpty else { return nil }

        let vulnerable = Set(all.map(\.version))
        findings = all.filter { copies[$0.version] != nil }
        let changes = repositories.flatMap(\.updates).filter { $0.package == name }.flatMap(\.versions)
        let fixes = Dictionary(changes.compactMap { change in change.to.map { (change.from, $0) } }, uniquingKeysWith: { first, _ in first })

        versions = copies.map { version, projects in
            let severity = severities[version] ?? .unknown
            return Version(
                version: version,
                isVulnerable: vulnerable.contains(version),
                fix: vulnerable.contains(version) ? fixes[version] : nil,
                isBehindLatest: severity.isOutdated && (severity != .critical || VersionJump(from: version, to: latestVersion) != nil),
                isUnknown: severity == .unknown && !vulnerable.contains(version),
                places: Self.places(projects, repositories, owners)
            )
        }
        .sorted { lhs, rhs in
            guard let left = LooseVersion(lhs.version), let right = LooseVersion(rhs.version), left != right else { return lhs.version < rhs.version }
            return left < right
        }

        let installed = copies.values.flatMap(\.values)
        isListed = installed.contains(where: \.isListed)
        installers = Set(installed.compactMap(\.installer)).sorted()
        projectCount = Set(copies.values.flatMap(\.keys).compactMap { owners[$0] }).count
        behindCount = Set(versions.filter(\.isBehind).flatMap(\.places).map(\.path)).count
        release = snapshot.releases?.first { $0.package == registryName && $0.version == latestVersion }
        isSkipped = repositories.contains { $0.skipped?.contains { $0.package == name } == true }
            && !repositories.contains { $0.updates.contains { $0.package == name && !$0.level.isVulnerability } }
        unchecked = (package?.checks ?? []).filter {
            owners[$0.project] != nil && ($0.registry.status != "checked" || $0.advisory.status != "checked" || $0.advisory.stale)
        }
    }

    private static func places(
        _ projects: [String: (isListed: Bool, installer: String?)], _ repositories: [Repository], _ owners: [String: Int]
    ) -> [Place] {
        Dictionary(grouping: projects.keys) { owners[$0] ?? 0 }
            .map { index, names in
                let repository = repositories[index]
                let names = names.sorted()
                let installer = names.compactMap { projects[$0]?.installer }.first
                let isListed = names.contains { projects[$0]?.isListed == true }
                let folder = names.count == 1 ? repository.folder(of: names[0]) : "\(names.count) workspaces"
                return Place(
                    repository: repository.name, path: repository.path,
                    detail: isListed ? folder : installer.map { "Installed by \($0)" } ?? folder,
                    projects: names, isListed: isListed
                )
            }
            .sorted { $0.repository.localizedStandardCompare($1.repository) == .orderedAscending }
    }

    // MARK: Choosing a version

    /// The worst problem any project has.
    var level: UpdateLevel? { findings.map { UpdateLevel(advisory: $0.severity) }.max() }

    var advisories: [ReviewAdvisory] {
        var seen: Set<String> = []
        return findings.flatMap(\.advisories)
            .filter { seen.insert($0.id).inserted }
            .sorted { UpdateLevel(advisory: $0.severity) > UpdateLevel(advisory: $1.severity) }
    }

    /// The versions with a fix that updates would go to.
    var fixes: [String] {
        Set(versions.compactMap(\.fix)).sorted { (LooseVersion($0)?.parts ?? []).lexicographicallyPrecedes(LooseVersion($1)?.parts ?? []) }
    }

    /// The versions to choose from, the suggested one first.
    var strategies: [UpdateStrategy] {
        (fixes.isEmpty ? [] : [.security])
            + (versions.contains { $0.isBehindLatest && $0.places.contains(where: \.isListed) } ? [.latest, .nextMajor, .currentRange] : [])
    }

    func title(of strategy: UpdateStrategy) -> String {
        switch strategy {
        case .security: fixes.count == 1 ? "Fixed version, \(fixes[0])" : "Fixed versions"
        case .latest: "Latest version, \(latestVersion)"
        case .nextMajor: "Next major version"
        case .currentRange: "Newest in each project’s range"
        case .suggested: "Suggested version"
        }
    }

    func shortTitle(of strategy: UpdateStrategy) -> String {
        switch strategy {
        case .security: fixes.count == 1 ? fixes[0] : "Fixed"
        case .latest: latestVersion
        case .nextMajor: "Next major"
        case .currentRange: "In range"
        case .suggested: "Suggested"
        }
    }

    /// Whether a project can be ticked. With no version to go to, it is only for a prompt.
    func canTick(_ version: Version, _ place: Place, with strategy: UpdateStrategy) -> Bool {
        if strategies.isEmpty { return findings.isEmpty ? isReplaceable : version.isVulnerable }
        return strategy == .security ? version.fix != nil : version.isBehindLatest && place.isListed
    }

    func canTick(_ version: Version, strategy: UpdateStrategy) -> Bool {
        version.places.contains { canTick(version, $0, with: strategy) }
    }

    /// Every project that can be ticked.
    func eligible(for strategy: UpdateStrategy) -> Set<String> {
        Set(versions.flatMap { version in
            version.places.filter { canTick(version, $0, with: strategy) }.flatMap(\.projects)
        })
    }

    /// How far a group has to go, such as "Major update".
    func change(for version: Version, with strategy: UpdateStrategy) -> String {
        if strategy == .security || strategies.isEmpty {
            if version.isVulnerable, version.fix == nil { return "No fix yet" }
            if let fix = version.fix { return Self.jump(from: version.version, to: fix) }
            return version.isBehindLatest ? "Not affected" : "Up to date"
        }
        if version.isBehindLatest { return Self.jump(from: version.version, to: latestVersion) }
        if version.isUnknown { return "Latest version unknown" }
        return version.isVulnerable ? "Vulnerable" : "Up to date"
    }

    private static func jump(from: String, to: String) -> String {
        VersionJump(from: from, to: to).map { "\($0.title) update" } ?? "Update"
    }
}
