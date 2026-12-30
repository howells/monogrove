import AppKit
import Foundation
import Observation

enum AppSheet: Identifiable {
    case confirm(UpdatePlan)

    var id: String {
        switch self {
        case .confirm(let plan): "confirm-\(plan.planId)"
        }
    }
}

/// Handles user actions and owns the state the views show. File, network and
/// helper work runs in `CoreClient` and the progress actor, off the main actor.
@MainActor
@Observable
final class AppCoordinator {
    let workspace = WorkspaceState()
    let selection = SelectionState()
    let update = UpdatePlanState()
    let prompt: PromptState
    let confirmation: UpdateConfirmationState

    var presentedSheet: AppSheet?
    var isProjectPickerPresented = false
    /// `nil` follows the data: Review opens whenever an installed graph exists.
    var chosenPane: WorkspacePane?
    /// The review queue item shown in the detail column; `nil` selects the first.
    var reviewSelectionID: String?
    var installCLIMessage: String?
    private(set) var dismissedGuidanceIDs: Set<String>

    // Views never read these, so they are not observed.
    @ObservationIgnored private let client: CoreClient?
    @ObservationIgnored private let guidanceDefaults: UserDefaults
    @ObservationIgnored private let progressEvents = ProgressEventCoalescer()
    @ObservationIgnored private var activeLoadRequestID: UUID?
    @ObservationIgnored private var loadGeneration: UInt64 = 0
    @ObservationIgnored private var announcementEpoch = 0
    @ObservationIgnored private var announcedKeys: Set<String> = []
#if DEBUG
    @ObservationIgnored private var usesUITestFixture = false
#endif

    init(
        client: CoreClient? = try? CoreClient.production(),
        confirmation: UpdateConfirmationState = UpdateConfirmationState(),
        guidanceDefaults: UserDefaults = .standard
    ) {
        self.client = client
        self.confirmation = confirmation
        self.guidanceDefaults = guidanceDefaults
        prompt = PromptState(defaults: guidanceDefaults)
        dismissedGuidanceIDs = Set(guidanceDefaults.stringArray(forKey: Self.guidanceDismissalsKey) ?? [])
    }

#if DEBUG
    /// Puts the app in a fixed state for UI tests. Not compiled into Release
    /// builds.
    @discardableResult
    func prepareUITestFixtureIfRequested(
        environment: [String: String] = ProcessInfo.processInfo.environment
    ) -> Bool {
        guard let fixture = environment["MONOGROVE_UI_FIXTURE"], !fixture.isEmpty else {
            return false
        }
        usesUITestFixture = true

        // Tests that click and type use the small workspace. Screenshot and
        // performance tests use the full-size one.
        let fixtureWorkspace = environment["MONOGROVE_UI_INTERACTION_FIXTURE"] == "1"
            ? PreviewFixtures.interactionWorkspace
            : PreviewFixtures.workspace

        workspace.bootstrap = BootstrapResponse(
            protocolVersion: 1,
            rootDir: fixtureWorkspace.rootDir,
            needsSetup: false,
            suggestedRoots: [],
            helperVersion: "ui-test",
            installedViaHomebrew: false
        )
        workspace.snapshot = fixtureWorkspace
        workspace.phase = .ready
        workspace.statusMessage = "2 packages not checked"
        selection.showOnlyOutdated = true
        _ = selection.selectInitialPackage(from: fixtureWorkspace.packages)
        resetUsageSelectionForCurrentPackage()
        update.reset()

        let fixturePlan = PreviewFixtures.updatePlan(for: fixtureWorkspace)
        switch fixture {
        case "onboarding":
            workspace.bootstrap = BootstrapResponse(
                protocolVersion: 1,
                rootDir: "",
                needsSetup: true,
                suggestedRoots: [fixtureWorkspace.rootDir],
                helperVersion: "ui-test",
                installedViaHomebrew: false
            )
            workspace.snapshot = nil
            workspace.statusMessage = nil
            workspace.phase = .onboarding
        case "loading":
            workspace.snapshot = nil
            workspace.statusMessage = nil
            workspace.loadProgress = LoadProgress(done: 413, total: 827)
            workspace.phase = .loading
        case "review":
            workspace.snapshot = PreviewFixtures.reviewWorkspace
            reviewSelectionID = environment["MONOGROVE_UI_REVIEW_ITEM"]
        case "prompt", "prompt-empty":
            workspace.snapshot = PreviewFixtures.reviewWorkspace
            chosenPane = .prompt
            let isEmpty = fixture == "prompt-empty"
            prompt.packages = isEmpty ? [] : PreviewFixtures.promptPackages
            prompt.receive(isEmpty ? PreviewFixtures.emptyPrompt : PreviewFixtures.prompt, for: prompt.request)
        case "plan":
            update.strategy = .latest
            update.plan = fixturePlan
        case "progress":
            update.isExecuting = true
            update.progress = UpdateProgress(
                package: fixturePlan.package,
                done: 1,
                total: 2,
                current: fixturePlan.projects[1],
                finished: fixturePlan.projects.first
            )
        case "result":
            update.result = UpdateRun(
                package: fixturePlan.package,
                count: 2,
                updated: 1,
                projects: [
                    fixtureTarget(from: fixturePlan.projects[0], success: true),
                    fixtureTarget(
                        from: fixturePlan.projects[1],
                        success: false,
                        error: "pnpm was not found",
                        missingPackageManager: "pnpm",
                        outputOmitted: true
                    )
                ]
            )
        case "error":
            update.errorMessage = "This plan is out of date. Run a new dry run."
        default:
            break
        }
        return true
    }

