import SwiftUI

/// Shows the view for the app's current phase. It also owns the title bar, sheets
/// and alerts that every phase shares.
struct RootView: View {
    @Environment(MonogroveTheme.self) private var theme
    let coordinator: AppCoordinator

    var body: some View {
        VStack(spacing: 0) {
            TitlebarView(coordinator: coordinator)
                .frame(minHeight: MonogroveMetrics.Workspace.titlebarHeight)
                .background(theme.secondarySurface)
                .overlay(alignment: .bottom) {
                    Rectangle()
                        .fill(theme.line)
                        .frame(height: 1)
                }
            content
        }
        .frame(
            minWidth: MonogroveMetrics.Workspace.minimumWidth,
            minHeight: MonogroveMetrics.Workspace.minimumHeight
        )
        .background(theme.canvas)
        .tint(theme.accent)
        .sheet(item: Binding(
            get: { coordinator.presentedSheet },
            set: { coordinator.presentedSheet = $0 }
        )) { sheet in
            switch sheet {
            case .confirm(let plan):
                UpdateConfirmationSheet(
                    plan: plan,
                    projectCount: coordinator.projectCount(plan.projects),
                    confirmation: coordinator.confirmation,
                    cancel: coordinator.dismissConfirmation,
                    run: { Task { await coordinator.runConfirmedPlan() } }
                )
            }
        }
        .alert(
            "Command Line Tool",
            isPresented: Binding(
                get: { coordinator.installCLIMessage != nil },
                set: { if !$0 { coordinator.installCLIMessage = nil } }
            )
        ) {
            Button("OK") { coordinator.installCLIMessage = nil }
        } message: {
            Text(coordinator.installCLIMessage ?? "")
        }
    }

    @ViewBuilder
    private var content: some View {
        switch coordinator.workspace.phase {
        // A rescan leaves what is there to read.
        case .loading where coordinator.workspace.snapshot != nil:
            WorkspaceView(coordinator: coordinator)
        case .launching, .loading:
            LoadingView(progress: coordinator.workspace.loadProgress)
        case .onboarding:
            OnboardingView(coordinator: coordinator)
        case .ready:
            WorkspaceView(coordinator: coordinator)
        case .failed(let message):
            FailureView(message: message) {
                Task { await coordinator.launch() }
            }
        }
    }
}

