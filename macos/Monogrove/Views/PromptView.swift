import SwiftUI

/// Writes a prompt for the user's own coding agent. The packages and projects
/// ticked on the left appear on the page on the right, and Monogrove runs nothing.
struct PromptView: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    /// The row under the pointer, whose lines are marked on the page.
    @State private var pointed: PointedRow?

    private var state: PromptState { coordinator.prompt }

    var body: some View {
        HStack(spacing: 0) {
            packages
                .frame(width: MonogroveMetrics.Prompt.packagesWidth)
                .overlay(alignment: .trailing) { WorkspaceSeparator() }
            projects
                .frame(width: MonogroveMetrics.Prompt.projectsWidth)
                .overlay(alignment: .trailing) { WorkspaceSeparator() }
            PromptPane(coordinator: coordinator, pointed: pointed)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .task(id: coordinator.promptRequest) { await coordinator.writePrompt() }
    }

    private var packages: some View {
        let all = state.written?.packages ?? []
        let groups = state.groups(starred: Set(coordinator.workspace.snapshot?.starredPackages ?? []))
        let visible = groups.flatMap(\.items).map(\.name)
        return TickColumn(
            title: state.task == .update ? "Update these packages" : "Look into these packages",
            total: all.count,
            ticked: all.count { state.packages.contains($0.name) },
            visibleTicked: visible.count(where: state.packages.contains),
            searchLabel: "Filter packages",
            search: Bindable(state).packageSearch,
            tickAll: { state.packages.formUnion(visible) },
            clear: { state.packages.subtract(visible) },
            accessory: {
                QuietMenu(accessibilityLabel: "Packages shown", options: filters, selection: Bindable(state).packageFilter)
            }
        ) {
            ForEach(groups, id: \.title) { group in
                HStack(spacing: MonogroveMetrics.Layout.iconGap) {
                    if let tone = group.tone { SeverityGlyph(level: .alert, tone: tone) }
                    Text(group.title)
                        .font(MonogroveTypography.heading)
                        .foregroundStyle(theme.ink)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .frame(height: MonogroveMetrics.Sidebar.headingHeight, alignment: .bottom)
                .padding(.bottom, 4)
                .accessibilityElement(children: .combine)
                .accessibilityAddTraits(.isHeader)
                ForEach(group.items) { package in
                    row(
                        package.name, isOn: state.packages.contains(package.name), count: package.projects,
                        label: "\(package.name), \(group.title), \(TextFormat.count(package.projects, "project"))",
                        pointing: .package(package.name)
                    ) { state.toggle(package: package.name) }
                }
            }
        }
    }

    private var filters: [(title: String, value: PromptFilter)] {
        [
            (title: state.task == .update ? "Behind" : "All", value: .all),
            (title: "Security problems", value: .security),
            (title: "Starred", value: .starred)
        ]
    }

    private var projects: some View {
        let all = state.written?.projects ?? []
        let visible = state.visibleProjects
        return TickColumn(
            title: "In these projects",
            total: all.count,
            ticked: all.count { !state.exceptProjects.contains($0.path) },
            visibleTicked: visible.count { !state.exceptProjects.contains($0.path) },
            searchLabel: "Filter projects",
            search: Bindable(state).projectSearch,
            tickAll: { state.exceptProjects.subtract(visible.map(\.path)) },
            clear: { state.exceptProjects.formUnion(visible.map(\.path)) },
            accessory: { EmptyView() }
        ) {
            ForEach(visible) { project in
                row(project.name, isOn: !state.exceptProjects.contains(project.path), label: project.name, pointing: .project(project.path)) {
                    state.toggle(project: project.path)
                }
            }
        }
    }

    private func row(
        _ name: String, isOn: Bool, count: Int? = nil, label: String, pointing: PointedRow, toggle: @escaping () -> Void
    ) -> some View {
        SelectableRow(isOn: isOn, accessibilityLabel: label, toggle: toggle) {
            Text(name)
                .font(MonogroveTypography.packageName)
                .foregroundStyle(theme.ink)
                .lineLimit(1)
                .truncationMode(.middle)
                .frame(maxWidth: .infinity, alignment: .leading)
                .help(name)
            if let count {
                Text("\(count)")
                    .font(MonogroveTypography.compactVersion)
                    .foregroundStyle(theme.muted)
                    .frame(minWidth: MonogroveMetrics.Prompt.countWidth, alignment: .trailing)
            }
        }
        .onHover { isInside in
            if isInside { pointed = pointing } else if pointed == pointing { pointed = nil }
        }
    }
}

enum PointedRow: Equatable {
    case package(String)
    /// By its folder.
    case project(String)
}

/// A list to tick, headed by what ticking does.
private struct TickColumn<Accessory: View, Rows: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let title: String
    let total: Int
    let ticked: Int
    /// How many of the rows on show are ticked, which is what the button changes.
    let visibleTicked: Int
    let searchLabel: String
    @Binding var search: String
    let tickAll: () -> Void
    let clear: () -> Void
    @ViewBuilder let accessory: Accessory
    @ViewBuilder let rows: Rows

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 1) {
                    Text(title)
                        .font(MonogroveTypography.detailTitle)
                        .foregroundStyle(theme.ink)
                        .accessibilityAddTraits(.isHeader)
                    Text(total == 0 ? "None yet" : "\(ticked) of \(total) ticked")
                        .font(MonogroveTypography.compactVersion)
                        .foregroundStyle(theme.muted)
                }
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
                if total > 0 {
                    Button(visibleTicked > 0 ? "Clear" : "Tick all", action: visibleTicked > 0 ? clear : tickAll)
                        .buttonStyle(.plain)
                        .font(MonogroveTypography.compact)
                        .foregroundStyle(theme.accentInk)
                        .frame(minHeight: MonogroveMetrics.Control.minimumHitRegion)
                        .contentShape(Rectangle())
                }
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.headerHeight)
            Divider()
            if total > 0 {
                HStack(spacing: 8) {
                    FilterField(label: searchLabel, text: $search)
                    accessory
                }
                .padding(.horizontal, MonogroveMetrics.Layout.edge)
                .frame(height: MonogroveMetrics.Layout.bandHeight)
                Divider()
            }
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) { rows }
                    .padding(.horizontal, MonogroveMetrics.Layout.edge)
                    .padding(.vertical, MonogroveMetrics.Layout.listInset)
            }
        }
        .background(theme.secondarySurface)
    }
}