    private func fixtureTarget(
        from target: UpdateTarget,
        success: Bool,
        error: String? = nil,
        missingPackageManager: String? = nil,
        outputOmitted: Bool? = nil
    ) -> UpdateTarget {
        UpdateTarget(
            package: target.package,
            project: target.project,
            path: target.path,
            packageManager: target.packageManager,
            kind: target.kind,
            registryName: target.registryName,
            oldVersion: target.oldVersion,
            newVersion: target.newVersion,
            severity: target.severity,
            command: target.command,
            catalogFile: target.catalogFile,
            catalogName: target.catalogName,
            success: success,
            error: error,
            output: success ? "updated dependency" : nil,
            missingPackageManager: missingPackageManager,
            outputTruncated: nil,
            outputOmitted: outputOmitted,
            mutationApplied: success,
            outcomeUnknown: nil
        )
    }
#endif

    /// Applies the project selection and refreshes its filtered snapshot.
    /// Interaction fixtures keep their deterministic in-memory snapshot; a
    /// UI test must never accidentally turn a picker commit into a real scan
    /// of the developer or CI machine.
    func applyProjectSelection() async {
#if DEBUG
        if usesUITestFixture {
            workspace.snapshot?.projectFilter = Array(selection.selectedProjectNames).sorted()
            return
        }
#endif
        await load()
    }

    /// Bootstraps the helper, chooses onboarding or workspace presentation,
    /// and installs the event route before issuing requests.
    func launch() async {
        guard let client else {
            workspace.phase = .failed("Monogrove’s helper is missing. Reinstall Monogrove to restore it.")
            return
        }
        await client.setEventHandler { [weak self] event in
            guard let self,
                  let progress = await self.progressEvents.publishable(event) else {
                return
            }
            await self.publish(progress)
        }
        do {
            let bootstrap = try await client.bootstrap()
            workspace.bootstrap = bootstrap
            Task { [weak self] in
                await self?.checkForUpdates()
            }
            if bootstrap.needsSetup {
                workspace.phase = .onboarding
            } else {
                await load(projectFilter: [])
            }
        } catch {
            setFailure(error)
        }
    }