private struct TitlebarView: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let coordinator: AppCoordinator

    private var isLoading: Bool {
        coordinator.workspace.phase == .loading
    }

    private var showsWorkspace: Bool {
        coordinator.workspace.phase == .ready || isLoading && coordinator.workspace.snapshot != nil
    }

    var body: some View {
        HStack(spacing: 0) {
            viewPicker
            .padding(.leading, MonogroveMetrics.Workspace.windowButtonsWidth)
            if showsWorkspace, let origin = coordinator.returnPoint {
                Button(action: coordinator.goBack) {
                    HStack(spacing: 4) {
                        MonogroveIcon(name: "LucideChevronLeft", size: 14)
                        Text(origin.title)
                    }
                    .font(MonogroveTypography.body)
                    .foregroundStyle(theme.accentInk)
                    .lineLimit(1)
                    .frame(minHeight: MonogroveMetrics.Control.standardHeight)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .padding(.leading, MonogroveMetrics.Layout.edge)
                .accessibilityLabel("Back to \(origin.title)")
            }
            Spacer()
            status
            if showsWorkspace, coordinator.pane != .prompt {
                ProjectScopePicker(coordinator: coordinator)
                    .padding(.horizontal, MonogroveMetrics.Layout.outset)
            }
            if coordinator.workspace.phase != .onboarding {
                Button {
                    Task { await coordinator.load(force: true) }
                } label: {
                    HStack(spacing: 6) {
                        MonogroveIcon(name: "LucideRefreshCw", size: 14)
                            .rotationEffect(.degrees(isLoading && !reduceMotion ? 360 : 0))
                            .animation(
                                isLoading && !reduceMotion
                                    ? .linear(duration: 0.7).repeatForever(autoreverses: false)
                                    : .default,
                                value: isLoading
                            )
                        Text("Rescan")
                    }
                        .font(MonogroveTypography.body)
                        .foregroundStyle(theme.secondaryInk)
                        .padding(.horizontal, MonogroveMetrics.Layout.outset)
                        .frame(minHeight: MonogroveMetrics.Control.standardHeight)
                        .monogroveHoverSurface(cornerRadius: MonogroveMetrics.Control.standardRadius)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(isLoading)
                .accessibilityLabel("Rescan projects")
                .help("Rescan projects (⌘R)")
            }
        }
        .padding(.trailing, MonogroveMetrics.Layout.edge - MonogroveMetrics.Layout.outset)
    }

    @ViewBuilder
    private var status: some View {
        if isLoading, showsWorkspace {
            statusText(coordinator.workspace.loadProgress.map { "Scanning \($0.done) of \($0.total)" } ?? "Scanning")
                .monospacedDigit()
        } else if let message = coordinator.workspace.statusMessage {
            statusText(message)
        } else if coordinator.workspace.phase == .ready, let scannedAt = coordinator.workspace.scannedAt {
            TimelineView(.periodic(from: scannedAt, by: 60)) { context in
                statusText("Scanned \(TextFormat.elapsed(since: scannedAt, now: context.date))")
            }
        }
    }

    private func statusText(_ message: String) -> some View {
        Text(message)
            .font(MonogroveTypography.body)
            .foregroundStyle(theme.muted)
            .lineLimit(1)
            .padding(.trailing, 8)
            .accessibilityLabel("Status: \(message)")
    }

    @ViewBuilder
    private var viewPicker: some View {
        if showsWorkspace {
            MonogroveTabs(
                accessibilityLabel: "View",
                options: WorkspacePane.allCases.map { (title: $0.title, value: $0) },
                selection: Binding(get: { coordinator.pane }, set: coordinator.choosePane)
            )
        }
    }
}

private struct LoadingView: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var isBreathing = false
    let progress: LoadProgress?

    var body: some View {
        VStack(spacing: 16) {
            Image("BrandedSplash")
                .resizable()
                .scaledToFit()
                .frame(width: 128, height: 128)
                .shadow(color: .black.opacity(0.12), radius: 20, y: 10)
                .scaleEffect(reduceMotion ? 1 : (isBreathing ? 1.025 : 0.975))
                .animation(
                    reduceMotion
                        ? nil
                        : .easeInOut(duration: 1.8).repeatForever(autoreverses: true),
                    value: isBreathing
                )
                .accessibilityHidden(true)
            Text("Scanning your projects")
                .font(.monogrove(size: 18, weight: .medium))
            if let progress {
                ProgressView(value: Double(progress.done), total: Double(max(progress.total, 1)))
                    .tint(theme.accent)
                    .frame(width: 260)
                Text("\(progress.done) of \(progress.total) packages")
                    .font(.monogrove(size: 12))
                    .foregroundStyle(theme.secondaryInk)
            } else {
                ProgressView()
                    .controlSize(.small)
                Text("Finding projects and lockfiles…")
                    .font(.monogrove(size: 12))
                    .foregroundStyle(theme.secondaryInk)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .combine)
        .onAppear {
            isBreathing = !reduceMotion
        }
        .onChange(of: reduceMotion) { _, shouldReduceMotion in
            isBreathing = !shouldReduceMotion
        }
    }
}

private struct FailureView: View {
    let message: String
    let retry: () -> Void

    var body: some View {
        ContentUnavailableView {
            Label("Monogrove couldn’t load", systemImage: "exclamationmark.triangle")
        } description: {
            Text(message)
        } actions: {
            Button("Try again", action: retry)
                .buttonStyle(MonogroveButtonStyle())
        }
        .accessibilityElement(children: .contain)
    }
}

#Preview("Workspace") {
    let coordinator: AppCoordinator = {
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = PreviewFixtures.workspace()
        coordinator.workspace.phase = .ready
        return coordinator
    }()
    RootView(coordinator: coordinator)
        .environment(MonogroveTheme())
        .frame(
            width: MonogroveMetrics.Workspace.initialWidth,
            height: MonogroveMetrics.Workspace.initialHeight
        )
}

#Preview("Loading") {
    let coordinator: AppCoordinator = {
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.phase = .loading
        coordinator.workspace.loadProgress = .init(done: 38, total: 100)
        return coordinator
    }()
    RootView(coordinator: coordinator)
        .environment(MonogroveTheme())
        .frame(
            width: MonogroveMetrics.Workspace.initialWidth,
            height: MonogroveMetrics.Workspace.initialHeight
        )
}
