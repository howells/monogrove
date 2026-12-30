import SwiftUI

/// Every project and what it has to update, with the open one beside the list.
struct ProjectsView: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let coordinator: AppCoordinator

    var body: some View {
        if let snapshot = coordinator.workspace.snapshot {
            let open = coordinator.openRepository
            HStack(spacing: 0) {
                ProjectTable(coordinator: coordinator, snapshot: snapshot, isCompact: open != nil)
                if let open {
                    ProjectPanel(coordinator: coordinator, repository: open, starredPackages: snapshot.starredPackages)
                        .frame(width: MonogroveMetrics.Workspace.inspectorWidth)
                        .overlay(alignment: .leading) { WorkspaceSeparator() }
                        .transition(reduceMotion ? .opacity : .move(edge: .trailing).combined(with: .opacity))
                }
            }
            .clipped()
            .animation(reduceMotion ? .easeOut(duration: 0.12) : .snappy(duration: 0.28), value: open == nil)
            .onExitCommand(perform: coordinator.projects.close)
        }
    }
}

struct ProjectScopePicker: View {
    let coordinator: AppCoordinator

    var body: some View {
        let repositories = coordinator.workspace.snapshot?.repositories ?? []
        let starred = repositories.count { $0.mark == .starred }
        MonogroveTabs(
            accessibilityLabel: "Projects shown",
            options: [
                (title: starred == 0 ? "Starred projects" : TextFormat.count(starred, "starred project"), value: ProjectScope.starred),
                (title: "All \(repositories.count)", value: .all)
            ],
            selection: Binding(get: { coordinator.projectScope }, set: coordinator.chooseScope)
        )
    }
}

/// The columns that fit, and their widths.
private struct ProjectColumns {
    let hasStars: Bool
    let security: CGFloat
    let packages: [String]
    /// Starred packages there was no room for.
    let hidden: Int
    /// With no starred package, the updates are split by size instead.
    let splitsUpdates: Bool
    let count: CGFloat
    let lastCommit: CGFloat

    init(width: CGFloat, isCompact: Bool, hasStars: Bool, packages: [String]) {
        self.hasStars = hasStars
        splitsUpdates = packages.isEmpty
        security = isCompact || !packages.isEmpty ? 136 : 200
        count = isCompact || !packages.isEmpty ? 64 : 90
        lastCommit = isCompact ? 96 : 120
        let fixed = 2 * MonogroveMetrics.Layout.edge + MonogroveMetrics.Projects.minimumNameWidth
            + security + count + lastCommit
        let room = max(0, Int((width - fixed) / MonogroveMetrics.Projects.packageWidth))
        self.packages = Array(packages.prefix(room))
        hidden = packages.count - self.packages.count
    }
}

