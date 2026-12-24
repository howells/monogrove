import SwiftUI

struct VersionUsageList: View {
    @Environment(MonogroveTheme.self) private var theme

    let package: PackageSpread
    let coordinator: AppCoordinator

    var body: some View {
        List(package.versionSpread) { usage in
            VersionDistributionRow(
                usage: usage,
                packageProjectCount: package.projectCount,
                advisoryTone: usage.severity == .critical
                    ? package.advisoryTone(projects: usage.projects) : nil,
                selectedProjects: coordinator.selection.selectedUsageProjectNames
            ) {
                toggle(usage)
            }
            .monogroveListRow()
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .safeAreaPadding(.vertical, MonogroveMetrics.Layout.listInset)
        .background(theme.surface)
        .environment(\.defaultMinListRowHeight, MonogroveMetrics.Detail.versionRowHeight)
        .accessibilityLabel("Versions in use")
    }

    private func toggle(_ usage: VersionUsage) {
        guard usage.severity != .current else { return }
        var next = coordinator.selection.selectedUsageProjectNames
        let names = Set(usage.projects)
        if names.isSubset(of: next) {
            next.subtract(names)
        } else {
            next.formUnion(names)
        }
        coordinator.setUsageSelection(next, anchor: nil)
    }
}

private struct VersionDistributionRow: View {
    @Environment(MonogroveTheme.self) private var theme

    let usage: VersionUsage
    let packageProjectCount: Int
    let advisoryTone: Severity?
    let selectedProjects: Set<String>
    let action: () -> Void

    private var selectedCount: Int {
        usage.projects.reduce(into: 0) { count, project in
            if selectedProjects.contains(project) {
                count += 1
            }
        }
    }

    /// A fraction only when the row is partly selected; a fully selected row
    /// already says so through its accent bar.
    private var countLabel: String {
        selectedCount > 0 && selectedCount < usage.projects.count
            ? "\(selectedCount)/\(usage.projects.count)"
            : "\(usage.projects.count)"
    }

    var body: some View {
        Button(action: action) {
            HStack(spacing: 6) {
                versionSource
                distributionBar
                Text(countLabel)
                    .font(MonogroveTypography.body)
                    .monospacedDigit()
                    .foregroundStyle(selectedCount > 0 ? theme.ink : theme.muted)
                    .frame(
                        width: MonogroveMetrics.Detail.versionCountWidth,
                        alignment: .trailing
                    )
                severity
            }
            .padding(.horizontal, MonogroveMetrics.Layout.outset)
            .frame(height: MonogroveMetrics.Detail.versionRowHeight)
            .monogroveHoverSurface(
                cornerRadius: MonogroveMetrics.Control.compactRadius,
                isEnabled: usage.severity != .current
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(usage.severity == .current)
        .accessibilityLabel(
            "\(usage.version), \(usage.source == "lockfile" ? "from lockfile" : "from package.json range"), \(usage.projects.count == 1 ? "1 project" : "\(usage.projects.count) projects"), \(usage.severity.title)"
        )
        .accessibilityValue("\(selectedCount) selected")
    }

    private var versionSource: some View {
        HStack(spacing: 6) {
            Text(usage.version)
                .font(MonogroveTypography.version)
                // Current versions need no action, so they recede without dimming the row.
                .foregroundStyle(usage.severity == .current ? theme.muted : theme.secondaryInk)
                .lineLimit(1)
            // Lockfile versions are the norm; only a range-only reading is marked.
            if usage.source != "lockfile" {
                Text("range")
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.mutedSoft)
                    .help("Read from package.json; no lockfile entry was found.")
            }
        }
        .frame(
            width: MonogroveMetrics.Detail.versionSourceWidth,
            alignment: .leading
        )
    }

    private var distributionBar: some View {
        GeometryReader { proxy in
            ZStack(alignment: .leading) {
                Capsule()
                    .fill(theme.hover)
                Capsule()
                    .fill(barColor)
                    .frame(width: distributionWidth(available: proxy.size.width))
            }
        }
        .frame(height: MonogroveMetrics.Detail.distributionBarHeight)
    }

    private var severity: some View {
        HStack(spacing: 6) {
            Text(usage.severity.title)
                .font(MonogroveTypography.compact)
                .foregroundStyle(theme.muted)
            // Last, so glyphs share a column with the project grid below.
            SeverityGlyph(level: usage.severity.glyphLevel, tone: advisoryTone)
        }
        .frame(
            width: MonogroveMetrics.Detail.severityWidth,
            alignment: .trailing
        )
    }

    private var barColor: Color {
        if usage.severity == .critical {
            return theme.severityGraphic(advisoryTone ?? .critical)
        }
        return selectedCount > 0 ? theme.accent : theme.mutedSoft
    }

    private func distributionWidth(available: CGFloat) -> CGFloat {
        max(
            4,
            available * CGFloat(usage.projects.count)
                / CGFloat(max(packageProjectCount, 1))
        )
    }
}
