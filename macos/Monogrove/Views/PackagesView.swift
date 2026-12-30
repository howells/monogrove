import SwiftUI

/// Every package to update, the chosen one's page and, once asked for, a preview
/// of its update.
struct PackagesView: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let coordinator: AppCoordinator

    var body: some View {
        let showsPreview = coordinator.update.hasContent
        HStack(spacing: 0) {
            PackageSidebar(coordinator: coordinator)
                .frame(width: MonogroveMetrics.Workspace.sidebarWidth)
                .overlay(alignment: .trailing) { WorkspaceSeparator() }
            Group {
                if let page = coordinator.packagePage {
                    PackagePageView(coordinator: coordinator, page: page)
                        .id(page.name)
                } else {
                    ContentUnavailableView("No package selected", image: "LucideSearch")
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(theme.surface)
            if showsPreview {
                UpdatePanel(coordinator: coordinator, package: coordinator.packages.selected)
                    .frame(width: MonogroveMetrics.Workspace.inspectorWidth)
                    .overlay(alignment: .leading) { WorkspaceSeparator() }
                    .transition(reduceMotion ? .opacity : .move(edge: .trailing).combined(with: .opacity))
            }
        }
        .clipped()
        .animation(reduceMotion ? .easeOut(duration: 0.12) : .snappy(duration: 0.28), value: showsPreview)
    }
}

// MARK: - List

private struct PackageSidebar: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator

    private var state: PackagesState { coordinator.packages }

    var body: some View {
        let overview = coordinator.packageOverview
        let sections = overview?.sections ?? []
        let counts = overview?.counts ?? [:]
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                FilterField(label: "Filter packages", text: Bindable(state).search)
                QuietMenu(
                    accessibilityLabel: "Packages shown",
                    options: PackageFilter.allCases.map { (title: $0.title, value: $0) },
                    selection: Binding(get: { state.filter }, set: coordinator.showPackages),
                    counts: counts
                )
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.headerHeight)
            Divider()
            if sections.isEmpty {
                empty
            } else {
                PackageTableView(sections: sections, selected: state.selected, select: coordinator.selectPackage)
            }
            Divider()
            footer(counts)
        }
        .background(theme.secondarySurface)
    }

    private var isSearching: Bool { !state.search.trimmingCharacters(in: .whitespaces).isEmpty }

    private var empty: some View {
        ContentUnavailableView {
            Text(isSearching ? "No packages match “\(state.search)”" : emptyTitle)
                .font(MonogroveTypography.sectionTitle)
        } actions: {
            if isSearching {
                Button("Clear filter") { state.search = "" }
                    .buttonStyle(MonogroveButtonStyle())
            } else if state.filter != .all {
                Button("Show all packages") { coordinator.showPackages(.all) }
                    .buttonStyle(MonogroveButtonStyle())
            }
        }
        .frame(maxHeight: .infinity)
    }

    private var emptyTitle: String {
        switch state.filter {
        case .behind: "Every package is up to date"
        case .worthReplacing: "Nothing worth replacing"
        case .skipped: "No skipped versions"
        case .all: "No packages found"
        }
    }

    private func footer(_ counts: [PackageFilter: Int]) -> some View {
        let shown = counts[state.filter] ?? 0
        let skipped = counts[.skipped] ?? 0
        return HStack {
            Text(summary(shown))
                .foregroundStyle(theme.muted)
            Spacer()
            if state.filter == .behind, skipped > 0 {
                Button("\(skipped) skipped") { coordinator.showPackages(.skipped) }
                    .buttonStyle(.plain)
                    .foregroundStyle(theme.accentInk)
                    .accessibilityLabel("Show \(TextFormat.count(skipped, "skipped version"))")
            }
        }
        .font(MonogroveTypography.compactVersion)
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.footerHeight)
    }

    private func summary(_ count: Int) -> String {
        switch state.filter {
        case .behind: "\(TextFormat.count(count, "package")) behind"
        case .worthReplacing: "\(TextFormat.count(count, "package")) worth replacing"
        case .skipped: TextFormat.count(count, "skipped version")
        case .all: TextFormat.count(count, "package")
        }
    }
}

// MARK: - Page