private struct ProjectTable: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    let snapshot: Snapshot
    let isCompact: Bool

    private var state: ProjectsState { coordinator.projects }

    var body: some View {
        let scope = coordinator.projectScope
        let overview = ProjectOverview(
            snapshot: snapshot, scope: scope, query: state.search, sort: state.sort, descending: state.descending
        )
        GeometryReader { geometry in
            let columns = ProjectColumns(width: geometry.size.width, isCompact: isCompact, hasStars: scope == .all, packages: overview.packages)
            VStack(spacing: 0) {
                ProjectTableHeader(coordinator: coordinator, overview: overview, columns: columns)
                Divider()
                if overview.starredCount == 0, scope == .all {
                    starHint
                }
                if overview.sections.isEmpty {
                    empty(scope: scope, overview: overview)
                } else {
                    rows(overview, columns: columns)
                }
            }
        }
        .background(theme.surface)
    }

    private func rows(_ overview: ProjectOverview, columns: ProjectColumns) -> some View {
        ScrollView {
            LazyVStack(spacing: 0) {
                if overview.hiddenCritical > 0, overview.sections.first?.group != .critical {
                    hiddenNotice(overview.hiddenCritical)
                }
                ForEach(overview.sections) { section in
                    heading(section)
                        .padding(.top, section.id == overview.sections.first?.id ? 0 : MonogroveMetrics.Layout.edge)
                    ForEach(section.rows) { row in
                        ProjectRowView(
                            row: row,
                            overview: overview,
                            columns: columns,
                            isOpen: row.id == state.selectedPath,
                            hasLine: row.id != section.rows.last?.id || showsNotice(after: section, overview),
                            open: {
                                if row.id == state.selectedPath { state.close() } else {
                                    state.open(row.repository, starredPackages: snapshot.starredPackages)
                                }
                            },
                            star: {
                                Task { await coordinator.mark(row.repository, as: row.repository.mark == .starred ? nil : .starred) }
                            }
                        )
                    }
                    if showsNotice(after: section, overview) {
                        hiddenNotice(overview.hiddenCritical)
                    }
                }
            }
            .scrollTargetLayout()
            .padding(.bottom, MonogroveMetrics.Layout.edge)
        }
        .scrollPosition(id: Bindable(state).scrolledTo, anchor: .top)
    }

    private func showsNotice(after section: ProjectOverview.Section, _ overview: ProjectOverview) -> Bool {
        section.group == .critical && overview.hiddenCritical > 0
    }

    private func heading(_ section: ProjectOverview.Section) -> some View {
        HStack(spacing: 8) {
            Text(section.group.title)
                .foregroundStyle(theme.ink)
            Text("\(section.rows.count)")
                .font(MonogroveTypography.version)
                .foregroundStyle(theme.muted)
            Spacer()
        }
        .font(MonogroveTypography.heading)
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.top, 12)
        .padding(.bottom, 6)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }

    private func hiddenNotice(_ count: Int) -> some View {
        HStack(spacing: 12) {
            Text(count == 1
                ? "1 project you haven’t starred also has critical issues"
                : "\(count) projects you haven’t starred also have critical issues")
                .foregroundStyle(theme.muted)
            Button("Show all \(snapshot.repositories.count) projects") { state.chosenScope = .all }
                .buttonStyle(.plain)
                .foregroundStyle(theme.accentInk)
            Spacer(minLength: 0)
        }
        .font(MonogroveTypography.reading)
        .lineLimit(1)
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Projects.rowHeight)
    }

    private var starHint: some View {
        HStack(spacing: 10) {
            StarIcon(isOn: true)
            Text("Star the projects you look after to see them on their own.")
                .font(MonogroveTypography.body)
                .foregroundStyle(theme.ink)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Projects.noticeHeight)
        .background(theme.accentSoft)
        .accessibilityElement(children: .combine)
    }

    private func empty(scope: ProjectScope, overview: ProjectOverview) -> some View {
        ContentUnavailableView {
            Text(isSearching ? "No projects match “\(state.search)”" : scope == .starred ? "No starred projects" : "No projects found")
                .font(MonogroveTypography.detailTitle)
        } actions: {
            if isSearching {
                Button("Clear filter") { state.search = "" }
                    .buttonStyle(MonogroveButtonStyle())
            } else if scope == .starred {
                Button("Show all \(snapshot.repositories.count) projects") { state.chosenScope = .all }
                    .buttonStyle(MonogroveButtonStyle())
            } else {
                Button("Choose projects folder…") { Task { await coordinator.chooseRoot() } }
                    .buttonStyle(MonogroveButtonStyle())
            }
        }
        .frame(maxHeight: .infinity)
    }

    private var isSearching: Bool { !state.search.trimmingCharacters(in: .whitespaces).isEmpty }
}

