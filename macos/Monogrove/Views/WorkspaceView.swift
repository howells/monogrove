import SwiftUI

/// The chosen tab, under anything the whole window should know.
struct WorkspaceView: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator

    var body: some View {
        VStack(spacing: 0) {
            if let updateInfo = coordinator.workspace.updateInfo {
                UpdateBanner(update: updateInfo, coordinator: coordinator)
                Divider()
            }
            if let snapshot = coordinator.workspace.snapshot,
               snapshot.registryErrors + snapshot.advisoryErrors > 0 {
                FailedChecksBanner(snapshot: snapshot, isOpen: Bindable(coordinator.workspace).showsFailedChecks)
                Divider()
            }
            switch coordinator.pane {
            case .projects: ProjectsView(coordinator: coordinator)
            case .packages: PackagesView(coordinator: coordinator)
            case .prompt: PromptView(coordinator: coordinator)
            }
        }
        .background(theme.canvas)
    }
}

struct WorkspaceSeparator: View {
    @Environment(MonogroveTheme.self) private var theme

    var body: some View {
        Rectangle()
            .fill(theme.line)
            .frame(width: MonogroveMetrics.Workspace.separatorWidth)
    }
}
