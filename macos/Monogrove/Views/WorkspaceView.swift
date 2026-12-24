import SwiftUI
import AppKit

/// The workspace composition root.
///
/// Keep this view structural, like a React layout component. Feature rendering
/// belongs in the focused sidebar, detail, target, inspector, and banner files.
struct WorkspaceView: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let coordinator: AppCoordinator

    var body: some View {
        VStack(spacing: 0) {
            if let updateInfo = coordinator.workspace.updateInfo {
                UpdateBanner(update: updateInfo, coordinator: coordinator)
                Divider()
            }
            if let snapshot = coordinator.workspace.snapshot,
               snapshot.registryErrors + snapshot.advisoryErrors > 0 {
                WorkspaceDiagnosticsBanner(snapshot: snapshot)
                Divider()
            }
            if coordinator.isReviewVisible {
                reviewColumns
            } else {
                workspaceColumns
            }
        }
        .background(theme.canvas)
        .sheet(item: Binding(get: { coordinator.investigationDraft }, set: { coordinator.investigationDraft = $0 })) { draft in
            InvestigationSheet(draft: draft)
        }
    }

    /// Review gives its detail the inspector's width until there is a plan to
    /// show; the inspector then slides in from the trailing edge.
    private var reviewColumns: some View {
        let showsInspector = coordinator.update.hasContent
        return HStack(spacing: 0) {
            DependencyReview(coordinator: coordinator)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            if showsInspector {
                UpdateInspector(coordinator: coordinator)
                    .frame(width: MonogroveMetrics.Workspace.inspectorWidth)
                    .overlay(alignment: .leading) {
                        WorkspaceSeparator()
                    }
                    .transition(reduceMotion ? .opacity : .move(edge: .trailing).combined(with: .opacity))
            }
        }
        .clipped()
        .animation(reduceMotion ? .easeOut(duration: 0.12) : .snappy(duration: 0.28), value: showsInspector)
    }

    private var workspaceColumns: some View {
        HStack(spacing: 0) {
            PackageSidebar(coordinator: coordinator)
                .frame(width: MonogroveMetrics.Workspace.sidebarWidth)
                .overlay(alignment: .trailing) {
                    WorkspaceSeparator()
                }
            PackageDetail(coordinator: coordinator)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            UpdateInspector(coordinator: coordinator)
                .frame(width: MonogroveMetrics.Workspace.inspectorWidth)
                .overlay(alignment: .leading) {
                    WorkspaceSeparator()
                }
        }
    }
}

private struct WorkspaceSeparator: View {
    @Environment(MonogroveTheme.self) private var theme

    var body: some View {
        Rectangle()
            .fill(theme.line)
            .frame(width: MonogroveMetrics.Workspace.separatorWidth)
    }
}