    func chooseRoot() async {
        let panel = NSOpenPanel()
        panel.title = "Choose projects folder"
        panel.prompt = "Choose"
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.canCreateDirectories = false
        guard panel.runModal() == .OK, let url = panel.url else { return }
        await setRoot(url.path(percentEncoded: false))
    }

    func setRoot(_ path: String) async {
        guard let client else { return }
        await supersedeActiveLoad(using: client)
        workspace.phase = .loading
        update.reset()
        do {
            _ = try await client.setRoot(path)
            selection.selectedProjectNames.removeAll()
            prompt.forgetSelection()
            await load(projectFilter: [])
        } catch {
            setFailure(error)
        }
    }

    /// Opens the Prompt tab with one package chosen, in the given projects or in
    /// all of its own.
    func openPrompt(_ task: PromptTask, strategy: UpdateStrategy, package: String, projects: Set<String>? = nil) {
        prompt.task = task
        prompt.strategy = strategy
        prompt.packages = [package]
        prompt.exceptProjects = projects.map(projectsUsing(package).subtracting) ?? []
        prompt.packageSearch = ""
        prompt.projectSearch = ""
        chosenPane = .prompt
    }

    /// Every project with any version of a package, whether or not it lists it.
    private func projectsUsing(_ package: String) -> Set<String> {
        guard let snapshot = workspace.snapshot else { return [] }
        let listed = snapshot.packages.filter { $0.name == package }.flatMap(\.versionSpread).flatMap(\.projects)
        let exposed = (snapshot.findings ?? []).filter { $0.package == package }.flatMap(\.exposures).map(\.project)
        return Set(listed + exposed)
    }

    func writePrompt() async {
        let request = prompt.request
        guard prompt.writtenFor != request else {
            prompt.errorMessage = nil
            return
        }
        guard let client else { return }
        do {
            let written: WrittenPrompt = try await client.request(.writePrompt, params: request)
            // A later tick has its own request on the way.
            if prompt.request == request { prompt.receive(written, for: request) }
        } catch {
            if prompt.request == request, !Task.isCancelled { prompt.errorMessage = error.localizedDescription }
        }
    }

    /// Copies the text for what is ticked now, even if the last tick is still being
    /// written up. Reports whether it did.
    func copyPrompt() async -> Bool {
        await writePrompt()
        guard prompt.writtenFor == prompt.request, let text = prompt.written?.text, !text.isEmpty else { return false }
        copyToPasteboard(text)
        announceOnce(key: "prompt-copy-\(text.hashValue)", message: "Prompt copied.")
        return true
    }

    /// Packages with a security fix that could go in a prompt.
    var fixablePackages: [String] {
        Set((workspace.snapshot?.findings ?? []).filter { !$0.fixedIn.isEmpty }.map(\.package)).sorted()
    }

    func deferRelease(_ release: ReleaseEvidence, projects: [String], deferred: Bool) async {
        guard let client else { return }
        do {
            let _: EmptyParams = try await client.request(.deferRelease, params: DeferReleaseParams(package: release.package, version: release.version, projects: projects, deferred: deferred))
            await load()
        } catch { workspace.statusMessage = error.localizedDescription }
    }

    func setAdvisoryPermission(_ package: String, allowed: Bool) async {
        guard let client else { return }
        do {
            let _: EmptyParams = try await client.request(.setAdvisoryPermission, params: AdvisoryPermissionParams(package: package, allowed: allowed))
            await load()
        } catch { setFailure(error) }
    }