private struct ProjectTableHeader: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    let overview: ProjectOverview
    let columns: ProjectColumns

    private var state: ProjectsState { coordinator.projects }

    var body: some View {
        HStack(spacing: 0) {
            FilterField(label: "Filter projects", text: Bindable(state).search)
                .frame(maxWidth: .infinity)
            sortButton("Security", .security)
                .frame(width: columns.security, alignment: .leading)
            ForEach(columns.packages, id: \.self) { package in
                packageHeader(package)
                    .frame(width: MonogroveMetrics.Projects.packageWidth, alignment: .leading)
            }
            if columns.splitsUpdates {
                sortButton("Major", .major, isNumber: true)
                    .frame(width: columns.count, alignment: .trailing)
                sortButton("Minor", .minor, isNumber: true)
                    .frame(width: columns.count, alignment: .trailing)
                sortButton("Patch", .patch, isNumber: true)
                    .frame(width: columns.count, alignment: .trailing)
            } else {
                sortButton("Updates", .updates, isNumber: true)
                    .frame(width: columns.count, alignment: .trailing)
            }
            sortButton("Last commit", .lastCommit, isNumber: true)
                .frame(width: columns.lastCommit, alignment: .trailing)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.headerHeight)
    }

    private func sortButton(_ title: String, _ sort: ProjectSort, isNumber: Bool = false) -> some View {
        let isSorted = state.sort == sort
        return Button { state.sort(by: sort) } label: {
            HStack(spacing: 2) {
                if isNumber, isSorted { arrow }
                Text(title)
                    .truncationMode(.middle)
                if !isNumber, isSorted { arrow }
            }
            .font(MonogroveTypography.heading)
            .foregroundStyle(theme.ink)
            .lineLimit(1)
            .frame(minHeight: MonogroveMetrics.Control.minimumHitRegion)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("Sort by \(title)")
        .accessibilityLabel("Sort by \(title)")
        .accessibilityValue(isSorted ? (state.descending ? "Descending" : "Ascending") : "")
    }

    private var arrow: some View {
        MonogroveIcon(name: "LucideChevronDown", size: 12)
            .rotationEffect(.degrees(state.descending ? 0 : 180))
    }

    private func packageHeader(_ package: String) -> some View {
        let behind = overview.behind[package, default: 0]
        return VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 6) {
                StarIcon(isOn: true)
                sortButton(package, .package(package))
                    .frame(height: 17)
            }
            Group {
                if behind > 0 {
                    Button("\(behind) behind ›") {
                        coordinator.openPackage(package, from: ReturnPoint(pane: .projects, title: "Projects"))
                    }
                    .buttonStyle(.plain)
                    .foregroundStyle(theme.accentInk)
                    .accessibilityLabel("\(package), \(TextFormat.count(behind, "project")) behind. Show package")
                } else {
                    Text("Up to date")
                        .foregroundStyle(theme.muted)
                }
            }
            .font(MonogroveTypography.compactVersion)
            .padding(.leading, MonogroveMetrics.Projects.packageInset)
            .frame(height: 18)
        }
        .padding(.trailing, 8)
        .help(package)
    }
}

private struct ProjectRowView: View {
    @Environment(MonogroveTheme.self) private var theme
    @State private var isHovered = false

    let row: ProjectRow
    let overview: ProjectOverview
    let columns: ProjectColumns
    let isOpen: Bool
    let hasLine: Bool
    let open: () -> Void
    let star: () -> Void

