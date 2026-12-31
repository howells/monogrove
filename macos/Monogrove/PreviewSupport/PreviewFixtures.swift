import Foundation

/// One made-up projects folder, for previews, pictures of each state and the UI
/// tests' fixture mode. Every tab describes the same projects.
enum PreviewFixtures {
    /// With nothing starred, it is what a first scan shows.
    static func workspace(starred: Bool = true) -> Snapshot {
        let mine = starredProjects.enumerated().map { repository($0.element, at: $0.offset, mark: starred ? .starred : nil) }
        let others = otherProjects.enumerated().map { repository($0.element, at: $0.offset, mark: nil) }
        let repositories = mine + others
        let packages = packages(in: repositories)
        return Snapshot(
            findings: findings(in: repositories),
            releases: releases(in: repositories),
            graph: DependencyGraph(coverage: []),
            rootDir: root,
            stats: .init(
                totalProjects: repositories.count, totalDependencies: 2_140, uniqueDependencies: packages.count,
                currentCount: 0, patchCount: 0, minorCount: 0, majorCount: 0, criticalCount: 0, scanTimeMs: 3_410
            ),
            packages: packages,
            projects: [],
            repositories: repositories,
            starredPackages: starred ? ["@acme/schema", "next", "typescript"] : [],
            projectFilter: [],
            registryErrors: 0,
            registryErrorDetails: nil,
            advisoryErrors: 0,
            advisoryErrorDetails: nil
        )
    }

    /// The same folder after a scan with failed checks and some projects ignored.
    static func unfinished(_ sample: Snapshot) -> Snapshot {
        var snapshot = sample
        let offline = "registry.npmjs.org didn’t answer in time"
        for index in snapshot.repositories.indices {
            switch snapshot.repositories[index].name {
            case "lighthouse-tours":
                snapshot.repositories[index].latestUnknown = 2
                snapshot.repositories[index].securityGaps = ["No lockfile"]
            case "coastal-walks", "zine-fair", "tram-board":
                snapshot.repositories[index].mark = .ignored
            default: break
            }
        }
        if let index = snapshot.packages.firstIndex(where: { $0.name == "dotenv" }) {
            snapshot.packages[index].checks = snapshot.packages[index].versionSpread.flatMap { usage in
                usage.projects.map {
                    DependencyCheck(
                        project: $0, version: usage.version, registry: checked,
                        advisory: CheckOutcome(
                            status: "skipped", reason: "you are signed in to the package registry, so the name may be private", lastAttempt: nil, lastSuccess: nil, stale: false
                        ),
                        drift: "minor", securitySeverity: nil
                    )
                }
            }
        }
        snapshot.registryErrors = 2
        snapshot.registryErrorDetails = [.init(package: "@acme/schema", reason: offline), .init(package: "react", reason: offline)]
        return snapshot
    }

    // MARK: Updating typescript

    static let updatePlan = UpdatePlan(
        gitStatus: nil, planId: "preview-plan", package: "typescript", projectScope: nil, strategy: .latest, count: 3,
        projects: [
            target("museum-map", "pnpm", "pnpm add -D typescript@7.1.2"),
            target("recipe-box", "npm", "npm install --save-dev typescript@7.1.2"),
            target("weather-desk", "yarn", "yarn add -D typescript@7.1.2")
        ]
    )

    /// The projects the plan leaves unticked.
    static let unplannedProjects: Set<String> = ["bike-hire", "choir-rota", "market-stalls", "tide-times"]

    static let updateRun = UpdateRun(package: "typescript", count: 3, updated: 3, projects: updatePlan.projects.map(updated))

    static let failedRun = UpdateRun(package: "typescript", count: 3, updated: 2, projects: updatePlan.projects.map { target in
        target.project == "weather-desk"
            ? PreviewFixtures.target(target.project, target.packageManager, target.command, success: false, error: "Yarn couldn’t reach the registry. Check your connection, then retry.")
            : updated(target)
    })

    static let blockedTarget = target("weather-desk", "yarn", "yarn add -D typescript@7.1.2", missing: "Yarn")