    /// Loads a workspace snapshot. A newer load cancels the one before it.
    func load(projectFilter: [String]? = nil, preservingFinalResult: Bool = false, force: Bool = false) async {
        guard let client else { return }
        let requestID = UUID()
        loadGeneration &+= 1
        let generation = loadGeneration
        if let previousRequestID = activeLoadRequestID {
            await client.cancelLoad(requestID: previousRequestID)
        }
        activeLoadRequestID = requestID
        await progressEvents.beginLoad(requestID: requestID)
        beginAnnouncementCycle()
        announceOnce(key: "load-start", message: "Scanning projects.")
        workspace.phase = .loading
        workspace.loadProgress = nil
        let preservedResult = preservingFinalResult ? update.result : nil
        update.reset()
        update.result = preservedResult
        do {
            let filter = projectFilter ?? Array(selection.selectedProjectNames).sorted()
            let snapshot = try await client.load(
                projectFilter: filter,
                requestID: requestID, force: force
            )
            guard generation == loadGeneration,
                  activeLoadRequestID == requestID else {
                return
            }
            workspace.snapshot = snapshot
            prompt.invalidate()
            selection.selectedProjectNames = Set(snapshot.projectFilter)
            _ = selection.selectInitialPackage(from: snapshot.packages)
            resetUsageSelectionForCurrentPackage()
            workspace.phase = .ready
            workspace.statusMessage = "Scanned \(ReviewFormat.count(snapshot.stats.totalProjects, "project"))"
            announceOnce(
                key: "load-complete",
                message: "Scan complete. \(snapshot.stats.totalProjects) projects and \(snapshot.stats.uniqueDependencies) packages."
            )
        } catch is CancellationError {
            if activeLoadRequestID == requestID {
                activeLoadRequestID = nil
            }
            await progressEvents.finishLoad(requestID: requestID)
            return
        } catch {
            guard generation == loadGeneration,
                  activeLoadRequestID == requestID else {
                return
            }
            setFailure(error)
        }
        if activeLoadRequestID == requestID {
            activeLoadRequestID = nil
        }
        await progressEvents.finishLoad(requestID: requestID)
    }

    func planSecurityFix(_ package: String, version: String, projects: [String]) async {
        guard let client else { return }
        update.strategy = .security
        update.isPlanning = true
        update.errorMessage = nil
        do {
            let plan: UpdatePlan = try await client.request(.dryRunUpdate, params: UpdateRequest(planId: nil, package: package, version: version, projects: projects, strategy: .security))
            update.plan = plan
        } catch { update.errorMessage = error.localizedDescription }
        update.isPlanning = false
    }

    func planSelectedPackage(strategy: UpdateStrategy) async {
        guard let client,
              let package = selectedPackage else { return }
        update.strategy = strategy
        update.isPlanning = true
        update.errorMessage = nil
        do {
            let request = UpdateRequest(
                planId: nil,
                package: package.name,
                projects: Array(selection.selectedUsageProjectNames).sorted(),
                strategy: strategy
            )
            let plan: UpdatePlan = try await client.request(.dryRunUpdate, params: request)
            update.plan = plan
            announceOnce(key: "plan-ready", message: "Dry run ready with \(ReviewFormat.count(plan.count, "update")).")
        } catch {
            update.errorMessage = error.localizedDescription
            announceOnce(key: "plan-error", message: "Dry run failed. \(error.localizedDescription)")
        }
        update.isPlanning = false
    }

    func planSelectedProjects(strategy: UpdateStrategy) async {
        guard let client, !selection.selectedProjectNames.isEmpty else { return }
        update.strategy = strategy
        beginAnnouncementCycle()
        announceOnce(key: "bulk-plan-start", message: "Preparing the project update dry run.")
        update.isPlanning = true
        update.errorMessage = nil
        do {
            let request = ProjectUpdateRequest(
                planId: nil,
                projects: Array(selection.selectedProjectNames).sorted(),
                strategy: strategy
            )
            update.plan = try await client.request(.dryRunProjectUpdateAll, params: request)
            announceOnce(
                key: "bulk-plan-ready",
                message: "Dry run ready with \(ReviewFormat.count(update.plan?.count ?? 0, "update"))."
            )
        } catch {
            update.errorMessage = error.localizedDescription
            announceOnce(
                key: "bulk-plan-error",
                message: "Dry run failed. \(error.localizedDescription)"
            )
        }
        update.isPlanning = false
    }

