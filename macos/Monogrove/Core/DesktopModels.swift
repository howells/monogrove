import Foundation

// These Codable value types are the Swift side of the Go helper contract.
// Keep them free of presentation state and sample data: decoded snapshots can
// cross actor boundaries safely because the values conform to `Sendable`.
struct Snapshot: Codable, Equatable, Sendable {
    var findings: [ReviewFinding]? = nil
    var releases: [ReleaseEvidence]? = nil
    var graph: DependencyGraph? = nil
    var advisoryChecks: [String: CheckOutcome]? = nil

    var rootDir: String
    var stats: WorkspaceStats
    var packages: [PackageSpread]
    var projects: [Project]
    var outdatedPackageCount: Int { packages.count { $0.worstSeverity.isOutdated } }
    var availableProjects: [ProjectListing]
    var repositories: [Repository] = []
    var starredPackages: [String] = []
    var projectFilter: [String]
    var registryErrors: Int
    var registryErrorDetails: [RegistryErrorDetail]?
    var advisoryErrors: Int
    var advisoryErrorDetails: [RegistryErrorDetail]?
}

struct WorkspaceStats: Codable, Equatable, Sendable {
    let totalProjects: Int
    let totalDependencies: Int
    let uniqueDependencies: Int
    let currentCount: Int
    let patchCount: Int
    let minorCount: Int
    let majorCount: Int
    let criticalCount: Int
    let scanTimeMs: Int64
}

struct RegistryErrorDetail: Codable, Equatable, Sendable, Identifiable {
    let package: String
    let reason: String
    var id: String { package + reason }
}

struct Project: Codable, Equatable, Sendable, Identifiable {
    let name: String
    let path: String
    let packageManager: String
    let dependencyCount: Int
    let outdatedCount: Int
    var id: String { path }
}

struct ProjectListing: Codable, Equatable, Sendable, Identifiable {
    let name: String
    let path: String
    let packageManager: String
    let monorepoRoot: String?
    let isMonorepoRoot: Bool?
    let group: String?
    var id: String { path }
}

/// One row of the overview: a Git checkout, or a project outside Git.
struct Repository: Codable, Equatable, Sendable, Identifiable {
    let name: String
    let path: String
    var mark: ProjectMark? = nil
    let inGit: Bool
    /// In Unix seconds. Nil when Git couldn't say.
    var lastCommit: Int? = nil
    let projects: [String]
    /// Each package once, worst first.
    let updates: [RepositoryUpdate]
    /// Versions it won't be offered.
    var skipped: [RepositoryUpdate]? = nil
    var latestUnknown: Int? = nil
    var securityGaps: [String]? = nil
    var id: String { path }
}

enum ProjectMark: String, Codable, Sendable {
    case starred, ignored
}

/// One package to update. A vulnerable one goes to the version with the fix.
struct RepositoryUpdate: Codable, Equatable, Sendable, Identifiable {
    let package: String
    /// An advisory's rating in capitals, or the size of the change.
    let severity: String
    let versions: [VersionChange]
    let projects: [String]
    var summary: String? = nil
    var installedBy: String? = nil
    var id: String { package }
}

struct VersionChange: Codable, Equatable, Sendable {
    let from: String
    /// Nil when no fixed version is known.
    var to: String? = nil
}

enum Severity: String, Codable, CaseIterable, Comparable, Sendable {
    case current, patch, minor, major, critical
    case unknown

    init(from decoder: Decoder) throws {
        let value = try decoder.singleValueContainer().decode(String.self)
        self = Severity(rawValue: value.lowercased()) ?? .unknown
    }

    static func < (lhs: Severity, rhs: Severity) -> Bool {
        let order: [Severity] = [.unknown, .current, .patch, .minor, .major, .critical]
        return order.firstIndex(of: lhs)! < order.firstIndex(of: rhs)!
    }

    /// Unknown means the check found no answer, which is not the same as outdated.
    var isOutdated: Bool { self > .current }

    var title: String {
        // A High advisory raises a package to this as well as a Critical one.
        self == .critical ? "Vulnerable" : rawValue.capitalized
    }
}

struct DependencyCheck: Codable, Equatable, Sendable {
    let project: String
    let version: String
    let registry: CheckOutcome
    let advisory: CheckOutcome
    let drift: String
    let securitySeverity: String?
}

struct CheckOutcome: Codable, Equatable, Sendable {
    let status: String
    let reason: String?
    let lastAttempt: String?
    let lastSuccess: String?
    let stale: Bool
}

struct PackageSpread: Codable, Equatable, Sendable, Identifiable {
    let name: String
    let latestVersion: String
    let projectCount: Int
    let isInternal: Bool
    let isCatalog: Bool?
    let worstSeverity: Severity
    let versionSpread: [VersionUsage]
    let advisories: [AdvisoryRef]?
    let guidance: [DependencyGuidance]?
    var checks: [DependencyCheck]? = nil
    var registryName: String? = nil
    var id: String { name }
}

struct AdvisoryRef: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let summary: String
    let severity: String
    let url: String?
}

struct DependencyGuidance: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let category: String
    let title: String
    let package: String
    let suggested: String
    let reason: String
    let confidence: String
    let effort: String
    let whenToIgnore: String
    let recommendation: String
    let reviewedAt: String?
}

struct VersionUsage: Codable, Equatable, Sendable, Identifiable {
    let version: String
    let source: String
    let projects: [String]
    let severity: Severity
    var id: String { version + source }
}

