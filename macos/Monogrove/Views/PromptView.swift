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
            visible: visible.count,
            visibleTicked: visible.count(where: state.packages.contains),
            noun: "packages",
            search: Bindable(state).packageSearch,
            tickAll: { state.packages.formUnion(visible) },
            clear: { state.packages.subtract(visible) },
            accessory: {
                QuietMenu(accessibilityLabel: "Packages shown", options: filters, selection: Bindable(state).packageFilter)
            }
        ) { scroll in
            ForEach(groups, id: \.title) { group in
                let names = group.items.map(\.name)
                // Marks where the group starts, which its header doesn't while it is held at the top.
                Color.clear.frame(height: 0).id(group.title)
                Section {
                    if state.isOpen(group.title) {
                        ForEach(group.items) { package in
                            row(
                                package.name, isOn: state.packages.contains(package.name), count: package.projects,
                                label: "\(package.name), \(group.title), \(TextFormat.count(package.projects, "project"))",
                                pointing: .package(package.name)
                            ) { state.toggle(package: package.name) }
                        }
                    }
                } header: {
                    TickGroupHeader(
                        title: group.title, tone: group.tone, total: names.count, ticked: names.count(where: state.packages.contains),
                        isOpen: state.isSearchingPackages ? nil : state.isOpen(group.title),
                        tick: { state.toggle(group: names) },
                        toggleOpen: {
                            // Otherwise closing a long group leaves the list somewhere further down.
                            scroll.scrollTo(group.title)
                            state.collapsed.formSymmetricDifference([group.title])
                        }
                    )
                }
            }
        }
    }

    private var filters: [(title: String, value: PromptFilter)] {
        [
            (title: state.task == .update ? "Behind" : "All", value: .all),
            (title: "Security", value: .security),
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
            visible: visible.count,
            visibleTicked: visible.count { !state.exceptProjects.contains($0.path) },
            noun: "projects",
            search: Bindable(state).projectSearch,
            tickAll: { state.exceptProjects.subtract(visible.map(\.path)) },
            clear: { state.exceptProjects.formUnion(visible.map(\.path)) },
            accessory: { EmptyView() }
        ) { _ in
            Color.clear.frame(height: MonogroveMetrics.Layout.listInset)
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

/// A checkbox for several rows, in line with theirs.
private struct TickAllButton: View {
    let ticked: Int
    let total: Int
    let label: String
    let help: String
    let action: () -> Void

    var body: some View {
        let isOn = total > 0 && ticked == total
        Button(action: action) {
            MonogroveCheckbox(isOn: isOn, isMixed: ticked > 0)
                .padding(.leading, MonogroveMetrics.Layout.edge)
                // Reaches what follows, so a near miss still ticks.
                .padding(.trailing, 12)
                .frame(maxHeight: .infinity)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(total == 0)
        .help(help)
        .accessibilityLabel(label)
        .accessibilityValue(isOn ? "selected" : ticked > 0 ? "partly selected" : "not selected")
        .accessibilityAddTraits(.isToggle)
    }
}

/// The bar above a group: a checkbox for all of it, in line with the ones below,
/// and its title, which opens and closes it.
private struct TickGroupHeader: View {
    @Environment(MonogroveTheme.self) private var theme

    let title: String
    /// The colour of its alert square, for a security problem.
    let tone: Severity?
    let total: Int
    let ticked: Int
    /// Nil when it can't be closed.
    let isOpen: Bool?
    let tick: () -> Void
    let toggleOpen: () -> Void

    var body: some View {
        HStack(spacing: 0) {
            TickAllButton(
                ticked: ticked, total: total, label: "All in \(title)", help: ticked == total ? "Clear this group" : "Tick this group", action: tick
            )
            Group {
                if let isOpen {
                    Button(action: toggleOpen) { name }
                        .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
                } else {
                    name.accessibilityElement(children: .ignore)
                }
            }
            .accessibilityLabel("\(title), \(ticked) of \(TextFormat.count(total, "package")) ticked")
            .accessibilityAddTraits(.isHeader)
        }
        .buttonStyle(.plain)
        .frame(height: MonogroveMetrics.Sidebar.headingHeight)
        .background(theme.hover)
        .overlay(alignment: .bottom) { Rectangle().fill(theme.lineStrong).frame(height: 1) }
        // Drawn above the bar, so it is out of sight when the bar is at the top.
        .overlay(alignment: .top) { Rectangle().fill(theme.lineStrong).frame(height: 1).offset(y: -1) }
        .padding(.horizontal, -MonogroveMetrics.Layout.edge)
    }

    private var name: some View {
        HStack(spacing: MonogroveMetrics.Layout.iconGap) {
            if let tone { SeverityGlyph(level: .alert, tone: tone) }
            Text(title)
                .font(MonogroveTypography.heading)
                .foregroundStyle(theme.ink)
            Text(ticked > 0 && ticked < total ? "\(ticked) of \(total)" : "\(total)")
                .font(MonogroveTypography.compactVersion)
                .foregroundStyle(theme.muted)
            Spacer(minLength: 0)
            if let isOpen {
                MonogroveIcon(name: "LucideChevronDown", size: 14)
                    .foregroundStyle(theme.muted)
                    .rotationEffect(.degrees(isOpen ? 0 : -90))
                    .padding(.trailing, -MonogroveMetrics.Layout.chevronInset)
            }
        }
        .padding(.trailing, MonogroveMetrics.Layout.edge)
        .frame(maxHeight: .infinity)
        .contentShape(Rectangle())
    }
}

/// A list to tick, headed by what ticking does.
private struct TickColumn<Accessory: View, Rows: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let title: String
    let total: Int
    let ticked: Int
    /// The rows on show, which are the ones the checkbox at the top changes.
    let visible: Int
    let visibleTicked: Int
    let noun: String
    @Binding var search: String
    let tickAll: () -> Void
    let clear: () -> Void
    @ViewBuilder let accessory: Accessory
    @ViewBuilder let rows: (ScrollViewProxy) -> Rows

    var body: some View {
        VStack(spacing: 0) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(title)
                    .font(MonogroveTypography.detailTitle)
                    .foregroundStyle(theme.ink)
                    .layoutPriority(1)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: 0)
                if total > 0 {
                    Text("\(ticked) of \(total)")
                        .font(MonogroveTypography.compactVersion)
                        .foregroundStyle(theme.muted)
                        .accessibilityLabel("\(ticked) of \(total) ticked")
                }
            }
            .lineLimit(1)
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.headerHeight)
            Divider()
            if total > 0 {
                HStack(spacing: 0) {
                    // Clears a part-ticked list, because ticking a thousand packages is rarely what's wanted.
                    TickAllButton(
                        ticked: visibleTicked, total: visible, label: "All \(noun) shown", help: visibleTicked > 0 ? "Clear all" : "Tick all",
                        action: visibleTicked > 0 ? clear : tickAll
                    )
                    FilterField(label: "Filter \(noun)", text: $search)
                    accessory
                        .padding(.leading, 8)
                }
                .padding(.trailing, MonogroveMetrics.Layout.edge)
                .frame(height: MonogroveMetrics.Layout.bandHeight)
                Divider()
            }
            ScrollViewReader { scroll in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 0, pinnedViews: .sectionHeaders) { rows(scroll) }
                        .padding(.horizontal, MonogroveMetrics.Layout.edge)
                        .padding(.bottom, MonogroveMetrics.Layout.listInset)
                }
            }
        }
        .background(theme.secondarySurface)
    }
}
