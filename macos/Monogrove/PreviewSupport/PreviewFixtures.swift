import Foundation

/// Deterministic, production-shaped data used by previews, visual baselines,
/// performance checks, and the explicitly requested UI fixture launch mode.
///
/// Keeping it outside the transport/domain models makes it impossible to
/// mistake fixture data for protocol behavior while retaining one canonical
/// visual contract for the application.
enum PreviewFixtures {
    static let workspace = Snapshot(
        rootDir: "/Users/sample/Sites",
        stats: .init(
            totalProjects: 504,
            totalDependencies: 12_500,
            uniqueDependencies: 1_277,
            currentCount: 646,
            patchCount: 90,
            minorCount: 100,
            majorCount: 400,
            criticalCount: 41,
            scanTimeMs: 3_410
        ),
        packages: packages,
        projects: [
            .init(name: "agentsurface", path: "/Users/sample/Sites/agentsurface", packageManager: "pnpm", dependencyCount: 84, outdatedCount: 18),
            .init(name: "driftsheet", path: "/Users/sample/Sites/driftsheet", packageManager: "pnpm", dependencyCount: 62, outdatedCount: 11),
            .init(name: "scaffold", path: "/Users/sample/Sites/scaffold", packageManager: "npm", dependencyCount: 18, outdatedCount: 2)
        ],
        availableProjects: projectListings,
        projectFilter: [],
        registryErrors: 0,
        registryErrorDetails: nil,
        advisoryErrors: 0,
        advisoryErrorDetails: nil
    )

    /// A deliberately small accessibility tree for interaction-focused UI
    /// tests. XCTest asks macOS to serialize every accessible row whenever it
    /// evaluates a query. Keeping 631 packages and hundreds of update targets
    /// in those tests made the hosted Intel runner spend tens of seconds on a
    /// single `exists` check, even though the native tables themselves remain
    /// virtualized and fast. Large-data performance and screenshot tests still
    /// use `workspace`; this variant changes only off-screen fixture volume.
    static let interactionWorkspace: Snapshot = {
        let interactionPackages = packages.prefix(24).map { package in
            PackageSpread(
                name: package.name,
                latestVersion: package.latestVersion,
                projectCount: package.projectCount,
                isInternal: package.isInternal,
                isCatalog: package.isCatalog,
                worstSeverity: package.worstSeverity,
                versionSpread: package.versionSpread.map { usage in
                    VersionUsage(
                        version: usage.version,
                        source: usage.source,
                        projects: Array(usage.projects.prefix(2)),
                        severity: usage.severity
                    )
                },
                advisories: package.advisories,
                guidance: package.guidance
            )
        }
        return Snapshot(
            rootDir: workspace.rootDir,
            stats: workspace.stats,
            packages: interactionPackages,
            projects: workspace.projects,
            availableProjects: Array(projectListings.prefix(20)),
            projectFilter: workspace.projectFilter,
            registryErrors: workspace.registryErrors,
            registryErrorDetails: workspace.registryErrorDetails,
            advisoryErrors: workspace.advisoryErrors,
            advisoryErrorDetails: workspace.advisoryErrorDetails
        )
    }()

