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
    /// Counts by rating, when there is no room for the packages' names.
    let countsSecurity: Bool
    let packages: [String]
    let updates: CGFloat
    /// The longest updates bar. Nil when only the number fits.
    let bar: CGFloat?
    /// The key to the bar's colours needs a wide column.
    let hasKey: Bool
    /// How many weeks of commits fit.
    let weeks: Int
    let commits: CGFloat
    let lastCommit: CGFloat

    init(width: CGFloat, isCompact: Bool, hasStars: Bool, packages: [String]) {
        self.hasStars = hasStars
        countsSecurity = isCompact
        hasKey = !isCompact && packages.isEmpty
        bar = isCompact ? nil : hasKey ? 132 : 64
        updates = isCompact ? 64 : hasKey ? 206 : 124
        weeks = isCompact ? 0 : hasKey ? 52 : 26
        commits = CGFloat(weeks) * CommitChart.step
        lastCommit = isCompact ? 96 : 100
        let minimumSecurity: CGFloat = isCompact ? 136 : 170
        let fixed = 2 * MonogroveMetrics.Layout.edge + MonogroveMetrics.Projects.minimumNameWidth
            + minimumSecurity + updates + commits + lastCommit
        let room = max(0, Int((width - fixed) / MonogroveMetrics.Projects.packageWidth))
        self.packages = Array(packages.prefix(room))
        // A wide window has room for more of the vulnerable packages' names.
        let spare = max(0, width - fixed - CGFloat(self.packages.count) * MonogroveMetrics.Projects.packageWidth)
        security = isCompact ? minimumSecurity : minimumSecurity + spare * 0.7
    }
}

