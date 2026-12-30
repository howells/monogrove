import Foundation
import Observation

enum WorkspacePhase: Equatable {
    case launching
    case onboarding
    case loading
    case ready
    case failed(String)
}

/// The window's tabs, in order.
enum WorkspacePane: CaseIterable {
    case projects, packages, prompt

    var title: String {
        switch self {
        case .projects: "Projects"
        case .packages: "Packages"
        case .prompt: "Prompt"
        }
    }
}

/// Where a link was followed from, to go back to.
struct ReturnPoint: Equatable {
    let pane: WorkspacePane
    let title: String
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
    var scannedAt: Date?
    var bootstrap: BootstrapResponse?
    var showsFailedChecks = false
}

/// State for the review-before-mutation workflow. A reviewed plan is not a
/// reusable command: the Go helper consumes it atomically on execution.
@MainActor
@Observable
final class UpdatePlanState {
    var plan: UpdatePlan?
    /// What was asked for but can't run, because its package manager isn't installed.
    var blocked: [UpdateTarget] = []
    var progress: UpdateProgress?
    var result: UpdateRun?
    /// The preview being prepared. An answer to any other is out of date.
    var planningID: UUID?
    var isExecuting = false
    var errorMessage: String?

    var isPlanning: Bool { planningID != nil }

    /// Whether the preview panel has anything to show.
    var hasContent: Bool {
        plan != nil || !blocked.isEmpty || result != nil || isPlanning || isExecuting || errorMessage != nil
    }

    func reset() {
        plan = nil
        blocked = []
        progress = nil
        result = nil
        planningID = nil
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
