import SwiftUI

struct OnboardingView: View {
    @Environment(MonogroveTheme.self) private var theme
    let coordinator: AppCoordinator

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("Where are your projects?")
                .font(.monogrove(size: 24, weight: .semibold))
                .foregroundStyle(theme.ink)
                .padding(.bottom, 6)
            Text("Choose the folder containing your projects.")
                .font(.monogrove(size: 13))
                .foregroundStyle(theme.muted)
                .padding(.bottom, 24)

            if !coordinator.suggestedRoots.isEmpty {
                VStack(spacing: 0) {
                    ForEach(Array(coordinator.suggestedRoots.enumerated()), id: \.element) { index, root in
                        if index > 0 {
                            Rectangle().fill(theme.line).frame(height: 1)
                        }
                        SuggestedRootRow(root: root) {
                            Task { await coordinator.setRoot(root) }
                        }
                    }
                }
                .background(theme.surface, in: RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius))
                .overlay {
                    RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius).strokeBorder(theme.line, lineWidth: 1)
                }
                .clipShape(RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius))
                .padding(.bottom, 16)
            }

            Button {
                Task { await coordinator.chooseRoot() }
            } label: {
                Label("Choose a folder…", systemImage: "folder.badge.plus")
            }
            .buttonStyle(MonogroveButtonStyle(kind: coordinator.suggestedRoots.isEmpty ? .primary : .secondary))
            .accessibilityHint("Opens a folder picker.")
        }
        .frame(maxWidth: 480, alignment: .leading)
        .padding(40)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(theme.canvas)
    }
}

/// A suggested workspace root, drawn like the sidebar's root row: folder,
/// path, and an arrow that says choosing it starts the scan.
private struct SuggestedRootRow: View {
    @Environment(MonogroveTheme.self) private var theme

    let root: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: MonogroveMetrics.Layout.iconGap) {
                MonogroveIcon(name: "LucideFolder", size: 14)
                    .foregroundStyle(theme.mutedSoft)
                Text((root as NSString).abbreviatingWithTildeInPath)
                    .font(MonogroveTypography.packageName)
                    .foregroundStyle(theme.ink)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Spacer(minLength: 12)
                Text("Scan")
                    .font(MonogroveTypography.compactMedium)
                    .foregroundStyle(theme.accentInk)
                Image(systemName: "arrow.right")
                    .font(.monogrove(size: 10, weight: .semibold))
                    .foregroundStyle(theme.accentInk)
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(minHeight: 44)
            .monogroveHoverSurface()
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Scan \(root)")
    }
}