    private static func updated(_ target: UpdateTarget) -> UpdateTarget {
        let lockfile = ["pnpm": "pnpm-lock.yaml", "npm": "package-lock.json", "yarn": "yarn.lock"][target.packageManager] ?? ""
        return PreviewFixtures.target(target.project, target.packageManager, target.command, success: true, files: ["package.json", lockfile])
    }

    private static func target(
        _ project: String, _ manager: String, _ command: String, success: Bool? = nil, error: String? = nil, missing: String? = nil, files: [String]? = nil
    ) -> UpdateTarget {
        UpdateTarget(
            changedFiles: files, package: "typescript", project: project, path: "\(root)/\(project)", packageManager: manager, kind: "dev",
            registryName: nil, oldVersion: "7.0.2", newVersion: "7.1.2", severity: .minor, command: command, catalogFile: nil, catalogName: nil,
            success: success, error: error, output: nil, missingPackageManager: missing, outputTruncated: nil, outputOmitted: nil,
            mutationApplied: success, outcomeUnknown: nil
        )
    }

    // MARK: Projects

    private static let root = "/Users/sample/Sites"

    private struct Seed {
        let name: String
        let daysAgo: Int
        var workspaces: [String] = []
        var vulnerable: [String] = []
        /// Its versions of the starred packages.
        var versions: [String: String] = [:]
        var major = 0
        var minor = 0
        var patch = 0
    }

    private static let starredProjects: [Seed] = [
        .init(name: "market-stalls", daysAgo: 0, workspaces: ["apps/api", "packages/db"], vulnerable: ["minimist", "form-data", "jsonwebtoken"], versions: ["@acme/schema": "3.9.0", "next": "15.4.6", "typescript": "6.0.3"], major: 5, minor: 22, patch: 8),
        .init(name: "bakery-orders", daysAgo: 0, vulnerable: ["minimist", "jsonwebtoken", "zod"], versions: ["next": "16.0.4", "typescript": "7.1.2"], major: 2, minor: 4, patch: 2),
        .init(name: "bike-hire", daysAgo: 1, workspaces: ["apps/web"], vulnerable: ["minimist", "jsonwebtoken", "zod"], versions: ["@acme/schema": "4.1.0", "next": "16.2.1", "typescript": "6.0.3"], major: 4, minor: 9, patch: 5),
        .init(name: "garden-diary", daysAgo: 6, vulnerable: ["minimist"], versions: ["@acme/schema": "4.2.0", "typescript": "7.1.2"], major: 1, minor: 5, patch: 2),
        .init(name: "tide-times", daysAgo: 0, vulnerable: ["zod"], versions: ["@acme/schema": "3.9.0", "next": "16.2.1", "typescript": "6.0.3"], major: 3, minor: 8, patch: 4),
        .init(name: "museum-map", daysAgo: 2, vulnerable: ["esbuild"], versions: ["@acme/schema": "4.2.0", "next": "16.2.0", "typescript": "7.0.2"], minor: 3, patch: 1),
        .init(name: "choir-rota", daysAgo: 3, vulnerable: ["path-to-regexp"], versions: ["@acme/schema": "4.1.0", "next": "15.4.6", "typescript": "5.9.3"], major: 8, minor: 14, patch: 6),
        .init(name: "weather-desk", daysAgo: 12, versions: ["@acme/schema": "4.1.3", "typescript": "7.0.2"], minor: 1, patch: 1),
        .init(name: "recipe-box", daysAgo: 21, vulnerable: ["drizzle-orm"], versions: ["next": "16.2.1", "typescript": "7.0.2"], major: 2, minor: 6, patch: 2),
        .init(name: "ski-school", daysAgo: 5, vulnerable: ["jose"], versions: ["@acme/schema": "4.2.0", "next": "16.2.1", "typescript": "7.1.2"], major: 3, minor: 7, patch: 3),
        .init(name: "book-club", daysAgo: 8, versions: ["@acme/schema": "4.2.0", "typescript": "7.1.2"], major: 1, minor: 4, patch: 1),
        .init(name: "lighthouse-tours", daysAgo: 0, versions: ["@acme/schema": "4.2.0", "next": "16.2.1", "typescript": "7.1.2"])
    ]