    func changeUpdateStrategy(_ strategy: UpdateStrategy) async {
        guard update.strategy != strategy else { return }
        update.strategy = strategy
        guard let plan = update.plan else { return }
        if let scope = plan.projectScope, !scope.isEmpty {
            await planSelectedProjects(strategy: strategy)
        } else {
            await planSelectedPackage(strategy: strategy)
        }
    }

    /// A plan that touches two or more projects asks before it runs.
    var runNeedsConfirmation: Bool {
        guard let plan = update.plan else { return false }
        return Set(plan.impactedProjects ?? plan.projects.map(\.project)).count >= 2
    }

    func requestRun() {
        guard let plan = update.plan else { return }
        guard runNeedsConfirmation else {
            Task { await runReviewedPlan() }
            return
        }
        confirmation.start()
        presentedSheet = .confirm(plan)
    }

    func dismissConfirmation() {
        confirmation.cancel()
        presentedSheet = nil
    }

    func runConfirmedPlan() async {
        guard confirmation.isReady,
              update.plan != nil else { return }
        presentedSheet = nil
        confirmation.cancel()
        await runReviewedPlan()
    }

    /// Executes only the helper-issued plan currently visible to the user.
    /// The helper atomically consumes that plan, so retrying requires a new dry
    /// run rather than replaying a possibly completed filesystem mutation.
    private func runReviewedPlan() async {
        guard let client,
              let plan = update.plan else { return }
        beginAnnouncementCycle()
        announceOnce(key: "update-start", message: "Running \(ReviewFormat.count(plan.count, "reviewed update")).")
        update.isExecuting = true
        update.progress = nil
        let requestID = UUID()
        await progressEvents.beginUpdate(requestID: requestID)
        do {
            let result: UpdateRun
            if let scope = plan.projectScope, !scope.isEmpty {
                result = try await client.request(
                    .runProjectUpdateAll,
                    params: ProjectUpdateRequest(planId: plan.planId, projects: scope, strategy: plan.strategy),
                    requestID: requestID
                )
            } else {
                result = try await client.request(
                    .runUpdate,
                    params: UpdateRequest(planId: plan.planId, package: plan.package, projects: plan.selection ?? plan.projects.map(\.project), strategy: plan.strategy),
                    requestID: requestID
                )
            }
            update.result = result
            update.plan = nil
            workspace.statusMessage = "\(result.updated) of \(ReviewFormat.count(result.count, "update")) applied"
            announceOnce(
                key: "update-complete",
                message: "Update finished. \(result.updated) of \(ReviewFormat.count(result.count, "update")) applied."
            )
            await load(preservingFinalResult: true)
        } catch {
            if updateOutcomeIsUnknown(error) {
                invalidateAfterUnknownUpdateOutcome(error)
            } else {
                update.errorMessage = error.localizedDescription
                announceOnce(key: "update-error", message: "Update failed. \(error.localizedDescription)")
            }
        }
        await progressEvents.finishUpdate(requestID: requestID)
        update.isExecuting = false
    }

    func checkForUpdates() async {
        guard let client else { return }
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0.3.0"
        let os = ProcessInfo.processInfo.operatingSystemVersion
        do {
            workspace.updateInfo = try await client.checkForUpdate(
                currentVersion: version,
                currentOS: "\(os.majorVersion).\(os.minorVersion).\(os.patchVersion)"
            )
            if workspace.updateInfo == nil {
                workspace.statusMessage = "Monogrove is up to date"
            }
        } catch {
            workspace.statusMessage = "Could not check for updates: \(error.localizedDescription)"
        }
    }

    func installCLI() async {
        guard let client else { return }
        do {
            _ = try await client.installCLI()
            installCLIMessage = "The monogrove command line tool is installed."
        } catch {
            installCLIMessage = error.localizedDescription
        }
    }

    func copyToPasteboard(_ string: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(string, forType: .string)
    }