    /// The dependency review: security findings, maintenance guidance and
    /// release evidence, including the incomplete checks that must stay visible.
    static let reviewWorkspace: Snapshot = {
        var snapshot = workspace
        let checked = CheckOutcome(status: "checked", reason: nil, lastAttempt: "2026-12-23T08:41:00Z", lastSuccess: "2026-12-23T08:41:00Z", stale: false)
        snapshot.graph = DependencyGraph(coverage: [
            .init(project: "agentsurface", status: "checked", reason: nil),
            .init(project: "motif/apps/web", status: "checked", reason: nil),
            .init(project: "foundling/apps/web", status: "unsupported", reason: "bun.lockb can't be read. Run bun install --save-text-lockfile, then rescan"),
            .init(project: "scaffold", status: "missing", reason: "No lockfile found. Install its packages, then rescan")
        ])
        snapshot.advisoryChecks = [
            "@howells/typescript-config": .init(status: "skipped", reason: "Private package; public lookup not allowed", lastAttempt: nil, lastSuccess: nil, stale: false),
            "drizzle-orm": .init(status: "checked", reason: nil, lastAttempt: "2026-12-20T08:41:00Z", lastSuccess: "2026-12-20T08:41:00Z", stale: true)
        ]
        snapshot.findings = [
            ReviewFinding(
                package: "next",
                version: "14.2.3",
                severity: "CRITICAL",
                advisories: [.init(
                    id: "GHSA-f82v-jwr5-mffw",
                    summary: "Authorization bypass in Next.js middleware lets a crafted x-middleware-subrequest header skip route protection.",
                    severity: "CRITICAL",
                    url: "https://github.com/advisories/GHSA-f82v-jwr5-mffw",
                    fixedIn: ["14.2.25", "15.2.3"]
                )],
                fixedIn: ["14.2.25", "15.2.3"],
                installs: 2,
                exposures: [
                    .init(project: "agentsurface", path: ["next@14.2.3"], otherRoutes: 0),
                    .init(project: "motif/apps/web", path: ["next@14.2.3"], otherRoutes: 0)
                ],
                check: checked
            ),
            ReviewFinding(
                package: "cookie",
                version: "0.6.0",
                severity: "MODERATE",
                advisories: [.init(
                    id: "GHSA-pxg6-pf52-xh8x",
                    summary: "cookie accepts cookie name, path and domain with out-of-bounds characters.",
                    severity: "MODERATE",
                    url: "https://github.com/advisories/GHSA-pxg6-pf52-xh8x",
                    fixedIn: ["0.7.0"]
                )],
                fixedIn: ["0.7.0"],
                installs: 1,
                exposures: [
                    .init(project: "motif/apps/web", path: ["@auth/core@0.34.2", "cookie@0.6.0"], otherRoutes: 0)
                ],
                check: checked
            )
        ]
        snapshot.releases = [
            ReleaseEvidence(
                title: "v4.0.0",
                reviewCandidate: true,
                package: "tailwindcss",
                version: "4.0.0",
                source: "https://github.com/tailwindlabs/tailwindcss/releases/tag/v4.0.0",
                publishedAt: "2025-01-22T00:00:00Z",
                excerpt: "A ground-up rewrite with a new high-performance engine. Full builds are up to 5× faster and incremental builds over 100× faster. Configuration moves into CSS with @theme, and automatic content detection replaces the content array.",
                qualifier: "Publisher release notes; performance claims are not verified for your project.",
                check: checked,
                projects: ["agentsurface", "motif/apps/web", "driftsheet/apps/web"],
                deferredProjects: []
            ),
            ReleaseEvidence(
                title: "v4.0.0",
                reviewCandidate: true,
                package: "zod",
                version: "4.0.0",
                source: nil,
                publishedAt: nil,
                excerpt: nil,
                qualifier: "Publisher release notes; performance claims are not verified for your project.",
                check: .init(status: "unavailable", reason: "Release notes are not published on GitHub for this version", lastAttempt: "2026-12-23T08:41:00Z", lastSuccess: nil, stale: false),
                projects: ["agentsurface", "foundling/apps/web"],
                deferredProjects: ["foundling/apps/web"]
            )
        ]
        let guidance: [String: DependencyGuidance] = [
            "dotenv": .init(
                id: "dotenv-built-in",
                category: "Built-in available",
                title: "Node can load .env files itself",
                package: "dotenv",
                suggested: "node --env-file",
                reason: "Node 20.6 and later read .env files natively, so dotenv is often one dependency more than a project needs.",
                confidence: "high",
                effort: "low",
                whenToIgnore: "Keep it if you rely on dotenv-expand or support older Node releases.",
                recommendation: "Prefer node --env-file where the runtime allows it.",
                prompt: "Assess the dotenv usage in this repository and report whether node --env-file can replace it. Do not modify files; report first.",
                reviewedAt: "2026-10-04"
            ),
            "clsx": .init(
                id: "clsx-tailwind-merge",
                category: "Contextual alternative",
                title: "clsx and tailwind-merge overlap",
                package: "clsx",
                suggested: "a single cn() helper",
                reason: "Projects using both often wrap them in a cn() helper; keeping the pair in one place avoids duplicated class logic.",
                confidence: "medium",
                effort: "low",
                whenToIgnore: "Leave it if clsx is only used outside Tailwind components.",
                recommendation: "Consolidate class composition behind one helper.",
                prompt: nil,
                reviewedAt: "2026-09-28"
            )
        ]
        let dotenvProjects = (1...55).map { String(format: "project-%03d", $0) }
        let spreads: [String: [VersionUsage]] = [
            "tailwindcss": [
                .init(version: "3.4.17", source: "lockfile", projects: ["agentsurface", "motif/apps/web"], severity: .major),
                .init(version: "3.3.2", source: "lockfile", projects: ["driftsheet/apps/web"], severity: .major)
            ],
            "zod": [
                .init(version: "3.23.8", source: "lockfile", projects: ["agentsurface", "foundling/apps/web"], severity: .major)
            ],
            "dotenv": [
                .init(version: "16.4.5", source: "lockfile", projects: Array(dotenvProjects.prefix(41)), severity: .major),
                .init(version: "16.0.3", source: "lockfile", projects: Array(dotenvProjects.dropFirst(41)), severity: .major)
            ]
        ]
        snapshot.packages = snapshot.packages.map { package in
            let note = guidance[package.name]
            let spread = spreads[package.name]
            let latest = ["zod": "4.0.0", "tailwindcss": "4.0.0", "next": "15.5.4"][package.name]
            guard note != nil || spread != nil || latest != nil else { return package }
            return PackageSpread(
                name: package.name,
                latestVersion: latest ?? package.latestVersion,
                projectCount: package.projectCount,
                isInternal: package.isInternal,
                isCatalog: package.isCatalog,
                worstSeverity: package.worstSeverity,
                versionSpread: spread ?? package.versionSpread,
                advisories: package.advisories,
                guidance: note.map { [$0] } ?? package.guidance
            )
        }
        return snapshot
    }()

