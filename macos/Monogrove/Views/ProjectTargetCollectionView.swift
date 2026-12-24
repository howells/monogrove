import SwiftUI

struct PackageProjectUsageCollection: View {
    let coordinator: AppCoordinator

    private var rows: [PackageProjectUsage] {
        coordinator.selectedPackageProjectUsages
    }

    var body: some View {
        VStack(spacing: 0) {
            ProjectTargetToolbar(
                rows: rows,
                selectedProjects: coordinator.selection.selectedUsageProjectNames,
                clear: clear,
                toggleAll: toggleAll,
                toggleSeverity: toggle
            )
            Divider()
            UsageProjectTable(
                rows: rows,
                selection: selectionBinding,
                anchor: anchorBinding
            )
        }
    }

    private var selectionBinding: Binding<Set<String>> {
        Binding(
            get: { coordinator.selection.selectedUsageProjectNames },
            set: {
                coordinator.setUsageSelection(
                    $0,
                    anchor: coordinator.selection.usageSelectionAnchor
                )
            }
        )
    }

    private var anchorBinding: Binding<Int?> {
        Binding(
            get: { coordinator.selection.usageSelectionAnchor },
            set: {
                coordinator.setUsageSelection(
                    coordinator.selection.selectedUsageProjectNames,
                    anchor: $0
                )
            }
        )
    }

    private func clear() {
        coordinator.setUsageSelection([], anchor: nil)
    }

    private func toggleAll() {
        let eligible = Set(rows.filter(\.isEligible).map(\.projectName))
        if eligible.isSubset(of: coordinator.selection.selectedUsageProjectNames) {
            coordinator.setUsageSelection([], anchor: nil)
        } else {
            coordinator.setUsageSelection(eligible, anchor: nil)
        }
    }

    private func toggle(_ names: Set<String>) {
        var next = coordinator.selection.selectedUsageProjectNames
        if names.isSubset(of: next) {
            next.subtract(names)
        } else {
            next.formUnion(names)
        }
        coordinator.setUsageSelection(next, anchor: nil)
    }
}

private struct ProjectTargetToolbar: View {
    @Environment(MonogroveTheme.self) private var theme

    let rows: [PackageProjectUsage]
    let selectedProjects: Set<String>
    let clear: () -> Void
    let toggleAll: () -> Void
    let toggleSeverity: (Set<String>) -> Void

    private var eligibleProjects: Set<String> {
        Set(rows.filter(\.isEligible).map(\.projectName))
    }

    var body: some View {
        HStack(spacing: 6) {
            ScrollView(.horizontal) {
                HStack(spacing: 6) {
                    SelectionChip(
                        label: "All outdated",
                        value: "\(eligibleProjects.count)",
                        active: !eligibleProjects.isEmpty && eligibleProjects.isSubset(of: selectedProjects),
                        glyph: nil,
                        action: toggleAll
                    )
                    .disabled(eligibleProjects.isEmpty)
                    ForEach([Severity.critical, .major, .minor, .patch], id: \.self) { severity in
                        if !projects(for: severity).isEmpty {
                            severityChip(severity)
                        }
                    }
                }
            }
            .scrollIndicators(.never)
            .selectableOutset(.leading)
            Button("Clear", action: clear)
                .buttonStyle(.plain)
                .font(MonogroveTypography.compact)
                .foregroundStyle(theme.muted)
                .controlSize(.small)
                .disabled(selectedProjects.isEmpty)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.bandHeight)
    }

    private func severityChip(_ severity: Severity) -> some View {
        let names = projects(for: severity)
        let selected = names.intersection(selectedProjects).count
        return SelectionChip(
            label: severity.title,
            // A fraction only while the group is partly selected.
            value: selected > 0 && selected < names.count ? "\(selected)/\(names.count)" : "\(names.count)",
            active: names.isSubset(of: selectedProjects),
            glyph: severity.glyphLevel
        ) {
            toggleSeverity(names)
        }
    }

    private func projects(for severity: Severity) -> Set<String> {
        Set(
            rows.lazy
                .filter { $0.severity == severity && $0.isEligible }
                .map(\.projectName)
        )
    }
}

private struct SelectionChip: View {
    @Environment(MonogroveTheme.self) private var theme

    let label: String
    let value: String
    let active: Bool
    let glyph: SeverityGlyphLevel?
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 6) {
                if let glyph {
                    SeverityGlyph(level: glyph, size: 13)
                }
                Text(label)
                Text(value)
                    .monospacedDigit()
                    .foregroundStyle(theme.muted)
            }
        }
        .buttonStyle(SelectableButtonStyle(isSelected: active))
        .accessibilityAddTraits(active ? .isSelected : [])
    }
}