    private static let otherProjects: [Seed] = [
        "parcel-notes", "allotment-map", "film-club", "harbour-times", "quiz-night", "seed-library", "tram-board",
        "village-hall", "walking-group", "wood-shop", "yarn-store", "zine-fair", "coastal-walks"
    ].enumerated().map { index, name in
        Seed(name: name, daysAgo: 16 + index * 55, vulnerable: ["minimist"], major: 4 + index % 5, minor: 12 + index, patch: 3 + index % 5)
    }

    // MARK: Packages

    private struct Issue {
        let severity: String
        let from: String
        let to: String
        let summary: String
        let advisory: String
        var installer: String?
    }

    private static let issues: [String: Issue] = [
        "minimist": .init(severity: "CRITICAL", from: "1.2.5", to: "1.2.6", summary: "Prototype pollution", advisory: "GHSA-xvch-5gv4-984h"),
        "form-data": .init(severity: "CRITICAL", from: "4.0.3", to: "4.0.4", summary: "Predictable boundaries", advisory: "GHSA-fjxv-7rqg-78g4", installer: "axios"),
        "jsonwebtoken": .init(severity: "HIGH", from: "8.5.1", to: "9.0.0", summary: "Signature check bypass", advisory: "GHSA-qwph-4952-7xr6"),
        "zod": .init(severity: "HIGH", from: "3.22.2", to: "3.22.3", summary: "Denial of service", advisory: "GHSA-m95q-7qp3-xv42"),
        "path-to-regexp": .init(severity: "HIGH", from: "0.1.7", to: "0.1.10", summary: "A slow route pattern can block the server", advisory: "GHSA-9wv6-86v2-598j", installer: "express"),
        "drizzle-orm": .init(severity: "HIGH", from: "0.44.7", to: "0.45.2", summary: "SQL injection through identifiers", advisory: "GHSA-gpj5-g38j-94v9"),
        "esbuild": .init(severity: "MODERATE", from: "0.24.0", to: "0.25.0", summary: "Any site can read the dev server", advisory: "GHSA-67mh-4wv8-2f99"),
        "jose": .init(severity: "MODERATE", from: "4.15.4", to: "4.15.5", summary: "Compressed tokens can use up memory", advisory: "GHSA-hhhv-q57g-882q")
    ]

    private static let starredVersions = ["@acme/schema": "4.2.0", "next": "16.2.1", "typescript": "7.1.2"]

    private static let majors: [(String, String, String)] = [
        ("eslint", "9.39.1", "10.2.0"), ("vite", "7.2.4", "8.0.3"), ("commander", "14.0.3", "15.1.0"), ("date-fns", "4.1.0", "5.0.1"),
        ("express", "4.21.2", "5.2.1"), ("execa", "9.6.0", "10.0.0"), ("nanoid", "5.1.6", "6.0.0"), ("p-limit", "7.2.0", "8.0.0"), ("rimraf", "5.0.10", "6.1.2")
    ]
    private static let minors: [(String, String, String)] = [
        "@biomejs/biome", "@playwright/test", "@tanstack/react-query", "@types/node", "@vercel/analytics", "ai", "axios", "clsx", "cmdk", "dotenv",
        "framer-motion", "hono", "ioredis", "lucide-react", "pg", "pino", "postcss", "prettier", "react-hook-form", "resend", "sharp", "stripe",
        "swr", "tailwindcss", "tsx", "vitest", "zustand"
    ].enumerated().map { ($1, "\($0 % 5 + 1).\($0 % 7 + 2).0", "\($0 % 5 + 1).\($0 % 7 + 5).0") }
    private static let patches: [(String, String, String)] = [
        "@radix-ui/react-dialog", "autoprefixer", "chalk", "cors", "fast-glob", "fuse.js", "globals", "jsdom", "next-themes", "semver", "sonner", "tailwind-merge", "yaml"
    ].enumerated().map { ($1, "\($0 % 4 + 1).\($0 % 6 + 1).2", "\($0 % 4 + 1).\($0 % 6 + 1).4") }