private struct ProjectTable: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let coordinator: AppCoordinator
    let snapshot: Snapshot
    let isCompact: Bool

    private var state: ProjectsState { coordinator.projects }

    var body: some View {
        let scope = coordinator.projectScope
        let overview = ProjectOverview(
            snapshot: snapshot, scope: scope, query: state.search, sort: state.sort, descending: state.descending,
            holding: state.held
        )
        GeometryReader { geometry in
            let columns = ProjectColumns(width: geometry.size.width, isCompact: isCompact, hasStars: scope == .all, packages: overview.packages)
            VStack(spacing: 0) {
                ProjectTableHeader(coordinator: coordinator, overview: overview, columns: columns)
                Divider()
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
            LazyVStack(spacing: 0, pinnedViews: .sectionHeaders) {
                if overview.hiddenCritical > 0, overview.sections.first?.group != .critical {
                    hiddenNotice(overview.hiddenCritical)
                }
                ForEach(overview.sections) { section in
                    // Marks where the group starts, which its header doesn't while it is held at the top.
                    Color.clear.frame(height: 0).id(section.group.title)
                    Section {
                        if state.isOpen(section.group) {
                            rows(section, overview: overview, columns: columns)
                        }
                    } header: {
                        GroupHeading(
                            title: section.group.title, tone: section.group.tone, count: "\(section.rows.count)",
                            isOpen: state.isSearching ? nil : state.isOpen(section.group),
                            accessibilityLabel: "\(section.group.title), \(TextFormat.count(section.rows.count, "project"))",
                            toggle: { state.toggle(section.group) }
                        )
                        .padding(.leading, MonogroveMetrics.Layout.edge)
                        .modifier(GroupBar())
                        .geometryGroup()
                        .zIndex(2)
                    }
                }
            }
            .scrollTargetLayout()
            .padding(.bottom, MonogroveMetrics.Layout.edge)
            // Only after a scan. Sorting and filtering are immediate.
            .animation(reduceMotion ? nil : .smooth(duration: MonogroveMotion.regroupDuration), value: state.held.isEmpty)
        }
        .scrollPosition(id: Bindable(state).scrolledTo, anchor: .top)
    }

    @ViewBuilder
    private func rows(_ section: ProjectOverview.Section, overview: ProjectOverview, columns: ProjectColumns) -> some View {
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
            // Solid, and moved in one piece, to pass over other rows and under the headings.
            .transaction { $0.animation = nil }
            .background(theme.surface)
            .geometryGroup()
            .zIndex(1)
        }
        if showsNotice(after: section, overview) {
            hiddenNotice(overview.hiddenCritical)
        }
    }

    private func showsNotice(after section: ProjectOverview.Section, _ overview: ProjectOverview) -> Bool {
        section.group == .critical && overview.hiddenCritical > 0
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

    private func empty(scope: ProjectScope, overview: ProjectOverview) -> some View {
        EmptyNotice(title: state.isSearching ? "No projects match “\(state.search)”" : scope == .starred ? "No starred projects" : "No projects found") {
            if state.isSearching {
                Button("Clear filter") { state.search = "" }
            } else if scope == .starred {
                Button("Show all \(snapshot.repositories.count) projects") { state.chosenScope = .all }
            } else {
                Button("Choose projects folder…") { Task { await coordinator.chooseRoot() } }
            }
        }
    }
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
            VStack(alignment: .leading, spacing: 0) {
                sortButton("Updates", .updates)
                    .frame(height: 17)
                if columns.hasKey {
                    HStack(spacing: 10) {
                        key("Major", .major, UpdatesBar.major)
                        key("Minor", .minor, UpdatesBar.minor)
                        key("Patch", .patch, UpdatesBar.patch)
                    }
                    .frame(height: 18)
                }
            }
            .frame(width: columns.updates, alignment: columns.bar == nil ? .trailing : .leading)
            if columns.weeks > 0 {
                sortButton("Commits", .commits)
                    .frame(width: columns.commits, alignment: .leading)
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

    /// Says what a colour in the updates bars means, and sorts by it.
    private func key(_ title: String, _ sort: ProjectSort, _ strength: Double) -> some View {
        let isSorted = state.sort == sort
        return Button { state.sort(by: sort) } label: {
            HStack(spacing: 4) {
                RoundedRectangle(cornerRadius: UpdatesBar.radius)
                    .fill(theme.accent.opacity(strength))
                    .frame(width: UpdatesBar.height, height: UpdatesBar.height)
                Text(title)
                    .font(MonogroveTypography.compactVersion)
                    .foregroundStyle(isSorted ? theme.ink : theme.muted)
                if isSorted { arrow }
            }
            .frame(maxHeight: .infinity)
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
                    updates
                    if columns.weeks > 0 {
                        CommitChart(weeks: (row.repository.weeklyCommits ?? []).suffix(columns.weeks))
                            .frame(width: columns.commits, height: MonogroveMetrics.Projects.chartHeight)
                            .contentShape(Rectangle())
                            .help(row.commits.map { "\(TextFormat.count($0, "commit")) in the last year" } ?? "")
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
        if let level = row.worstVulnerability, let counts = row.security {
            HStack(spacing: 6) {
                SeverityGlyph(level: .alert, tone: level.tone)
                if columns.countsSecurity {
                    Text(counts)
                        .foregroundStyle(theme.ink)
                } else {
                    let names = row.vulnerable(fitting: Int((columns.security - 60) / 6.5))
                    let more = row.vulnerable.count - names.count
                    Text(names.joined(separator: ", "))
                        .foregroundStyle(theme.ink)
                    if more > 0 {
                        Text("+\(more)")
                            .foregroundStyle(theme.muted)
                            .layoutPriority(1)
                    }
                }
            }
            .padding(.trailing, 12)
            .help("\(counts)\n\(row.vulnerable.joined(separator: ", "))")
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

    @ViewBuilder
    private var updates: some View {
        let total = row.repository.updates.count
        let number = Text("\(total)").foregroundStyle(total == 0 ? theme.muted : theme.ink)
        if let bar = columns.bar {
            HStack(spacing: 10) {
                number.frame(width: MonogroveMetrics.Projects.updatesNumberWidth, alignment: .trailing)
                UpdatesBar(row: row, most: overview.mostUpdates, longest: bar)
                Spacer(minLength: 0)
            }
            .frame(width: columns.updates)
            .contentShape(Rectangle())
            .help(row.updatesBySize)
        } else {
            number.frame(width: columns.updates, alignment: .trailing)
        }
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
            row.commits.map { "\(TextFormat.count($0, "commit")) in the last year" },
            "Last commit \(lastCommit)"
        ].compactMap(\.self).joined(separator: ", ")
    }
}

/// How far behind a project is, split into security problems and the sizes of the
/// other updates.
private struct UpdatesBar: View {
    @Environment(MonogroveTheme.self) private var theme

    static let height: CGFloat = 8
    static let radius: CGFloat = 2
    /// How strong the accent is for each size.
    static let major = 1.0, minor = 0.5, patch = 0.22

    let row: ProjectRow
    /// The most updates any project has.
    let most: Int
    let longest: CGFloat

    var body: some View {
        let total = row.repository.updates.count
        // One project can have ten times the usual number, so the length grows with
        // the square root. Otherwise its bar would leave the rest as slivers.
        let length = longest * (CGFloat(total) / CGFloat(max(most, 1))).squareRoot()
        let parts = parts
        Canvas { context, size in
            context.clip(to: Path(roundedRect: CGRect(origin: .zero, size: size), cornerRadius: Self.radius))
            var x: CGFloat = 0
            for (index, part) in parts.enumerated() {
                let width = size.width * CGFloat(part.count) / CGFloat(total)
                let gap: CGFloat = index == parts.count - 1 ? 0 : 1
                context.fill(Path(CGRect(x: x, y: 0, width: max(1, width - gap), height: size.height)), with: .color(part.color))
                x += width
            }
        }
        .frame(width: length, height: Self.height)
        .accessibilityHidden(true)
    }

    private var parts: [(count: Int, color: Color)] {
        let security = row.counts.filter { $0.key.isVulnerability }.values.reduce(0, +)
        return [
            (security, theme.severityGraphic(row.worstVulnerability?.tone ?? .unknown)),
            (row.counts[.major] ?? 0, theme.accent.opacity(Self.major)),
            (row.counts[.minor] ?? 0, theme.accent.opacity(Self.minor)),
            (row.counts[.patch] ?? 0, theme.accent.opacity(Self.patch)),
            (row.counts[.unknown] ?? 0, theme.line)
        ].filter { $0.0 > 0 }
    }
}

/// Commits each week. The busiest week fills the height, unless even that was quiet.
private struct CommitChart: View {
    @Environment(MonogroveTheme.self) private var theme

    static let step: CGFloat = 3
    private static let quiet = 10

    let weeks: ArraySlice<Int>

    var body: some View {
        Canvas { context, size in
            let most = CGFloat(max(weeks.max() ?? 0, Self.quiet))
            for (index, count) in weeks.enumerated() {
                let height = count == 0 ? 1 : max(2, size.height * CGFloat(count) / most)
                let bar = CGRect(x: CGFloat(index) * Self.step, y: size.height - height, width: Self.step - 1, height: height)
                context.fill(Path(bar), with: .color(count == 0 ? theme.lineStrong : theme.mutedSoft))
            }
        }
        .accessibilityHidden(true)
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