    func openApprovedURL(_ raw: String, advisory: Bool = false) {
        guard let url = URL(string: raw),
              advisory ? URLSafety.isSafeAdvisory(url) : URLSafety.isSafeHTTPS(url) else {
            workspace.statusMessage = "The link was blocked because it was not a safe HTTPS URL."
            return
        }
        NSWorkspace.shared.open(url)
    }

    var selectedPackage: PackageSpread? {
        workspace.snapshot?.packages.first { $0.id == selection.selectedPackageID }
    }

    var filteredPackages: [PackageSpread] {
        guard let packages = workspace.snapshot?.packages else { return [] }
        let query = selection.packageSearch.trimmingCharacters(in: .whitespacesAndNewlines)
        return packages.filter { package in
            (!selection.showOnlyOutdated || package.worstSeverity.isOutdated)
                && (selection.severityFilter == nil || package.worstSeverity == selection.severityFilter)
                && (query.isEmpty || package.name.localizedStandardContains(query))
        }
    }

    var selectedPackageProjectUsages: [PackageProjectUsage] {
        guard let package = selectedPackage else { return [] }
        return package.versionSpread
            .flatMap { usage in
                usage.projects.map {
                    PackageProjectUsage(
                        projectName: $0,
                        version: usage.version,
                        source: usage.source,
                        severity: usage.severity,
                        advisoryTone: usage.severity == .critical
                            ? package.advisoryTone(projects: [$0]) : nil
                    )
                }
            }
            .sorted {
                if $0.severity != $1.severity {
                    return $0.severity > $1.severity
                }
                return $0.projectName.localizedStandardCompare($1.projectName) == .orderedAscending
            }
    }

    var suggestedRoots: [String] {
        workspace.bootstrap?.suggestedRoots ?? []
    }

    var installedViaHomebrew: Bool {
        workspace.bootstrap?.installedViaHomebrew == true
    }

    func selectPackage(_ packageID: String?) {
        guard selection.selectedPackageID != packageID else { return }
        selection.selectedPackageID = packageID
        update.reset()
        resetUsageSelectionForCurrentPackage()
    }

    func setPackageSearch(_ value: String) {
        guard selection.packageSearch != value else { return }
        selection.packageSearch = value
        invalidateForPackageFilterChange()
    }

    func setSeverityFilter(_ severity: Severity?) {
        guard selection.severityFilter != severity else { return }
        selection.severityFilter = severity
        invalidateForPackageFilterChange()
    }

    func setShowOnlyOutdated(_ value: Bool) {
        guard selection.showOnlyOutdated != value else { return }
        selection.showOnlyOutdated = value
        invalidateForPackageFilterChange()
    }

    func setUsageSelection(_ names: Set<String>, anchor: Int?) {
        let eligible = Set(selectedPackageProjectUsages.filter(\.isEligible).map(\.projectName))
        let sanitized = names.intersection(eligible)
        guard sanitized != selection.selectedUsageProjectNames
                || anchor != selection.usageSelectionAnchor else { return }
        selection.selectedUsageProjectNames = sanitized
        selection.usageSelectionAnchor = anchor
        update.reset()
    }

    func clearUpdateSummary() {
        update.reset()
    }

    func resetReviewedPlan() {
        update.reset()
    }

    var isReviewAvailable: Bool {
        workspace.snapshot?.graph != nil
    }

    var pane: WorkspacePane {
        let pane = chosenPane ?? .review
        return pane == .review && !isReviewAvailable ? .packages : pane
    }

    func showReview(selecting id: String? = nil) {
        if let id { reviewSelectionID = id }
        chosenPane = .review
    }

    func visibleGuidance(for package: PackageSpread) -> [DependencyGuidance] {
        (package.guidance ?? []).filter { !dismissedGuidanceIDs.contains($0.id) }
    }

    func dismissGuidance(_ id: String) {
        dismissedGuidanceIDs.insert(id)
        guidanceDefaults.set(Array(dismissedGuidanceIDs).sorted(), forKey: Self.guidanceDismissalsKey)
    }

