import AppKit
import Foundation
import Observation

/// Small clock seam that makes the destructive confirmation state machine
/// deterministic in tests instead of waiting for wall-clock time.
protocol CountdownClock: Sendable {
    func sleep(for duration: Duration) async throws
}

struct ContinuousCountdownClock: CountdownClock {
    func sleep(for duration: Duration) async throws {
        try await ContinuousClock().sleep(for: duration)
    }
}

/// Requires two independent conditions before a mutation can start: explicit
/// acknowledgement and elapsed time. Keeping this rule outside the view means
/// neither keyboard shortcuts nor future UI changes can bypass it.
@MainActor
@Observable
final class UpdateConfirmationState {
    var acknowledged = false {
        didSet { announceReadinessIfNeeded() }
    }
    private(set) var secondsRemaining: Int
    private(set) var hasElapsed = false {
        didSet { announceReadinessIfNeeded() }
    }

    @ObservationIgnored private let initialSeconds: Int
    @ObservationIgnored private let clock: any CountdownClock
    @ObservationIgnored private let announce: (String) -> Void
    @ObservationIgnored private var countdownTask: Task<Void, Never>?
    @ObservationIgnored private var announcedReady = false

    init(
        seconds: Int = 3,
        clock: any CountdownClock = ContinuousCountdownClock(),
        announce: @escaping (String) -> Void = { message in
            NSAccessibility.post(
                element: NSApp as Any,
                notification: .announcementRequested,
                userInfo: [
                    .announcement: message,
                    .priority: NSAccessibilityPriorityLevel.high.rawValue
                ]
            )
        }
    ) {
        initialSeconds = max(seconds, 0)
        secondsRemaining = max(seconds, 0)
        hasElapsed = seconds <= 0
        self.clock = clock
        self.announce = announce
    }

    var isReady: Bool {
        acknowledged && hasElapsed
    }

    func start() {
        countdownTask?.cancel()
        announcedReady = false
        acknowledged = false
        secondsRemaining = initialSeconds
        hasElapsed = initialSeconds == 0
        guard initialSeconds > 0 else { return }

        countdownTask = Task { [weak self, clock] in
            guard let self else { return }
            for remaining in stride(from: initialSeconds - 1, through: 0, by: -1) {
                do {
                    try await clock.sleep(for: .seconds(1))
                } catch {
                    return
                }
                guard !Task.isCancelled else { return }
                secondsRemaining = remaining
            }
            hasElapsed = true
        }
    }

    func cancel() {
        countdownTask?.cancel()
        countdownTask = nil
    }

    private func announceReadinessIfNeeded() {
        guard isReady, !announcedReady else { return }
        announcedReady = true
        announce("Update is ready to run.")
    }
}
