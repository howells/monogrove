import SwiftUI

/// A strip under the title bar for something the whole window should know.
private struct Banner<Action: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let text: String
    @ViewBuilder let action: Action

    var body: some View {
        HStack(spacing: 12) {
            Text(text)
                .font(MonogroveTypography.reading)
                .foregroundStyle(theme.ink)
            Spacer(minLength: 0)
            action
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.noticeHeight)
    }
}

struct UpdateBanner: View {
    @Environment(MonogroveTheme.self) private var theme

    let update: AppUpdateInfo
    let coordinator: AppCoordinator

    var body: some View {
        Banner(text: "Monogrove \(update.version) is available") {
            if coordinator.installedViaHomebrew {
                Button("Copy Homebrew command", action: coordinator.copyHomebrewUpdateCommand)
                    .accessibilityHint("Copies brew upgrade --cask monogrove.")
            } else {
                Button("Download update") { coordinator.openApprovedURL(update.downloadUrl) }
                    .accessibilityHint("Opens the download link in your browser.")
            }
        }
        .buttonStyle(MonogroveButtonStyle())
        .background(theme.accentSoft)
        .accessibilityElement(children: .contain)
    }
}

/// The checks that failed in the last scan, which open to say why.
struct FailedChecksBanner: View {
    @Environment(MonogroveTheme.self) private var theme

    let snapshot: Snapshot
    @Binding var isOpen: Bool

    var body: some View {
        let details = (snapshot.registryErrorDetails ?? []) + (snapshot.advisoryErrorDetails ?? [])
        VStack(spacing: 0) {
            Banner(text: "\(TextFormat.count(snapshot.registryErrors + snapshot.advisoryErrors, "package check")) failed. Rescan to try again.") {
                if !details.isEmpty {
                    Button(isOpen ? "Hide details" : "Show details") { isOpen.toggle() }
                        .buttonStyle(.plain)
                        .font(MonogroveTypography.reading)
                        .foregroundStyle(theme.accentInk)
                }
            }
            if isOpen {
                // Offline, every check fails.
                if details.count > 6 {
                    ScrollView { rows(details) }
                        .frame(height: 150)
                } else {
                    rows(details)
                }
            }
        }
        .background(theme.secondarySurface)
    }

    private func rows(_ details: [RegistryErrorDetail]) -> some View {
        Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 24, verticalSpacing: 6) {
            ForEach(details) { detail in
                GridRow {
                    Text(detail.package)
                        .foregroundStyle(theme.ink)
                    Text(TextFormat.sentence(detail.reason))
                        .foregroundStyle(theme.secondaryInk)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
        .font(MonogroveTypography.body)
        .textSelection(.enabled)
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.bottom, 12)
    }
}