    var body: some View {
        HStack(spacing: 0) {
            if columns.hasStars {
                StarButton(name: row.repository.name, isOn: row.repository.mark == .starred, action: star)
                    .padding(.leading, -5)
                    .padding(.trailing, 5)
            }
            Button(action: open) {
                HStack(spacing: 0) {
                    Text(row.repository.name)
                        .font(MonogroveTypography.reading)
                        .foregroundStyle(theme.ink)
                        .truncationMode(.middle)
                        .padding(.trailing, 12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .help(row.repository.name)
                    cell(width: columns.security) { security }
                    ForEach(columns.packages, id: \.self) { package in
                        cell(width: MonogroveMetrics.Projects.packageWidth) {
                            standing(on: package)
                                .padding(.leading, MonogroveMetrics.Projects.packageInset)
                        }
                    }
                    if columns.splitsUpdates {
                        count(row.counts[.major] ?? 0)
                        count(row.counts[.minor] ?? 0)
                        count(row.counts[.patch] ?? 0)
                    } else {
                        count(row.repository.updates.count)
                    }
                    Text(lastCommit)
                        .foregroundStyle(theme.muted)
                        .frame(width: columns.lastCommit, alignment: .trailing)
                }
                .font(MonogroveTypography.compactVersion)
                .lineLimit(1)
                .frame(height: MonogroveMetrics.Projects.highlightHeight)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(accessibilityLabel)
            .accessibilityAddTraits(isOpen ? .isSelected : [])
        }
        .padding(.horizontal, MonogroveMetrics.Layout.outset)
        .background(
            isOpen ? theme.selection : isHovered ? theme.hover : .clear,
            in: RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius)
        )
        .padding(.horizontal, MonogroveMetrics.Layout.edge - MonogroveMetrics.Layout.outset)
        .frame(height: MonogroveMetrics.Projects.rowHeight)
        .overlay(alignment: .bottom) {
            if hasLine, !isOpen, !isHovered {
                Rectangle()
                    .fill(theme.line)
                    .frame(height: 1)
                    .padding(.horizontal, MonogroveMetrics.Layout.edge)
            }
        }
        .onHover { isHovered = $0 }
    }

    /// Keeps a column's width when a project has nothing to show in it.
    private func cell(width: CGFloat, @ViewBuilder content: () -> some View) -> some View {
        HStack(spacing: 0) {
            content()
            Spacer(minLength: 0)
        }
        .frame(width: width)
    }

    @ViewBuilder
    private var security: some View {
        if let level = row.worstVulnerability, let text = row.security {
            HStack(spacing: 6) {
                SeverityGlyph(level: .alert, tone: level.tone)
                Text(text)
                    .foregroundStyle(theme.ink)
            }
        } else if let gaps = row.repository.securityGaps {
            Text("Not fully checked")
                .foregroundStyle(theme.muted)
                .help(gaps.joined(separator: "\n"))
        }
    }

    @ViewBuilder
    private func standing(on package: String) -> some View {
        if let standing = overview.standing(of: package, in: row.repository) {
            HStack(spacing: 4) {
                Text(standing.version)
                    .foregroundStyle(standing.level == nil ? theme.muted : theme.ink)
                    .frame(minWidth: MonogroveMetrics.Projects.versionWidth - 4, alignment: .leading)
                if let level = standing.level {
                    Text(level.title)
                        .foregroundStyle(level >= .major ? theme.ink : theme.muted)
                }
            }
        }
    }

    private func count(_ value: Int) -> some View {
        Text("\(value)")
            .foregroundStyle(theme.muted)
            .frame(width: columns.count, alignment: .trailing)
    }

    private var lastCommit: String {
        guard row.repository.inGit else { return "Not in Git" }
        return row.repository.lastCommit.map { CommitAge.text($0) } ?? "Unknown"
    }

    private var accessibilityLabel: String {
        [
            row.repository.name,
            row.security ?? (row.repository.securityGaps == nil ? "No security problems" : "Not fully checked for security problems"),
            TextFormat.count(row.repository.updates.count, "update"),
            "Last commit \(lastCommit)"
        ].joined(separator: ", ")
    }
}

struct StarIcon: View {
    @Environment(MonogroveTheme.self) private var theme

    let isOn: Bool
    var size: CGFloat = 14

    var body: some View {
        MonogroveIcon(name: isOn ? "LucideStarFilled" : "LucideStar", size: size)
            .foregroundStyle(isOn ? theme.accent : theme.mutedSoft)
    }
}

struct StarButton: View {
    let name: String
    let isOn: Bool
    var size: CGFloat = 14
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            StarIcon(isOn: isOn, size: size)
                .frame(width: MonogroveMetrics.Control.minimumHitRegion, height: MonogroveMetrics.Control.minimumHitRegion)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(isOn ? "Remove star" : "Star \(name)")
        .accessibilityLabel(isOn ? "Remove star from \(name)" : "Star \(name)")
    }
}
