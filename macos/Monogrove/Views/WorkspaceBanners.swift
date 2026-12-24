import SwiftUI

struct UpdateBanner: View {
    @Environment(MonogroveTheme.self) private var theme

    let update: AppUpdateInfo
    let coordinator: AppCoordinator

    var body: some View {
        HStack(spacing: MonogroveMetrics.Layout.iconGap) {
            Image(systemName: "arrow.down.app")
                .frame(width: MonogroveMetrics.Layout.iconColumn)
                .accessibilityHidden(true)
            Text("Monogrove \(update.version) is available.")
                .font(.monogrove(size: 12, weight: .medium))
            Spacer()
            updateAction
        }
        .controlSize(.small)
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(minHeight: MonogroveMetrics.Banner.updateMinimumHeight)
        .background(theme.accentSoft)
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder
    private var updateAction: some View {
        if coordinator.installedViaHomebrew {
            Button(
                "Copy Homebrew command",
                action: coordinator.copyHomebrewUpdateCommand
            )
            .accessibilityHint("Copies brew upgrade --cask monogrove.")
        } else {
            Button("Download update", action: openUpdate)
                .accessibilityHint(
                    "Opens the download link in your browser."
                )
        }
    }

    private func openUpdate() {
        coordinator.openApprovedURL(update.downloadUrl)
    }
}

struct WorkspaceDiagnosticsBanner: View {
    let snapshot: Snapshot

    private var details: [RegistryErrorDetail] {
        (snapshot.registryErrorDetails ?? [])
            + (snapshot.advisoryErrorDetails ?? [])
    }

    var body: some View {
        DisclosureGroup {
            if details.isEmpty {
                Text("Some package checks could not be completed. Rescan to try again.")
                    .font(MonogroveTypography.compact)
            } else {
                ForEach(details) { detail in
                    DiagnosticDetail(detail: detail)
                }
            }
        } label: {
            let errorCount = snapshot.registryErrors + snapshot.advisoryErrors
            Label(
                errorCount == 1 ? "1 package check needs attention" : "\(errorCount) package checks need attention",
                systemImage: "exclamationmark.triangle"
            )
            .font(MonogroveTypography.compactMedium)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.vertical, MonogroveMetrics.Banner.diagnosticsVerticalInset)
        .background(Color.orange.opacity(0.10))
        .accessibilityHint("Expand to review package check errors.")
    }
}

private struct DiagnosticDetail: View {
    let detail: RegistryErrorDetail

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(detail.package)
                .font(.monogrove(size: 11.5, weight: .semibold))
            Text(detail.reason)
                .font(MonogroveTypography.control)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 2)
    }
}