    /// A dry run of the workspace's selected package, so the plan, the
    /// selection count and the version list all describe the same update.
    static func updatePlan(for workspace: Snapshot) -> UpdatePlan {
        let package = workspace.packages[0]
        let targets = package.versionSpread
            .filter { $0.severity != .current }
            .flatMap { usage in
                usage.projects.map { project in
                    UpdateTarget(package: package.name, project: project, path: "\(workspace.rootDir)/\(project)", packageManager: "pnpm", kind: "dev", registryName: nil, oldVersion: usage.version, newVersion: package.latestVersion, severity: usage.severity, command: "pnpm add -D \(package.name)@\(package.latestVersion)", catalogFile: nil, catalogName: nil, success: nil, error: nil, output: nil, missingPackageManager: nil, outputTruncated: nil, outputOmitted: nil, mutationApplied: nil, outcomeUnknown: nil)
                }
            }
            .sorted { $0.project < $1.project }
        return UpdatePlan(planId: "preview-plan", package: package.name, projectScope: nil, strategy: .latest, count: targets.count, projects: targets)
    }

    private static let projectListings: [ProjectListing] = {
        let names = [
            "agentsurface", "driftsheet", "driftsheet/apps/web", "driftsheet/packages/db", "fortnight/apps/web", "foundling", "foundling/apps/web", "foundling/packages/ui", "motif", "motif/apps/cli", "motif/apps/web", "motif/packages/motif-sdk", "overcoat", "rulebook", "rulebook/apps/web", "rulebook/packages/db", "sitemark", "tearaway", "monogrove", "scaffold"
        ] + (1...484).map { String(format: "workspace-%03d", $0) }
        return names.map { name in
            ProjectListing(
                name: name,
                path: "/Users/sample/Sites/\(name)",
                packageManager: "pnpm",
                monorepoRoot: nil,
                isMonorepoRoot: !name.contains("/"),
                group: "Sites"
            )
        }
    }()