    func restoreGuidance(_ id: String) {
        dismissedGuidanceIDs.remove(id)
        guidanceDefaults.set(Array(dismissedGuidanceIDs).sorted(), forKey: Self.guidanceDismissalsKey)
    }

    func copyHomebrewUpdateCommand() {
        copyToPasteboard("brew upgrade --cask monogrove")
        workspace.statusMessage = "Copied brew upgrade --cask monogrove"
        announceOnce(key: "brew-copy", message: "Homebrew update command copied.")
    }

    func invalidateAfterUnknownUpdateOutcome(_ error: Error) {
        workspace.snapshot = nil
        update.plan = nil
        update.result = nil
        update.progress = nil
        update.errorMessage = "Update outcome unknown. Rescan your projects and run a new dry run before making further changes."
        workspace.phase = .failed(update.errorMessage ?? error.localizedDescription)
        announceOnce(key: "unknown-outcome", message: update.errorMessage ?? "Update outcome unknown.")
    }

    private func publish(_ progress: PublishedProgress) {
        switch progress {
        case .load(let load):
            workspace.loadProgress = load
            announceProgressMilestone(prefix: "load", done: load.done, total: load.total)
        case .update(let run):
            update.progress = run
            announceProgressMilestone(prefix: "update", done: run.done, total: run.total)
        }
    }

    private func supersedeActiveLoad(using client: CoreClient) async {
        loadGeneration &+= 1
        guard let requestID = activeLoadRequestID else { return }
        activeLoadRequestID = nil
        await client.cancelLoad(requestID: requestID)
        await progressEvents.finishLoad(requestID: requestID)
    }

    private func setFailure(_ error: Error) {
        workspace.phase = .failed(error.localizedDescription)
        announceOnce(key: "failure", message: "Monogrove could not load. \(error.localizedDescription)")
    }

    private func invalidateForPackageFilterChange() {
        update.reset()
        let visible = filteredPackages
        if selection.selectInitialPackage(from: visible) {
            resetUsageSelectionForCurrentPackage()
        }
    }

    private func resetUsageSelectionForCurrentPackage() {
        let eligible = Set(selectedPackageProjectUsages.filter(\.isEligible).map(\.projectName))
        selection.resetUsageSelection(to: eligible)
    }

    private func beginAnnouncementCycle() {
        announcementEpoch += 1
        announcedKeys.removeAll(keepingCapacity: true)
    }

    private func announceProgressMilestone(prefix: String, done: Int, total: Int) {
        guard total > 0 else { return }
        let percentage = min(100, max(0, Int((Double(done) / Double(total) * 100).rounded(.down))))
        let milestone = percentage == 100 ? 100 : (percentage / 25) * 25
        guard milestone > 0 else { return }
        announceOnce(
            key: "\(prefix)-\(milestone)",
            message: "\(prefix == "load" ? "Scan" : "Update") \(milestone)% complete."
        )
    }

    private func announceOnce(key: String, message: String) {
        let scopedKey = "\(announcementEpoch):\(key)"
        guard announcedKeys.insert(scopedKey).inserted else { return }
        NSAccessibility.post(
            element: NSApp as Any,
            notification: .announcementRequested,
            userInfo: [
                .announcement: message,
                .priority: NSAccessibilityPriorityLevel.medium.rawValue
            ]
        )
    }

    private func updateOutcomeIsUnknown(_ error: Error) -> Bool {
        if let failure = error as? ProtocolFailure {
            return failure.code == "desktop/outcome-unknown"
        }
        guard let clientError = error as? CoreClientError else { return false }
        switch clientError {
        case .helperExited, .invalidFrame, .frameTooLarge, .notRunning, .writeFailed:
            return true
        default:
            return false
        }
    }

    private static let guidanceDismissalsKey = "monogrove.native.dismissed-guidance.v1"
}
