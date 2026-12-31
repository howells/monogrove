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
    let update = UpdatePlanState()
    let prompt: PromptState
    let projects = ProjectsState()
    let packages = PackagesState()
    let confirmation: UpdateConfirmationState

    var presentedSheet: AppSheet?
    private(set) var pane = WorkspacePane.projects
    /// Where the last link was followed from. Choosing a tab forgets it.
    private(set) var returnPoint: ReturnPoint?
    var installCLIMessage: String?
    private(set) var dismissedGuidanceIDs: Set<String>

    // Views never read these, so they are not observed.
    @ObservationIgnored private let client: CoreClient?
    @ObservationIgnored private let guidanceDefaults: UserDefaults
    @ObservationIgnored private let progressEvents = ProgressEventCoalescer()
    @ObservationIgnored private var activeLoadRequestID: UUID?
    @ObservationIgnored private var loadGeneration: UInt64 = 0
    @ObservationIgnored private var watchedRoot: String?
    @ObservationIgnored private var watching: Task<Void, Never>?
    /// Whether anyone can see the window. A list nobody can see can wait.
    @ObservationIgnored var isInView: @MainActor () -> Bool = { NSApp.windows.contains { $0.occlusionState.contains(.visible) } }
    @ObservationIgnored private var announcementEpoch = 0
    @ObservationIgnored private var announcedKeys: Set<String> = []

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
        let sample = PreviewFixtures.workspace(starred: fixture != "projects-unstarred")
        workspace.bootstrap = BootstrapResponse(
            protocolVersion: 1, rootDir: sample.rootDir, needsSetup: false, suggestedRoots: [],
            helperVersion: "ui-test", installedViaHomebrew: false
        )
        workspace.snapshot = sample
        workspace.phase = .ready
        workspace.scannedAt = .now
        update.reset()

        switch fixture {
        case "onboarding":
            workspace.bootstrap = BootstrapResponse(
                protocolVersion: 1, rootDir: "", needsSetup: true, suggestedRoots: [sample.rootDir],
                helperVersion: "ui-test", installedViaHomebrew: false
            )
            workspace.snapshot = nil
            workspace.phase = .onboarding
        case "loading":
            workspace.snapshot = nil
            workspace.loadProgress = LoadProgress(done: 413, total: 827)
            workspace.phase = .loading
        case "rescanning":
            workspace.loadProgress = LoadProgress(done: 413, total: 827)
            workspace.phase = .loading
        case "couldnt-load":
            workspace.snapshot = nil
            workspace.phase = .failed("Monogrove’s helper is missing. Reinstall Monogrove to restore it.")
        case "projects", "projects-unstarred":
            choosePane(.projects)
        case "projects-ignored":
            workspace.snapshot = PreviewFixtures.unfinished(sample)
            projects.chosenScope = .all
            projects.search = "o"
            if let ignored = workspace.snapshot?.repositories.first(where: { $0.mark == .ignored }) {
                projects.open(ignored, starredPackages: sample.starredPackages)
            }
        case "projects-none":
            projects.search = "warehouse"
        case "banners":
            workspace.snapshot = PreviewFixtures.unfinished(sample)
            workspace.showsFailedChecks = true
            workspace.updateInfo = AppUpdateInfo(
                version: "1.2.0", releaseNotesHtml: "", downloadUrl: "https://monogrove.com", downloadSizeBytes: 1,
                publishedAt: "2026-12-02T00:00:00Z", minimumOsVersion: nil
            )
            if let unchecked = workspace.snapshot?.repositories.first(where: { $0.latestUnknown != nil }) {
                projects.open(unchecked, starredPackages: sample.starredPackages)
            }
        case "projects-open":
            if let first = sample.repositories.first { projects.open(first, starredPackages: sample.starredPackages) }
        case "prompt", "prompt-empty", "prompt-project", "prompt-several":
            let project = sample.repositories.first { $0.name == "market-stalls" }
            switch fixture {
            case "prompt":
                openPrompt(.update, strategy: .suggested, packages: ["@acme/schema"])
            case "prompt-project":
                openPrompt(
                    .update, strategy: .suggested, packages: ["minimist", "form-data", "jsonwebtoken", "@acme/schema", "next", "typescript"],
                    projects: Set([project?.path].compactMap { $0 }), from: ReturnPoint(pane: .projects, title: "market-stalls")
                )
            case "prompt-several":
                openPrompt(.update, strategy: .suggested, packages: ["@acme/schema", "next", "jsonwebtoken", "form-data", "minimist"])
                prompt.collapsed = ["High"]
            default:
                choosePane(.prompt)
            }
            prompt.receive(PreviewFixtures.prompt(for: promptRequest, in: sample), for: promptRequest)
        case "packages":
            choosePane(.packages)
        case "package-vulnerable":
            openPackage("minimist", from: ReturnPoint(pane: .projects, title: "market-stalls"))
        case "package-installed":
            choosePane(.packages)
            selectPackage("form-data")
        case "package-unchecked":
            workspace.snapshot = PreviewFixtures.unfinished(sample)
            choosePane(.packages)
            showPackages(.all)
            selectPackage("dotenv")
        case "packages-none":
            choosePane(.packages)
            packages.search = "warehouse"
        case "package-skipped":
            choosePane(.packages)
            showPackages(.skipped)
        case "package-starred", "plan", "blocked", "planning", "progress", "result", "failed", "error":
            choosePane(.packages)
            selectPackage("typescript")
            guard fixture != "package-starred" else {
                packages.collapsed = ["High"]
                break
            }
            packages.unticked = PreviewFixtures.unplannedProjects
            prepareUpdate(fixture)
        default:
            preconditionFailure("No fixture named \(fixture)")
        }
        return true
    }

    private func prepareUpdate(_ fixture: String) {
        let plan = PreviewFixtures.updatePlan
        switch fixture {
        case "plan":
            update.plan = plan
        case "blocked":
            update.plan = UpdatePlan(
                planId: plan.planId, package: plan.package, projectScope: nil, strategy: plan.strategy, count: 2, projects: Array(plan.projects.prefix(2))
            )
            update.blocked = [PreviewFixtures.blockedTarget]
        case "planning":
            update.planningID = UUID()
        case "progress":
            update.isExecuting = true
            update.plan = plan
            update.progress = UpdateProgress(package: plan.package, done: 1, total: 3, current: plan.projects[1], finished: plan.projects[0])
        case "result":
            update.result = PreviewFixtures.updateRun
        case "failed":
            update.result = PreviewFixtures.failedRun
        default:
            update.errorMessage = "package.json, the lockfile or package manager settings have uncommitted changes in \(plan.projects[0].path); commit or stash them first"
        }
    }
