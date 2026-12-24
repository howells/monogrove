import SwiftUI

/// Routes the top-level application phase to its presentation.
///
/// This is analogous to a React application shell: it owns shared titlebar,
/// sheet, and alert presentation while feature views own their local layout.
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

    var body: some View {
        HStack(spacing: 0) {
            // Sits over the sidebar and ends on its trailing edge; the window
            // buttons take the leading one.
            HStack(spacing: 0) {
                Spacer(minLength: 0)
                viewPicker
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(width: MonogroveMetrics.Workspace.sidebarWidth)
            Spacer()
            if let message = coordinator.workspace.statusMessage {
                Text(message)
                    .font(.monogrove(size: 12))
                    .foregroundStyle(theme.muted)
                    .lineLimit(1)
                    .padding(.trailing, 8)
                    .accessibilityLabel("Status: \(message)")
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
                        .font(.monogrove(size: 12, weight: .medium))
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
    private var viewPicker: some View {
        if coordinator.workspace.phase == .ready, coordinator.isReviewAvailable {
            MonogroveTabs(
                accessibilityLabel: "View",
                options: [
                    (title: "Review", value: true),
                    (title: "Packages", value: false)
                ],
                selection: Binding(
                    get: { coordinator.isReviewVisible },
                    set: { coordinator.prefersReview = $0 }
                )
            )
            .selectableOutset(.trailing)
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
                .font(.monogrove(size: 18, weight: .semibold))
            if let progress {
                ProgressView(value: Double(progress.done), total: Double(max(progress.total, 1)))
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
        }
        .accessibilityElement(children: .contain)
    }
}

#Preview("Workspace") {
    let coordinator: AppCoordinator = {
        let coordinator = AppCoordinator(client: nil)
        coordinator.workspace.snapshot = PreviewFixtures.workspace
        coordinator.workspace.phase = .ready
        coordinator.selection.selectInitialPackage(from: PreviewFixtures.workspace.packages)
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