    private static let packages: [PackageSpread] = {
        let canonicalProjects = [
            "agentsurface", "driftsheet", "driftsheet/apps/web", "driftsheet/packages/db", "fortnight/apps/web", "foundling", "foundling/apps/web", "foundling/packages/ui", "motif", "motif/apps/cli", "motif/apps/web", "motif/packages/motif-sdk", "overcoat", "rulebook", "rulebook/apps/web", "rulebook/packages/db", "sitemark", "tearaway"
        ]
        let majorProjects = canonicalProjects
            + ["faceplacer", "faceplacer/site", "foolscap", "foolscap/apps/web", "kinecho", "kinecho/site", "scaffold", "scaffold/docs"] + (1...295).map { String(format: "workspace-%03d", $0) }
        let patchProjects = ["motif/packages/ui", "ombra", "ombra/site", "overcoat/apps/web", "overcoat/packages/db", "rulebook/packages/email", "rulebook/packages/ui", "sitemark/apps/web", "sitemark/packages/db", "tearaway/apps/web"]
        let currentProjects = (1...32).map { String(format: "current-project-%02d", $0) }
        let typescriptVersions: [VersionUsage] = [
            .init(version: "7.1.2", source: "lockfile", projects: Array(currentProjects.prefix(32)), severity: .current),
            .init(version: "6.0.3", source: "lockfile", projects: Array(majorProjects.prefix(261)), severity: .major),
            .init(version: "6.0.2", source: "lockfile", projects: patchProjects, severity: .major),
            .init(version: "5.9.3", source: "lockfile", projects: Array(majorProjects[261..<313]), severity: .major),
            .init(version: "5.9.2", source: "lockfile", projects: [majorProjects[313]], severity: .major),
            .init(version: "5.8.3", source: "lockfile", projects: [majorProjects[314]], severity: .major),
            .init(version: "5.7.3", source: "manifest", projects: [majorProjects[315]], severity: .major),
            .init(version: "5.5.3", source: "lockfile", projects: [majorProjects[316]], severity: .major),
            .init(version: "5.4.5", source: "lockfile", projects: [majorProjects[317]], severity: .major),
            .init(version: "5.0.4", source: "manifest", projects: [majorProjects[318]], severity: .major),
            .init(version: "5.0.2", source: "manifest", projects: [majorProjects[319]], severity: .major),
            .init(version: "4.9.5", source: "lockfile", projects: [majorProjects[320]], severity: .major)
        ]
        let featured: [(String, Int, Severity)] = [
            ("typescript", 363, .major),
            ("@types/node", 209, .major),
            ("@types/react", 193, .major),
            ("react", 188, .major),
            ("@types/react-dom", 160, .major),
            ("react-dom", 159, .major),
            ("@howells/typescript-config", 140, .patch),
            ("zod", 140, .major),
            ("vitest", 110, .major),
            ("next", 98, .critical),
            ("lucide-react", 97, .major),
            ("tsx", 97, .minor),
            ("tailwindcss", 90, .major),
            ("drizzle-orm", 68, .critical),
            ("@tailwindcss/postcss", 67, .minor),
            ("motion", 66, .major),
            ("dotenv", 55, .major),
            ("clsx", 51, .major),
            ("tailwind-merge", 46, .minor)
        ]
        let visible = featured.map { name, count, severity in
            PackageSpread(
                name: name,
                latestVersion: name == "typescript" ? "7.1.2" : "latest",
                projectCount: count,
                isInternal: name.hasPrefix("@howells/"),
                isCatalog: false,
                worstSeverity: severity,
                versionSpread: name == "typescript"
                    ? typescriptVersions
                    : [.init(version: "1.0.0", source: "lockfile", projects: ["agentsurface"], severity: severity)],
                advisories: name == "next"
                    ? [.init(id: "GHSA-SAMPLE", summary: "Critical security advisory", severity: "CRITICAL", url: "https://github.com/advisories/GHSA-SAMPLE")]
                    : nil,
                guidance: nil
            )
        }
        let filler = (1...(631 - visible.count)).map { index in
            PackageSpread(
                name: index == 1 ? "zustand" : String(format: "zz-package-%03d", index),
                latestVersion: "2.0.0",
                projectCount: max(1, 46 - index / 18),
                isInternal: false,
                isCatalog: false,
                worstSeverity: index.isMultiple(of: 11) ? .minor : .major,
                versionSpread: [.init(version: "1.0.0", source: "lockfile", projects: ["agentsurface"], severity: .major)],
                advisories: nil,
                guidance: nil
            )
        }
        return visible + filler
    }()
}
