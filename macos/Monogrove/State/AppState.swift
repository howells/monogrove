import Foundation
import Observation

enum WorkspacePhase: Equatable {
    case launching
    case onboarding
    case loading
    case ready
    case failed(String)
}

struct PackageProjectUsage: Identifiable, Equatable, Sendable {
    let projectName: String
    let version: String
    let source: String
    let severity: Severity
    /// Set when a security advisory raised `severity` to critical.
    var advisoryTone: Severity? = nil

    var id: String { projectName }
    var isEligible: Bool { severity.isOutdated }
    var disabledDescription: String? {
        switch severity {
        case .current: "Already current; no update is available."
        case .unknown: "Monogrove can't tell whether this project is behind."
        default: nil
        }
    }
}

/// The three things the window can show.
enum WorkspacePane: Hashable {
    case review, packages, prompt
}

/// Scan/bootstrap state kept separate from selection and update execution so
/// high-frequency changes invalidate only the views that actually read them.
@MainActor
@Observable
final class WorkspaceState {
    var phase: WorkspacePhase = .launching
    var snapshot: Snapshot?
    var loadProgress: LoadProgress?
    var updateInfo: AppUpdateInfo?
    var statusMessage: String?
    var bootstrap: BootstrapResponse?
}

/// The user's current choices, kept apart from the workspace data.
@MainActor
@Observable
final class SelectionState {
    var selectedPackageID: String?
    var selectedProjectNames: Set<String> = []
    var selectedUsageProjectNames: Set<String> = []
    var usageSelectionAnchor: Int?
    var packageSearch = ""
    var severityFilter: Severity?
    var showOnlyOutdated = true

    @discardableResult
    func selectInitialPackage(from packages: [PackageSpread]) -> Bool {
        let previous = selectedPackageID
        if selectedPackageID == nil || !packages.contains(where: { $0.id == selectedPackageID }) {
            selectedPackageID = packages.first?.id
        }
        return previous != selectedPackageID
    }

    func resetUsageSelection(to projectNames: Set<String> = []) {
        selectedUsageProjectNames = projectNames
        usageSelectionAnchor = nil
    }
}

/// State for the review-before-mutation workflow. A reviewed plan is not a
/// reusable command: the Go helper consumes it atomically on execution.
@MainActor
@Observable
final class UpdatePlanState {
    var strategy: UpdateStrategy = .currentRange
    var plan: UpdatePlan?
    var progress: UpdateProgress?
    var result: UpdateRun?
    var isPlanning = false
    var isExecuting = false
    var errorMessage: String?

    /// Whether there is anything for the inspector to show beyond its empty
    /// prompt. Review hides the inspector until a plan, run or error exists.
    var hasContent: Bool {
        plan != nil || result != nil || isPlanning || isExecuting || errorMessage != nil
    }

    func reset() {
        plan = nil
        progress = nil
        result = nil
        isPlanning = false
        isExecuting = false
        errorMessage = nil
    }
}

struct ProgressRateLimiter: Sendable {
    private(set) var lastPublication: TimeInterval?
    let minimumInterval: TimeInterval

    init(maximumHertz: Double = 10) {
        minimumInterval = 1 / maximumHertz
    }

    mutating func shouldPublish(done: Int, total: Int, now: TimeInterval) -> Bool {
        let terminal = total > 0 && done >= total
        guard let lastPublication else {
            self.lastPublication = now
            return true
        }
        guard terminal || now - lastPublication >= minimumInterval else {
            return false
        }
        self.lastPublication = now
        return true
    }

    mutating func reset() {
        lastPublication = nil
    }
}

enum PublishedProgress: Sendable {
    case load(LoadProgress)
    case update(UpdateProgress)
}

/// Correlates and throttles helper progress before it reaches MainActor.
/// CoreClient awaits its event handler for every frame, so doing this work in
/// a dedicated actor prevents a burst from scheduling thousands of main-actor
/// turns merely to discard them.
actor ProgressEventCoalescer {
    private var activeLoadRequestID: UUID?
    private var activeUpdateRequestID: UUID?
    private var loadLimiter = ProgressRateLimiter()
    private var updateLimiter = ProgressRateLimiter()

    func beginLoad(requestID: UUID) {
        activeLoadRequestID = requestID
        loadLimiter.reset()
    }

    func finishLoad(requestID: UUID) {
        if activeLoadRequestID == requestID {
            activeLoadRequestID = nil
        }
    }

    func beginUpdate(requestID: UUID) {
        activeUpdateRequestID = requestID
        updateLimiter.reset()
    }

    func finishUpdate(requestID: UUID) {
        if activeUpdateRequestID == requestID {
            activeUpdateRequestID = nil
        }
    }

    func publishable(
        _ event: DesktopEvent,
        now: TimeInterval = Date.timeIntervalSinceReferenceDate
    ) -> PublishedProgress? {
        switch event.name {
        case "loadProgress":
            guard event.requestID == activeLoadRequestID,
                  let progress = try? event.payload.decode(LoadProgress.self),
                  loadLimiter.shouldPublish(
                    done: progress.done,
                    total: progress.total,
                    now: now
                  ) else {
                return nil
            }
            return .load(progress)
        case "updateProgress":
            guard event.requestID == activeUpdateRequestID,
                  let progress = try? event.payload.decode(UpdateProgress.self),
                  updateLimiter.shouldPublish(
                    done: progress.done,
                    total: progress.total,
                    now: now
                  ) else {
                return nil
            }
            return .update(progress)
        default:
            return nil
        }
    }
}