    private static let skippedVersions = ["chokidar": ("4.0.3", "5.0.0"), "uuid": ("11.1.0", "13.0.0")]

    /// Bursts of work that stop at the project's last commit.
    private static func weeklyCommits(_ seed: Seed, at index: Int) -> [Int] {
        let last = 51 - seed.daysAgo / 7
        return (0..<52).map { week in
            guard week <= last else { return 0 }
            let wave = sin(Double(week + index * 9) / (3.5 + Double(index % 4))) + sin(Double(week * (index % 3 + 2)) / 2.3) * 0.6
            let commits = Int((wave * Double(6 + index * 7 % 17)).rounded())
            return week == last ? max(2, commits) : max(0, commits)
        }
    }

    private static func repository(_ seed: Seed, at index: Int, mark: ProjectMark?) -> Repository {
        let projects = [seed.name] + seed.workspaces.map { "\(seed.name)/\($0)" }
        func update(_ name: String, _ severity: String, _ from: String, _ to: String) -> RepositoryUpdate {
            RepositoryUpdate(package: name, severity: severity, versions: [.init(from: from, to: to)], projects: [seed.name])
        }
        func some(_ count: Int, _ severity: String, of pool: [(String, String, String)]) -> [RepositoryUpdate] {
            // Each project starts from its own place in the list, so none has the same few.
            (0..<count).map { pool[($0 + index) % pool.count] }.map { update($0.0, severity, $0.1, $0.2) }
        }
        let vulnerable = seed.vulnerable.compactMap { name in
            issues[name].map { issue in
                RepositoryUpdate(
                    package: name, severity: issue.severity, versions: [.init(from: issue.from, to: issue.to)],
                    projects: [name == "minimist" || projects.count == 1 ? projects[projects.count - 1] : projects[1]],
                    summary: issue.summary, installedBy: issue.installer
                )
            }
        }
        let starred = seed.versions.sorted { $0.key < $1.key }.compactMap { name, version -> RepositoryUpdate? in
            guard let latest = starredVersions[name], let jump = VersionJump(from: version, to: latest) else { return nil }
            return update(name, jump.title.lowercased(), version, latest)
        }
        return Repository(
            name: seed.name, path: "\(root)/\(seed.name)", mark: mark, inGit: true,
            lastCommit: Int(Date.now.addingTimeInterval(TimeInterval(-86_400 * seed.daysAgo)).timeIntervalSince1970),
            weeklyCommits: weeklyCommits(seed, at: index),
            projects: projects,
            updates: vulnerable + starred + some(seed.major, "major", of: majors) + some(seed.minor, "minor", of: minors) + some(seed.patch, "patch", of: patches),
            skipped: index < 3 && mark == .starred ? skippedVersions.sorted { $0.key < $1.key }.map { update($0.key, "major", $0.value.0, $0.value.1) } : nil
        )
    }

    /// Everything the projects list, on the version each has.
    private static func packages(in repositories: [Repository]) -> [PackageSpread] {
        var usages: [String: [String: (projects: [String], severity: Severity)]] = [:]
        var latest = starredVersions
        func add(_ name: String, _ version: String, _ projects: [String], _ severity: Severity) {
            usages[name, default: [:]][version, default: ([], severity)].projects += projects
        }
        for repository in repositories {
            for update in repository.updates + (repository.skipped ?? []) where update.installedBy == nil {
                guard let change = update.versions.first else { continue }
                let severity = Severity(rawValue: update.severity) ?? .critical
                add(update.package, change.from, update.projects, severity)
                latest[update.package] = change.to
            }
        }
        for (name, version) in starredVersions {
            add(name, version, starredProjects.filter { $0.versions[name] == version }.map(\.name), .current)
        }
        for name in ["react", "react-dom"] {
            add(name, "19.2.1", starredProjects.map(\.name), .current)
            latest[name] = "19.2.1"
        }
        return usages.map { name, versions in
            PackageSpread(
                name: name, latestVersion: latest[name] ?? "", projectCount: Set(versions.values.flatMap(\.projects)).count,
                isInternal: name.hasPrefix("@acme/"), isCatalog: false, worstSeverity: versions.values.map(\.severity).max() ?? .current,
                versionSpread: versions.map { .init(version: $0.key, source: "lockfile", projects: $0.value.projects, severity: $0.value.severity) },
                advisories: nil, guidance: guidance[name].map { [$0] }
            )
        }
        .sorted { $0.name < $1.name }
    }