#endif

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
                await load()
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
        workspace.snapshot = nil
        update.reset()
        do {
            _ = try await client.setRoot(path)
            projects.close()
            packages.select(nil)
            prompt.forgetSelection()
            await load()
        } catch {
            setFailure(error)
        }
    }

    /// Opens the Prompt tab with these packages chosen, in the projects with these
    /// folders or in all of their own.
    func openPrompt(_ task: PromptTask, strategy: UpdateStrategy, packages: Set<String>, projects: Set<String>? = nil, from origin: ReturnPoint? = nil) {
        prompt.task = task
        prompt.strategy = strategy
        prompt.packages = packages
        prompt.namedProjects = projects ?? []
        prompt.exceptProjects = projects.map(foldersUsing(packages).subtracting) ?? []
        prompt.packageFilter = .all
        prompt.packageSearch = ""
        prompt.projectSearch = ""
        follow(to: .prompt, from: origin)
    }

    /// Every project with any version of the packages, whether or not it lists them.
    private func foldersUsing(_ packages: Set<String>) -> Set<String> {
        guard let snapshot = workspace.snapshot else { return [] }
        let listed = snapshot.packages.filter { packages.contains($0.name) }.flatMap(\.versionSpread).flatMap(\.projects)
        let exposed = (snapshot.findings ?? []).filter { packages.contains($0.package) }.flatMap(\.exposures).map(\.project)
        return folders(of: Set(listed + exposed))
    }

    private func folders(of projects: Set<String>) -> Set<String> {
        Set(repositories.filter { !projects.isDisjoint(with: $0.projects) }.map(\.path))
    }

    /// The prompt for what is ticked, in the projects the title bar shows. One opened
    /// from an ignored project still covers it.
    var promptRequest: PromptRequest {
        let shown = Set(workspace.snapshot?.repositories(in: projectScope).map(\.path) ?? [])
        return prompt.request(in: shown.union(prompt.namedProjects))
    }

    func writePrompt() async {
        let request = promptRequest
        guard prompt.writtenFor != request else {
            prompt.errorMessage = nil
            return
        }
        guard let client else { return }
        do {
            let written: WrittenPrompt = try await client.request(.writePrompt, params: request)
            // A later tick has its own request on the way.
            if promptRequest == request { prompt.receive(written, for: request) }
        } catch {
            if promptRequest == request, !Task.isCancelled { prompt.errorMessage = error.localizedDescription }
        }
    }

    /// Copies the text for what is ticked now, even if the last tick is still being
    /// written up. Reports whether it did.
    func copyPrompt() async -> Bool {
        await writePrompt()
        guard prompt.writtenFor == promptRequest, let text = prompt.written?.text, !text.isEmpty else { return false }
        copyToPasteboard(text)
        announceOnce(key: "prompt-copy-\(text.hashValue)", message: "Prompt copied.")
        return true
    }

    /// Skips a version in every project, or stops skipping it.
    func skip(_ release: ReleaseEvidence, _ isSkipped: Bool) async {
        guard let client else { return }
        do {
            let left: DeferReleaseResponse = try await client.request(.deferRelease, params: DeferReleaseParams(
                package: release.package, version: release.version, projects: release.projects ?? [], deferred: isSkipped
            ))
            discardRefresh()
            resetUpdate()
            workspace.snapshot?.repositories = left.repositories
            announceOnce(key: "skip-\(release.id)-\(isSkipped)", message: "\(isSkipped ? "Skipped" : "No longer skipping") \(release.package) \(release.version).")
        } catch { workspace.statusMessage = error.localizedDescription }
    }

    func setAdvisoryPermission(_ package: String, allowed: Bool) async {
        guard let client else { return }
        do {
            let _: EmptyParams = try await client.request(.setAdvisoryPermission, params: AdvisoryPermissionParams(package: package, allowed: allowed))
            await load()
        } catch { setFailure(error) }
    }

    /// Scans the projects folder. A newer scan cancels the one before it. What was
    /// on screen stays there until it finishes.
    func load(preservingFinalResult: Bool = false, force: Bool = false) async {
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
            let snapshot = try await client.load(requestID: requestID, force: force)
            guard generation == loadGeneration,
                  activeLoadRequestID == requestID else {
                return
            }
            show(snapshot)
            workspace.phase = .ready
            watch(snapshot.rootDir)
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

    private func show(_ snapshot: Snapshot) {
        if let before = workspace.snapshot { projects.hold(before) }
        workspace.snapshot = snapshot
        prompt.invalidate()
        workspace.statusMessage = nil
        workspace.scannedAt = .now
        if openRepository == nil { projects.close() }
        openFirstPackageIfNeeded()
    }

    // MARK: Following changes

    /// Keeps the list up to date while an agent, or anyone else, updates the projects.
    private func watch(_ root: String) {
        guard watchedRoot != root else { return }
        watching?.cancel()
        watchedRoot = root
        watching = Task { [weak self] in
            for await _ in ProjectsWatcher.changes(in: root) {
                let started = ContinuousClock.now
                while await self?.refresh() == false {
                    try? await Task.sleep(for: .seconds(1))
                    if Task.isCancelled { return }
                }
                // Reading a big folder is work, so rest for longer than it took.
                try? await Task.sleep(for: started.duration(to: .now) * 4)
            }
            guard !Task.isCancelled, let self else { return }
            workspace.statusMessage = "Monogrove can’t see changes in this folder. Rescan to update the list."
        }
    }

    /// Reads the projects again without interrupting anything. What is open stays open.
    /// Reports false when now isn't the time.
    private func refresh() async -> Bool {
        // A scan throws away the plan being reviewed or run.
        let isUpdating = update.plan != nil || update.isPlanning || update.isExecuting
        guard let client, workspace.phase == .ready, !isUpdating, isInView() else { return false }
        let requestID = UUID()
        loadGeneration &+= 1
        let generation = loadGeneration
        activeLoadRequestID = requestID
        defer { if activeLoadRequestID == requestID { activeLoadRequestID = nil } }
        do {
            let snapshot = try await client.load(requestID: requestID)
            guard generation == loadGeneration else { return false }
            show(snapshot)
        } catch is CancellationError {
            // A newer scan took over.
        } catch {
            guard generation == loadGeneration else { return false }
            workspace.statusMessage = "Couldn’t read the latest changes. Rescan to see them."
        }
        return true
    }

    /// Something was saved that a refresh already under way won't have.
    private func discardRefresh() {
        if workspace.phase == .ready { loadGeneration &+= 1 }
    }

    // MARK: Updating a package

    /// Works out what updating the ticked projects would run. Nothing changes yet.
    func previewUpdate() async {
        guard let page = packagePage else { return }
        await previewUpdate(page, in: tickedProjects(on: page))
    }

    /// Previews again for the projects that failed.
    func retry() async {
        guard let page = packagePage, let result = update.result, result.package == page.name else { return }
        await previewUpdate(page, in: Set(result.projects.filter { $0.success != true }.map(\.project)))
    }

    private func previewUpdate(_ page: PackagePage, in projects: Set<String>) async {
        guard let client, !projects.isEmpty, !update.isExecuting else { return }
        let strategy = strategy(for: page)
        let id = UUID()
        resetUpdate()
        update.planningID = id
        beginAnnouncementCycle()
        do {
            func ask(_ projects: Set<String>) async throws -> UpdatePlan {
                try await client.request(.dryRunUpdate, params: UpdateRequest(package: page.name, projects: projects.sorted(), strategy: strategy))
            }
            var plan: UpdatePlan? = try await ask(projects)
            let blocked = plan?.projects.filter { $0.missingPackageManager != nil } ?? []
            if !blocked.isEmpty {
                // A project's workspaces share its package manager.
                let ready = projects.subtracting(blocked.flatMap { target in repository(of: target.project)?.projects ?? [target.project] })
                plan = ready.isEmpty ? nil : try await ask(ready)
            }
            guard update.planningID == id else { return }
            update.planningID = nil
            update.plan = plan
            update.blocked = blocked
            announceOnce(key: "plan-ready", message: "Preview ready. \(TextFormat.count(projectCount(plan?.projects ?? []), "project")) can update.")
        } catch {
            guard update.planningID == id else { return }
            update.planningID = nil
            update.errorMessage = message(for: error)
            announceOnce(key: "plan-error", message: "Preview failed. \(error.localizedDescription)")
        }
    }

    /// The helper's own words are for its command line, where a preview is a dry run.
    private func message(for error: Error) -> String {
        switch (error as? ProtocolFailure)?.code {
        case "desktop/stale-plan", "desktop/review-required": "Something changed since this preview. Close it and preview the update again."
        default: error.localizedDescription
        }
    }

    /// Discards a preview or result. A run in progress keeps its panel.
    func resetUpdate() {
        if !update.isExecuting { update.reset() }
    }

    func repository(of project: String) -> Repository? {
        repositories.first { $0.projects.contains(project) }
    }

    /// How many projects these are in. One can have several workspaces.
    func projectCount(_ targets: [UpdateTarget]) -> Int {
        Set(targets.map { repository(of: $0.project)?.path ?? $0.project }).count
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
        announceOnce(key: "update-start", message: "Running \(TextFormat.count(plan.count, "reviewed update")).")
        update.isExecuting = true
        update.progress = nil
        let requestID = UUID()
        await progressEvents.beginUpdate(requestID: requestID)
        do {
            let result: UpdateRun = try await client.request(
                .runUpdate,
                params: UpdateRequest(planId: plan.planId, package: plan.package, projects: plan.selection ?? plan.projects.map(\.project), strategy: plan.strategy),
                requestID: requestID
            )
            update.result = result
            update.plan = nil
            announceOnce(
                key: "update-complete",
                message: "Update finished. \(result.updated) of \(TextFormat.count(result.count, "update")) applied."
            )
            await load(preservingFinalResult: true)
        } catch {
            if updateOutcomeIsUnknown(error) {
                invalidateAfterUnknownUpdateOutcome(error)
            } else {
                update.errorMessage = message(for: error)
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

    var suggestedRoots: [String] {
        workspace.bootstrap?.suggestedRoots ?? []
    }

    var installedViaHomebrew: Bool {
        workspace.bootstrap?.installedViaHomebrew == true
    }

    func choosePane(_ pane: WorkspacePane) {
        follow(to: pane, from: nil)
    }

    func goBack() {
        guard let returnPoint else { return }
        choosePane(returnPoint.pane)
    }

    private func follow(to pane: WorkspacePane, from origin: ReturnPoint?) {
        self.pane = pane
        returnPoint = origin
        if pane == .packages { openFirstPackageIfNeeded() }
    }

    // MARK: Projects

    var projectScope: ProjectScope {
        projects.chosenScope ?? (repositories.contains { $0.mark == .starred } ? .starred : .all)
    }

    private var repositories: [Repository] { workspace.snapshot?.repositories ?? [] }

    var openRepository: Repository? {
        repositories.first { $0.path == projects.selectedPath }
    }

    /// Which projects every tab counts and lists.
    func chooseScope(_ scope: ProjectScope) {
        projects.chosenScope = scope
        resetUpdate()
        openFirstPackageIfNeeded()
    }

    /// Stars or ignores a project, or does neither when `mark` is nil.
    func mark(_ repository: Repository, as mark: ProjectMark?) async {
        // The first star would otherwise swap the list for one with a single row.
        projects.chosenScope = projectScope
        await save(.markProject, MarkProjectParams(path: repository.path, mark: mark?.rawValue ?? "")) { snapshot in
            guard let index = snapshot.repositories.firstIndex(where: { $0.path == repository.path }) else { return }
            snapshot.repositories[index].mark = mark
        }
    }

    func star(package: String, _ starred: Bool) async {
        await save(.starPackage, StarPackageParams(package: package, starred: starred)) { snapshot in
            snapshot.starredPackages.removeAll { $0 == package }
            if starred { snapshot.starredPackages = (snapshot.starredPackages + [package]).sorted() }
        }
    }

    /// Shows a choice straight away, and takes it back if it can't be saved.
    private func save(_ method: DesktopMethod, _ params: some Encodable & Sendable, change: (inout Snapshot) -> Void) async {
        let before = (workspace.snapshot?.repositories, workspace.snapshot?.starredPackages)
        if var snapshot = workspace.snapshot {
            change(&snapshot)
            workspace.snapshot = snapshot
        }
        guard let client else { return }
        discardRefresh()
        defer { discardRefresh() }
        do {
            let _: EmptyParams = try await client.request(method, params: params)
        } catch {
            if let repositories = before.0, let starred = before.1 {
                workspace.snapshot?.repositories = repositories
                workspace.snapshot?.starredPackages = starred
            }
            workspace.statusMessage = error.localizedDescription
        }
    }

    // MARK: Packages

    var packageOverview: PackageOverview? {
        workspace.snapshot.map {
            PackageOverview(snapshot: $0, scope: projectScope, filter: packages.filter, query: packages.search, guidance: Set($0.packages.filter { !guidance(for: $0).shown.isEmpty }.map(\.name)))
        }
    }

    var packagePage: PackagePage? {
        guard let name = packages.selected, let snapshot = workspace.snapshot else { return nil }
        return PackagePage(name, snapshot: snapshot, scope: projectScope, isReplaceable: !guidance(for: name).shown.isEmpty)
    }

    /// The version chosen for the package, or the suggested one.
    func strategy(for page: PackagePage) -> UpdateStrategy {
        if let chosen = packages.chosenStrategy, page.strategies.contains(chosen) { return chosen }
        return page.strategies.first ?? .latest
    }

    func tickedProjects(on page: PackagePage) -> Set<String> {
        page.eligible(for: strategy(for: page)).subtracting(packages.unticked)
    }

    func selectPackage(_ name: String) {
        guard packages.selected != name else { return }
        packages.select(name)
        resetUpdate()
        // Opened from somewhere else, it can be in a closed group.
        if !packages.collapsed.isEmpty, let group = packageOverview?.sections.first(where: { $0.rows.contains { $0.name == name } })?.title {
            packages.collapsed.remove(group)
        }
    }

    func showPackages(_ filter: PackageFilter) {
        packages.filter = filter
        packages.search = ""
        if let first = packageOverview?.names.first { selectPackage(first) }
    }

    func chooseStrategy(_ strategy: UpdateStrategy) {
        packages.chosenStrategy = strategy
        packages.unticked = []
        resetUpdate()
    }

    func toggleProjects(_ projects: [String]) {
        packages.toggle(projects)
        resetUpdate()
    }

    func openPackage(_ name: String, from origin: ReturnPoint) {
        packages.filter = .behind
        packages.search = ""
        selectPackage(name)
        follow(to: .packages, from: origin)
    }

    func writePackagePrompt(_ page: PackagePage) {
        openPrompt(
            page.strategies.isEmpty ? .investigate : .update, strategy: strategy(for: page), packages: [page.name],
            projects: folders(of: tickedProjects(on: page)), from: ReturnPoint(pane: .packages, title: page.name)
        )
    }

    private func openFirstPackageIfNeeded() {
        guard packagePage == nil else { return }
        packages.select(packageOverview?.names.first)
    }

    func guidance(for name: String) -> (shown: [DependencyGuidance], hidden: [DependencyGuidance]) {
        workspace.snapshot?.packages.first { $0.name == name }.map(guidance) ?? ([], [])
    }

    private func guidance(for package: PackageSpread) -> (shown: [DependencyGuidance], hidden: [DependencyGuidance]) {
        let notes = package.guidance ?? []
        return (notes.filter { !dismissedGuidanceIDs.contains($0.id) }, notes.filter { dismissedGuidanceIDs.contains($0.id) })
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
        update.errorMessage = "Update outcome unknown. Rescan your projects and check them before changing anything else."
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