private struct PackagePageView: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    let page: PackagePage
    @State private var expanded: Set<String> = []
    @State private var showsEveryAdvisory = false

    var body: some View {
        let strategy = coordinator.strategy(for: page)
        let ticked = coordinator.tickedProjects(on: page)
        VStack(spacing: 0) {
            // Beside a preview in a small window there is only room for the version.
            ViewThatFits(in: .horizontal) {
                header(strategy: strategy, ticked: ticked, isNarrow: false)
                header(strategy: strategy, ticked: ticked, isNarrow: true)
            }
            Divider()
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    VStack(alignment: .leading, spacing: 18) {
                        problems
                        news(strategy)
                        replacements
                        installer
                        gaps
                    }
                    ForEach(page.versions) { version in
                        group(version, strategy: strategy, ticked: ticked)
                    }
                }
                .padding(.horizontal, MonogroveMetrics.Layout.edge)
                .padding(.vertical, 22)
            }
            .disabled(coordinator.update.isExecuting)
        }
    }

    // MARK: Header

    private func header(strategy: UpdateStrategy, ticked: Set<String>, isNarrow: Bool) -> some View {
        HStack(spacing: 8) {
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 4) {
                    Text(page.name)
                        .font(MonogroveTypography.detailTitle)
                        .foregroundStyle(theme.ink)
                        .truncationMode(.middle)
                        .textSelection(.enabled)
                    StarButton(name: page.name, isOn: isStarred, size: 14) {
                        Task { await coordinator.star(package: page.name, !isStarred) }
                    }
                    .frame(height: 18)
                }
                Text(standing)
                    .font(MonogroveTypography.compactVersion)
                    .foregroundStyle(theme.muted)
            }
            .lineLimit(1)
            Spacer(minLength: 8)
            if !page.strategies.isEmpty {
                versionMenu(strategy, title: isNarrow ? page.shortTitle(of: strategy) : page.title(of: strategy))
            }
            let canPreview = !page.strategies.isEmpty
            // Ticks are kept by workspace, and the page counts projects.
            let count = Set(page.versions.flatMap(\.places).filter { !ticked.isDisjoint(with: $0.projects) }.map(\.path)).count
            if canTickAny(strategy) {
                Button { coordinator.writePackagePrompt(page) } label: { label("Write prompt", count: count) }
                .buttonStyle(MonogroveButtonStyle(kind: canPreview ? .secondary : .primary))
                .disabled(ticked.isEmpty)
                .help("Write a prompt for your coding agent")
            }
            if canPreview, !coordinator.update.hasContent {
                Button { Task { await coordinator.previewUpdate() } } label: { label("Preview update", count: count) }
                .buttonStyle(MonogroveButtonStyle(kind: .primary))
                .disabled(ticked.isEmpty || coordinator.workspace.phase != .ready)
                .help("See the commands first. Nothing changes yet.")
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.headerHeight)
    }

    private var isStarred: Bool {
        coordinator.workspace.snapshot?.starredPackages.contains(page.name) == true
    }

    private var standing: String {
        let projects = TextFormat.count(page.projectCount, "project")
        if page.isSkipped { return "Skipped in \(projects)" }
        if page.behindCount > 0 { return "\(page.behindCount) of \(projects) \(page.projectCount == 1 ? "is" : "are") behind" }
        return page.versions.contains(where: \.isUnknown) ? "Used in \(projects)" : "Up to date in \(projects)"
    }

    private func canTickAny(_ strategy: UpdateStrategy) -> Bool { !page.eligible(for: strategy).isEmpty }

    private func label(_ title: String, count: Int) -> some View {
        HStack(spacing: 8) {
            Text(title)
            if count > 0 {
                Text("\(count)")
                    .monospacedDigit()
                    .opacity(0.75)
            }
        }
    }

    private func versionMenu(_ strategy: UpdateStrategy, title: String) -> some View {
        Menu {
            Picker("Update to", selection: Binding(get: { strategy }, set: coordinator.chooseStrategy)) {
                ForEach(page.strategies, id: \.self) { Text(page.title(of: $0)).tag($0) }
            }
            .pickerStyle(.inline)
            .labelsHidden()
        } label: {
            HStack(spacing: 6) {
                Text(title)
                    .monospacedDigit()
                MonogroveIcon(name: "LucideChevronDown", size: 14)
                    .foregroundStyle(theme.muted)
                    .padding(.trailing, -MonogroveMetrics.Layout.chevronInset)
            }
        }
        .menuStyle(.button)
        .buttonStyle(MonogroveButtonStyle())
        .menuIndicator(.hidden)
        .fixedSize()
        .disabled(coordinator.update.isExecuting)
        .accessibilityLabel("Update to")
        .accessibilityValue(page.title(of: strategy))
    }

    // MARK: What is wrong, and what is new

    @ViewBuilder
    private var problems: some View {
        let advisories = page.advisories
        if let level = page.level, let worst = advisories.first {
            VStack(alignment: .leading, spacing: 6) {
                title("\(level.title): \(worst.summary)", font: MonogroveTypography.detailTitle) {
                    SeverityGlyph(level: .alert, tone: level.tone)
                }
                HStack(spacing: 16) {
                    Text(fixSummary)
                        .font(MonogroveTypography.reading)
                        .foregroundStyle(theme.secondaryInk)
                    advisoryLink(worst)
                }
                let others = advisories.dropFirst()
                ForEach(showsEveryAdvisory ? others : others.prefix(2)) { advisory in
                    HStack(alignment: .firstTextBaseline, spacing: MonogroveMetrics.Layout.iconGap) {
                        SeverityGlyph(level: .alert, tone: UpdateLevel(advisory: advisory.severity).tone)
                            .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 2 }
                        Text(advisory.summary)
                            .font(MonogroveTypography.reading)
                            .foregroundStyle(theme.secondaryInk)
                            .fixedSize(horizontal: false, vertical: true)
                        advisoryLink(advisory)
                    }
                    .accessibilityElement(children: .contain)
                }
                if others.count > 2, !showsEveryAdvisory {
                    textButton("Show \(others.count - 2) more") { showsEveryAdvisory = true }
                }
            }
        }
    }

    private var fixSummary: String {
        let fixes = page.fixes
        if fixes.isEmpty { return "No fixed version yet." }
        return "Fixed in \(fixes.formatted(.list(type: .and)))."
    }

    @ViewBuilder
    private func advisoryLink(_ advisory: ReviewAdvisory) -> some View {
        if let url = advisory.url {
            externalLink(advisory.id) { coordinator.openApprovedURL(url, advisory: true) }
        }
    }

    @ViewBuilder
    private func news(_ strategy: UpdateStrategy) -> some View {
        if let release = page.release, page.isSkipped || strategy != .security {
            VStack(alignment: .leading, spacing: 6) {
                title(page.isSkipped ? "You skipped \(release.version)" : "New in \(release.version)", font: MonogroveTypography.detailTitle)
                if page.isSkipped {
                    paragraph("It won’t be listed as behind until a newer version comes out.")
                } else if let excerpt = release.excerpt {
                    paragraph(excerpt)
                        .lineLimit(8)
                }
                HStack(spacing: 16) {
                    if let source = release.source {
                        externalLink("Release notes") { coordinator.openApprovedURL(source) }
                    }
                    textButton(page.isSkipped ? "Stop skipping" : "Skip \(release.version) in every project") {
                        Task { await coordinator.skip(release, !page.isSkipped) }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var replacements: some View {
        let guidance = coordinator.guidance(for: page.name)
        ForEach(guidance.shown) { note in
            VStack(alignment: .leading, spacing: 6) {
                title("Worth replacing", font: MonogroveTypography.sectionTitle) {
                    MonogroveIcon(name: "LucideLightbulb", size: MonogroveMetrics.Layout.iconColumn)
                        .foregroundStyle(theme.muted)
                }
                paragraph("\(note.reason) \(note.whenToIgnore)")
                textButton("Hide this") { coordinator.dismissGuidance(note.id) }
            }
        }
        if !guidance.hidden.isEmpty {
            textButton("Show why it could be replaced") { guidance.hidden.map(\.id).forEach(coordinator.restoreGuidance) }
        }
    }

    @ViewBuilder
    private var installer: some View {
        if !page.isListed, !page.installers.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                title("Installed by \(page.installers.formatted(.list(type: .and)))", font: MonogroveTypography.sectionTitle)
                paragraph("None of your projects list it themselves, so an update may have to change \(page.installers.count == 1 ? page.installers[0] : "those packages") too.")
            }
        }
    }

    @ViewBuilder
    private var gaps: some View {
        if !page.unchecked.isEmpty {
            let isPrivate = page.unchecked.contains { $0.advisory.status == "skipped" }
            let reasons = Set(page.unchecked.flatMap { check in
                [check.registry, check.advisory].filter { $0.status != "checked" }.compactMap(\.reason)
            }).sorted()
            VStack(alignment: .leading, spacing: 6) {
                title("Not fully checked", font: MonogroveTypography.sectionTitle)
                paragraph(reasons.isEmpty ? "Rescan to check it again." : reasons.map(TextFormat.sentence).joined(separator: " "))
                if isPrivate {
                    textButton("Look it up on OSV.dev") {
                        Task { await coordinator.setAdvisoryPermission(page.registryName, allowed: true) }
                    }
                    .help("Sends this package’s name to OSV.dev to check it for security problems")
                }
            }
        }
    }

    private func title(_ text: String, font: Font, @ViewBuilder icon: () -> some View = { EmptyView() }) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: MonogroveMetrics.Layout.iconGap) {
            icon()
                .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 2 }
                .accessibilityHidden(true)
            Text(text)
                .font(font)
                .foregroundStyle(theme.ink)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
        .frame(maxWidth: MonogroveMetrics.Packages.readingWidth, alignment: .leading)
        .accessibilityAddTraits(.isHeader)
    }

    private func paragraph(_ text: String) -> some View {
        Text(text)
            .font(MonogroveTypography.reading)
            .foregroundStyle(theme.secondaryInk)
            .lineSpacing(4)
            .textSelection(.enabled)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: MonogroveMetrics.Packages.readingWidth, alignment: .leading)
    }

    private func textButton(_ title: String, action: @escaping () -> Void) -> some View {
        Button(title, action: action)
            .buttonStyle(.plain)
            .font(MonogroveTypography.body)
            .foregroundStyle(theme.accentInk)
    }

    private func externalLink(_ title: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 5) {
                Text(title)
                MonogroveIcon(name: "LucideExternalLink", size: 11)
            }
            .font(MonogroveTypography.body)
            .foregroundStyle(theme.accentInk)
        }
        .buttonStyle(.plain)
        .fixedSize()
        .accessibilityAddTraits(.isLink)
    }

    // MARK: Projects by version

    @ViewBuilder
    private func group(_ version: PackagePage.Version, strategy: UpdateStrategy, ticked: Set<String>) -> some View {
        let choices = version.places.filter { page.canTick(version, $0, with: strategy) }.flatMap(\.projects)
        let isOpen = !choices.isEmpty || expanded.contains(version.version)
        let change = page.change(for: version, with: strategy)
        let count = TextFormat.count(version.places.count, "project")
        Button {
            if choices.isEmpty { expanded.formSymmetricDifference([version.version]) } else { coordinator.toggleProjects(choices) }
        } label: {
            HStack(spacing: 12) {
                if choices.isEmpty {
                    MonogroveIcon(name: "LucideChevronRight", size: 14)
                        .foregroundStyle(theme.muted)
                        .rotationEffect(.degrees(isOpen ? 90 : 0))
                        .frame(width: MonogroveMetrics.Control.checkboxSize)
                } else {
                    MonogroveCheckbox(isOn: ticked.isSuperset(of: choices), isMixed: !ticked.isDisjoint(with: choices))
                }
                Text("On \(version.version)")
                    .font(MonogroveTypography.sectionTitle.monospacedDigit())
                    .foregroundStyle(theme.ink)
                    .frame(minWidth: MonogroveMetrics.Packages.versionWidth, alignment: .leading)
                Text(change)
                    .foregroundStyle(theme.muted)
                Spacer(minLength: 12)
                Text(count)
                    .monospacedDigit()
                    .foregroundStyle(theme.muted)
            }
            .font(MonogroveTypography.compact)
            .lineLimit(1)
            .frame(height: MonogroveMetrics.Packages.groupHeight)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .overlay(alignment: .bottom) { Rectangle().fill(theme.line).frame(height: 1) }
        .padding(.top, 18)
        .accessibilityLabel("Version \(version.version), \(change), \(count)")
        .accessibilityValue(choices.isEmpty ? (isOpen ? "Expanded" : "Collapsed") : tickValue(choices, ticked))
        if isOpen {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: MonogroveMetrics.Packages.placeWidth), spacing: 0, alignment: .leading)], spacing: 0) {
                ForEach(version.places) { place in
                    row(place, canTick: page.canTick(version, place, with: strategy), ticked: ticked)
                }
            }
            .padding(.leading, MonogroveMetrics.Packages.placeInset)
            .padding(.top, 5)
        }
    }

    private func tickValue(_ projects: [String], _ ticked: Set<String>) -> String {
        if ticked.isSuperset(of: projects) { return "selected" }
        return ticked.isDisjoint(with: projects) ? "not selected" : "partly selected"
    }

    private func row(_ place: PackagePage.Place, canTick: Bool, ticked: Set<String>) -> some View {
        Button { coordinator.toggleProjects(place.projects) } label: {
            HStack(spacing: 12) {
                if canTick {
                    MonogroveCheckbox(isOn: !ticked.isDisjoint(with: place.projects))
                }
                Text(place.repository)
                    .font(MonogroveTypography.reading)
                    .foregroundStyle(canTick ? theme.ink : theme.secondaryInk)
                    .layoutPriority(1)
                if let detail = place.detail {
                    Text(detail)
                        .font(MonogroveTypography.compact)
                        .foregroundStyle(theme.muted)
                }
            }
            .lineLimit(1)
            .truncationMode(.middle)
            .padding(.trailing, 12)
            .frame(maxWidth: .infinity, minHeight: MonogroveMetrics.Packages.placeHeight, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!canTick)
        .accessibilityLabel([place.repository, place.detail].compactMap { $0 }.joined(separator: ", "))
        .accessibilityValue(canTick ? tickValue(place.projects, ticked) : "")
        .accessibilityAddTraits(canTick ? .isToggle : [])
    }
}
