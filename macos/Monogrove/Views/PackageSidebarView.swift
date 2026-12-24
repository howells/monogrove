import SwiftUI

struct PackageSidebar: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator

    var body: some View {
        VStack(spacing: 0) {
            WorkspaceRootButton(coordinator: coordinator)
            Divider()
            SidebarProjectPicker(coordinator: coordinator)
            Divider()
            PackageSearchField(coordinator: coordinator)
            Divider()
            PackageFilterBar(coordinator: coordinator)
            Divider()
            PackageTableView(
                packages: coordinator.filteredPackages,
                selectedID: Binding(
                    get: { coordinator.selection.selectedPackageID },
                    set: { coordinator.selectPackage($0) }
                )
            )
            Divider()
            PackageSummary(stats: coordinator.workspace.snapshot?.stats)
        }
        .background(theme.secondarySurface)
    }
}

private struct WorkspaceRootButton: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator

    var body: some View {
        Button(action: chooseRoot) {
            HStack(spacing: MonogroveMetrics.Layout.iconGap) {
                MonogroveIcon(name: "LucideFolder", size: 14)
                    .foregroundStyle(theme.mutedSoft)
                Text(coordinator.workspace.snapshot.map { ($0.rootDir as NSString).abbreviatingWithTildeInPath } ?? "~/Sites")
                    .font(MonogroveTypography.compactMedium)
                    .foregroundStyle(theme.secondaryInk)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Spacer(minLength: 4)
                MonogroveIcon(name: "LucideChevronDown", size: 14)
                    .foregroundStyle(theme.mutedSoft)
                    .padding(.trailing, -MonogroveMetrics.Layout.chevronInset)
            }
            .padding(.horizontal, MonogroveMetrics.Layout.outset)
            .frame(maxWidth: .infinity, minHeight: MonogroveMetrics.Sidebar.highlightHeight)
            .monogroveHoverSurface(cornerRadius: MonogroveMetrics.Control.standardRadius)
            .padding(.horizontal, MonogroveMetrics.Layout.edge - MonogroveMetrics.Layout.outset)
            .frame(height: MonogroveMetrics.Layout.bandHeight)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Choose projects folder")
    }

    private func chooseRoot() {
        Task { await coordinator.chooseRoot() }
    }
}