    private static let checked = CheckOutcome(status: "checked", reason: nil, lastAttempt: "2026-12-23T08:41:00Z", lastSuccess: "2026-12-23T08:41:00Z", stale: false)

    private static func findings(in repositories: [Repository]) -> [ReviewFinding] {
        issues.map { name, issue in
            let affected = repositories.flatMap(\.updates).filter { $0.package == name }.flatMap(\.projects)
            return ReviewFinding(
                package: name, version: issue.from, severity: issue.severity,
                advisories: [.init(id: issue.advisory, summary: issue.summary, severity: issue.severity, url: "https://github.com/advisories/\(issue.advisory)", fixedIn: [issue.to])],
                fixedIn: [issue.to], installs: affected.count,
                exposures: affected.map { .init(project: $0, path: (issue.installer.map { ["\($0)@1.7.2"] } ?? []) + ["\(name)@\(issue.from)"], otherRoutes: 0) },
                check: checked
            )
        }
        .sorted { $0.package < $1.package }
    }

    private static func releases(in repositories: [Repository]) -> [ReleaseEvidence] {
        func release(_ name: String, _ version: String, _ excerpt: String, _ source: String) -> ReleaseEvidence {
            let projects = repositories.filter { ($0.updates + ($0.skipped ?? [])).contains { $0.package == name } }.flatMap(\.projects)
            return ReleaseEvidence(
                package: name, version: version, source: source, publishedAt: "2026-12-02T00:00:00Z", excerpt: excerpt, qualifier: "",
                check: checked, projects: projects, deferredProjects: skippedVersions[name] == nil ? [] : projects
            )
        }
        return [
            release("typescript", "7.1.2", "Speeds up project references and removes the options deprecated in 6.0. Projects that still set them need a change to tsconfig.json first.", "https://github.com/microsoft/TypeScript/releases/tag/v7.1.2"),
            release("chokidar", "5.0.0", "Drops support for Node 18 and the CommonJS build.", "https://github.com/paulmillr/chokidar/releases/tag/5.0.0"),
            release("uuid", "13.0.0", "Drops support for Node 18.", "https://github.com/uuidjs/uuid/releases/tag/v13.0.0")
        ]
    }

    private static let guidance: [String: DependencyGuidance] = {
        func note(_ package: String, _ reason: String, unless: String) -> (String, DependencyGuidance) {
            (package, DependencyGuidance(
                id: "\(package)-built-in", category: "Built-in available", title: package, package: package, suggested: "Node",
                reason: reason, confidence: "high", effort: "low", whenToIgnore: unless, recommendation: "", reviewedAt: "2026-10-04"
            ))
        }
        return Dictionary(uniqueKeysWithValues: [
            note("minimist", "Node has parseArgs built in, so you may not need minimist.", unless: "Keep it if you rely on its loose parsing."),
            note("dotenv", "Node 20.6 and later read .env files themselves.", unless: "Keep it if you use dotenv-expand."),
            note("rimraf", "Node’s fs.rm removes folders and everything in them.", unless: "Keep it for its glob patterns."),
            note("uuid", "Node and browsers have crypto.randomUUID.", unless: "Keep it if you need another kind of ID."),
            note("chalk", "Node’s util.styleText colours terminal text.", unless: "Keep it if you support Node 18."),
            note("execa", "Node’s child_process has promises.", unless: "Keep it for its pipes and error messages.")
        ])
    }()
}