struct UpdatePlan: Codable, Equatable, Sendable, Identifiable {
    var selection: [String]? = nil
    var gitStatus: [String: String]? = nil
    var impactedProjects: [String]? = nil
    var verification: String? = nil
    let planId: String
    let package: String
    let projectScope: [String]?
    let strategy: UpdateStrategy?
    let count: Int
    let projects: [UpdateTarget]
    var id: String { planId }

    /// Projects this plan touches without updating them, because they share a
    /// lockfile with one it does.
    var otherAffectedProjects: [String] {
        let targets = Set(projects.map(\.project))
        return (impactedProjects ?? []).filter { !targets.contains($0) }
    }
}

struct UpdateTarget: Codable, Equatable, Sendable, Identifiable {
    var changedFiles: [String]? = nil
    var observed: [ObservedDependency]? = nil
    var securityObserved: [ObservedDependency]? = nil
    var securityVerified: Bool? = nil
    var securityPackage: String? = nil
    let package: String?
    let project: String
    let path: String
    let packageManager: String
    let kind: String
    let registryName: String?
    let oldVersion: String
    let newVersion: String
    let severity: Severity
    let command: String
    let catalogFile: String?
    let catalogName: String?
    let success: Bool?
    let error: String?
    let output: String?
    let missingPackageManager: String?
    let outputTruncated: Bool?
    let outputOmitted: Bool?
    let mutationApplied: Bool?
    let outcomeUnknown: Bool?
    var id: String { [package ?? "", project, kind, catalogName ?? ""].joined(separator: "|") }

}

struct LoadProgress: Codable, Equatable, Sendable {
    let done: Int
    let total: Int
    var isTerminal: Bool { total > 0 && done >= total }
}

struct UpdateProgress: Codable, Equatable, Sendable {
    let package: String
    let done: Int
    let total: Int
    let current: UpdateTarget?
    let finished: UpdateTarget?
    var isTerminal: Bool { total > 0 && done >= total }
}

struct UpdateRun: Codable, Equatable, Sendable {
    let package: String
    let count: Int
    let updated: Int
    let projects: [UpdateTarget]
}

struct AppUpdateInfo: Codable, Equatable, Sendable {
    let version: String
    let releaseNotesHtml: String
    let downloadUrl: String
    let downloadSizeBytes: Int64
    let publishedAt: String
    let minimumOsVersion: String?
}

struct DependencyGraph: Codable, Equatable, Sendable {
    let coverage: [GraphCoverage]
}
struct GraphCoverage: Codable, Equatable, Sendable {
    let project: String
    let status: String
    let reason: String?
}
/// How one project comes to have a package, by its shortest route.
struct Exposure: Codable, Equatable, Sendable, Identifiable {
    let project: String
    let path: [String]
    let otherRoutes: Int
    var id: String { project }
}
struct ReviewFinding: Codable, Equatable, Sendable, Identifiable {
    let package: String
    let version: String
    let severity: String
    /// Worst first.
    let advisories: [ReviewAdvisory]
    /// Later versions with no known problem, oldest first.
    let fixedIn: [String]
    let installs: Int
    let exposures: [Exposure]
    let check: CheckOutcome
    var id: String { package + "@" + version }
}
struct ReviewAdvisory: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let summary: String
    let severity: String
    let url: String?
    let fixedIn: [String]?
}
struct ReleaseEvidence: Codable, Equatable, Sendable, Identifiable {
    var title: String? = nil
    var reviewCandidate: Bool? = nil
    let package: String
    let version: String
    let source: String?
    let publishedAt: String?
    let excerpt: String?
    let qualifier: String
    let check: CheckOutcome
    let projects: [String]?
    let deferredProjects: [String]?
    var id: String { package + "@" + version }
}

/// A prompt from the helper, in parts so the page can lay it out. `text` is the same
/// in Markdown for copying, and is empty when nothing is chosen.
struct WrittenPrompt: Codable, Equatable, Sendable {
    let packages: [PromptPackage]
    let projects: [PromptProject]
    let title: String
    let folders: [PromptFolder]
    let heading: String
    let instructions: [PromptInstruction]
    /// Standard instructions that could be added.
    let suggestions: [PromptInstruction]
    let endingHeading: String
    let ending: String
    let text: String

    /// Roughly how many tokens a long prompt takes, at four characters each. Nil
    /// for one an agent can easily read.
    var longTokenCount: Int? {
        let tokens = text.utf8.count / 4
        return tokens < 20_000 ? nil : tokens / 1_000 * 1_000
    }
}
struct PromptPackage: Codable, Equatable, Sendable, Identifiable {
    let name: String
    let severity: String
    let projects: Int
    var id: String { name }
}
struct PromptProject: Codable, Equatable, Sendable, Identifiable {
    let name: String
    let path: String
    var id: String { path }
}
struct PromptFolder: Codable, Equatable, Sendable, Identifiable {
    let name: String
    let path: String
    /// The path as the prompt writes it.
    let folder: String
    let changes: [PromptChange]
    var id: String { path }
}
struct PromptChange: Codable, Equatable, Sendable {
    let package: String
    var from: String?
    var to: String?
    var note: String?
}
struct PromptInstruction: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let text: String
    var isOwn: Bool?
    /// The instruction that goes when this one is added.
    var replaces: String?
}

struct ObservedDependency: Codable, Equatable, Sendable { let project: String; let version: String; let advisoryStatus: String; let remainingAdvisories: [String]? }