private struct PackageFilterBar: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator

    /// Most severe first, matching the order of the selection chips.
    private static let severities: [Severity] = [.critical, .major, .minor, .patch, .current]

    var body: some View {
        HStack(spacing: 0) {
            MonogroveTabs(
                accessibilityLabel: "Package scope",
                options: [
                    (title: "Outdated", value: true),
                    (title: "All", value: false)
                ],
                selection: Binding(
                    get: { coordinator.selection.showOnlyOutdated },
                    set: { coordinator.setShowOnlyOutdated($0) }
                )
            )
            .selectableOutset(.leading)
            Spacer(minLength: 8)
            severityMenu
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.bandHeight)
    }

    private var severityMenu: some View {
        Menu {
            Picker("Severity", selection: Binding(
                get: { coordinator.selection.severityFilter },
                set: { coordinator.setSeverityFilter($0) }
            )) {
                Text("Any severity").tag(Severity?.none)
                Divider()
                ForEach(Self.severities, id: \.self) { severity in
                    Text(severity.title).tag(Severity?.some(severity))
                }
            }
            .pickerStyle(.inline)
            .labelsHidden()
        } label: {
            HStack(spacing: 4) {
                Text(coordinator.selection.severityFilter?.title ?? "Any severity")
                    .font(MonogroveTypography.compactMedium)
                    .foregroundStyle(theme.secondaryInk)
                MonogroveIcon(name: "LucideChevronDown", size: 14)
                    .foregroundStyle(theme.mutedSoft)
                    .padding(.trailing, -MonogroveMetrics.Layout.chevronInset)
            }
            .frame(minHeight: MonogroveMetrics.Control.minimumHitRegion)
            .contentShape(Rectangle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .accessibilityLabel("Filter packages by severity")
        .accessibilityValue(coordinator.selection.severityFilter?.title ?? "Any severity")
    }
}

private struct PackageSummary: View {
    @Environment(MonogroveTheme.self) private var theme

    let stats: WorkspaceStats?

    var body: some View {
        HStack {
            if let stats {
                let outdated = stats.patchCount
                    + stats.minorCount
                    + stats.majorCount
                    + stats.criticalCount
                Text("\(outdated) outdated")
                    .fontWeight(.medium)
                    .foregroundStyle(theme.secondaryInk)
                Spacer()
                Text("\(stats.uniqueDependencies) total")
                    .fontWeight(.regular)
            }
        }
        .font(MonogroveTypography.control)
        .foregroundStyle(theme.muted)
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(minHeight: MonogroveMetrics.Layout.footerHeight)
    }
}

private struct PackageSearchField: View {
    @Environment(MonogroveTheme.self) private var theme
    @FocusState private var focused: Bool

    let coordinator: AppCoordinator

    var body: some View {
        HStack(spacing: MonogroveMetrics.Layout.iconGap) {
            MonogroveIcon(name: "LucideSearch", size: MonogroveMetrics.Layout.iconColumn)
                .foregroundStyle(theme.mutedSoft)
                .accessibilityHidden(true)
            TextField("Filter packages", text: searchBinding)
                .font(MonogroveTypography.compact)
                .textFieldStyle(.plain)
                .focused($focused)
                .accessibilityLabel("Filter packages")
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.bandHeight)
        // The whole row is the field, not only its text.
        .contentShape(Rectangle())
        .onTapGesture { focused = true }
    }

    private var searchBinding: Binding<String> {
        Binding(
            get: { coordinator.selection.packageSearch },
            set: { coordinator.setPackageSearch($0) }
        )
    }
}

private struct SidebarProjectPicker: View {
    @Environment(MonogroveTheme.self) private var theme
    @FocusState private var focused: Bool

    let coordinator: AppCoordinator

    private var scopeLabel: String {
        let count = coordinator.selection.selectedProjectNames.count
        let total = coordinator.workspace.snapshot?.availableProjects.count ?? 0
        if count == 0 {
            return total == 1 ? "1 project" : "All \(total) projects"
        }
        return count == 1 ? "1 project selected" : "\(count) projects selected"
    }

    var body: some View {
        Button(action: presentPicker) {
            HStack(spacing: MonogroveMetrics.Layout.iconGap) {
                MonogroveIcon(name: "LucideFiles", size: 14)
                    .foregroundStyle(theme.mutedSoft)
                Text(scopeLabel)
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.secondaryInk)
                    .lineLimit(1)
                Spacer(minLength: 4)
                MonogroveIcon(name: "LucideChevronDown", size: 14)
                    .foregroundStyle(theme.mutedSoft)
                    .padding(.trailing, -MonogroveMetrics.Layout.chevronInset)
            }
            .padding(.horizontal, MonogroveMetrics.Layout.outset)
            .frame(maxWidth: .infinity, minHeight: MonogroveMetrics.Sidebar.highlightHeight)
            .monogroveHoverSurface(cornerRadius: MonogroveMetrics.Control.standardRadius)
            .padding(.horizontal, MonogroveMetrics.Layout.edge - MonogroveMetrics.Layout.outset)
            .frame(height: MonogroveMetrics.Layout.bandHeight)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        // This popover trigger owns focus restoration after Apply/Cancel, so
        // it must remain programmatically focusable even when ordinary plain
        // buttons are outside the user's Tab loop.
        .focusable(true)
        .focused($focused)
        .accessibilityLabel("Choose projects")
        .popover(isPresented: presentationBinding, arrowEdge: .trailing) {
            ProjectPickerPopover(
                projects: coordinator.workspace.snapshot?.availableProjects ?? [],
                selection: Binding(
                    get: { coordinator.selection.selectedProjectNames },
                    set: { coordinator.selection.selectedProjectNames = $0 }
                ),
                commit: reloadProjects
            )
        }
    }

    private var presentationBinding: Binding<Bool> {
        Binding(
            get: { coordinator.isProjectPickerPresented },
            set: {
                coordinator.isProjectPickerPresented = $0
                if !$0 { focused = true }
            }
        )
    }

    private func presentPicker() {
        coordinator.isProjectPickerPresented = true
    }

    private func reloadProjects() {
        Task { await coordinator.applyProjectSelection() }
    }
}
