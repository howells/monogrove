import SwiftUI

/// The detail column of the dependency review.
///
/// Every item opens the same way: a 40-point header with the decision's actions, a
/// band of facts divided by rules, then the evidence, where the user selects
/// projects.
struct ReviewDetailColumn: View {
    @Environment(MonogroveTheme.self) private var theme

    let item: ReviewItem?
    let queue: ReviewQueue
    let coordinator: AppCoordinator
    /// Kept here, not in the parent, so ticking a project leaves the queue alone.
    @State private var selections: [String: Set<String>] = [:]

    var body: some View {
        Group {
            switch item {
            case .finding(let finding):
                FindingDetail(
                    finding: finding,
                    coordinator: coordinator,
                    selection: selection(item!.id, defaults: finding.exposures.map(\.project))
                )
            case .release(let release):
                ReleaseDetail(
                    release: release,
                    coordinator: coordinator,
                    selection: selection(item!.id, defaults: ReviewQueue.activeProjects(release))
                )
            case .guidance(let note):
                GuidanceDetail(note: note, coordinator: coordinator)
            case .incompleteChecks:
                IncompleteChecksDetail(queue: queue)
            case nil:
                ContentUnavailableView(
                    "Nothing to review",
                    systemImage: "checkmark.shield",
                    description: Text("No security findings, upgrades or guidance to review.")
                )
            }
        }
        .id(item?.id)
        .background(theme.surface)
    }

    /// Selections default to the first ten affected projects, matching the
    /// helper's investigation scope, and persist per item while Review is open.
    private func selection(_ id: String, defaults: [String]) -> Binding<Set<String>> {
        // Worked out once: every row reads this binding.
        let initial = Set(Set(defaults).sorted().prefix(10))
        return Binding(
            get: { selections[id] ?? initial },
            set: { selections[id] = $0 }
        )
    }
}

// MARK: - Version arithmetic

/// Enough of semver to say how far an upgrade travels. Ranges and prefixes
/// such as `^` or `v` are ignored; anything unparseable yields no jump.
struct LooseVersion: Comparable {
    let parts: [Int]
    /// A prerelease such as `1.2.3-beta.1` sorts before `1.2.3`.
    let isPrerelease: Bool

    init?(_ raw: String) {
        let trimmed = raw.drop { !$0.isNumber }
        let core = trimmed.prefix { $0 != "-" && $0 != "+" }
        let parts = core.split(separator: ".").prefix(3).compactMap { Int($0.prefix { $0.isNumber }) }
        guard !parts.isEmpty else { return nil }
        self.parts = parts + Array(repeating: 0, count: 3 - parts.count)
        isPrerelease = trimmed.dropFirst(core.count).first == "-"
    }

    var major: Int { parts[0] }
    var minor: Int { parts[1] }

    static func < (lhs: Self, rhs: Self) -> Bool {
        if lhs.parts != rhs.parts { return lhs.parts.lexicographicallyPrecedes(rhs.parts) }
        return lhs.isPrerelease && !rhs.isPrerelease
    }
}

/// One step of a helper dependency path, written `name@version`.
enum DependencyPathStep {
    /// `name@version` → `name`, keeping a scope's leading `@`.
    static func name(_ step: String) -> String {
        let name = step.hasPrefix("workspace:") ? String(step.dropFirst("workspace:".count)) : step
        guard let at = name.lastIndex(of: "@"), at != name.startIndex else { return name }
        return String(name[..<at])
    }
}

enum VersionJump {
    case patch, minor, major

    init?(from: String, to: String) {
        guard let from = LooseVersion(from), let to = LooseVersion(to), to > from else { return nil }
        if from.major != to.major { self = .major } else if from.minor != to.minor { self = .minor } else { self = .patch }
    }

    var title: String {
        switch self {
        case .patch: "Patch"
        case .minor: "Minor"
        case .major: "Major"
        }
    }

    var severity: Severity {
        switch self {
        case .patch: .patch
        case .minor: .minor
        case .major: .major
        }
    }
}

// MARK: - Shared detail anatomy

private struct ReviewDetailLayout<Title: View, Actions: View, Facts: View, Content: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    @ViewBuilder let title: Title
    @ViewBuilder let actions: Actions
    @ViewBuilder let facts: Facts
    @ViewBuilder let content: Content

    var body: some View {
        VStack(spacing: 0) {
            // Beside the inspector in a narrow window the actions take a second
            // band, so neither they nor the package name are cut short.
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    title
                    Spacer(minLength: 12)
                    actions
                }
                .frame(height: MonogroveMetrics.Layout.bandHeight)
                VStack(alignment: .leading, spacing: 0) {
                    HStack(spacing: 8) { title }
                        .frame(height: MonogroveMetrics.Layout.bandHeight)
                    HStack(spacing: 8) { actions }
                        .frame(height: MonogroveMetrics.Layout.bandHeight, alignment: .top)
                }
                .frame(
                    maxWidth: .infinity,
                    minHeight: MonogroveMetrics.Layout.doubleBandHeight,
                    alignment: .leading
                )
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            Divider()
            FactBand { facts }
                .background(theme.secondarySurface.opacity(0.65))
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 24) {
                    content
                }
                .padding(.horizontal, MonogroveMetrics.Layout.edge)
                .padding(.top, 20)
                .padding(.bottom, 28)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }
}

/// Facts in equal columns divided by rules, or in two rows of two where the
/// columns would be too narrow to read.
private struct FactBand<Content: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    @ViewBuilder let content: Content

    var body: some View {
        Group(subviews: content) { facts in
            ViewThatFits(in: .horizontal) {
                row(facts[...])
                VStack(spacing: 0) {
                    row(facts.prefix(2))
                    Divider()
                    row(facts.dropFirst(2))
                }
            }
        }
    }

    private func row(_ facts: SubviewsCollectionSlice) -> some View {
        HStack(spacing: 0) {
            ForEach(facts) { fact in
                fact
                    .frame(minWidth: MonogroveMetrics.Review.minimumFactWidth, maxWidth: .infinity)
                    .overlay(alignment: .leading) {
                        if fact.id != facts.first?.id {
                            Rectangle().fill(theme.line).frame(width: 1).padding(.vertical, 12)
                        }
                    }
            }
        }
        .frame(height: MonogroveMetrics.Layout.doubleBandHeight)
    }
}

/// One measured fact: a quiet label, a 15-point value and an optional note.
private struct Fact<Value: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let label: String
    var note: String?
    var noteColor: Color?
    @ViewBuilder let value: Value

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label)
                .font(MonogroveTypography.compact)
                .foregroundStyle(theme.muted)
            value
                .font(MonogroveTypography.detailTitle)
                .monospacedDigit()
                .foregroundStyle(theme.ink)
                .lineLimit(1)
                .frame(height: 19, alignment: .leading)
            // An absent note keeps its line so values align across the band.
            Text(note ?? " ")
                    .font(MonogroveTypography.compact)
                    .monospacedDigit()
                    .foregroundStyle(noteColor ?? theme.muted)
                    .lineLimit(1)
        }
        .padding(.leading, MonogroveMetrics.Layout.edge)
        // Half the leading gap, so an advisory ID fits beside the inspector.
        .padding(.trailing, MonogroveMetrics.Layout.edge / 2)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}

/// Three steps, filled by level, for judgements such as confidence and effort. A
/// word alone is easy to skim past.
private struct LevelMeter: View {
    @Environment(MonogroveTheme.self) private var theme

    let level: Int

    var body: some View {
        HStack(spacing: 3) {
            ForEach(0..<3, id: \.self) { index in
                Capsule()
                    .fill(index < level ? theme.secondaryInk : theme.line)
                    .frame(width: 14, height: 5)
            }
        }
        .accessibilityHidden(true)
    }

    static func level(_ raw: String) -> Int {
        switch raw.lowercased() {
        case "high", "large": 3
        case "medium": 2
        default: 1
        }
    }
}

private struct ReviewTitle: View {
    @Environment(MonogroveTheme.self) private var theme

    let name: String
    var version: String?
    var arrow = false

    var body: some View {
        Text(name)
            .font(MonogroveTypography.detailTitle)
            .foregroundStyle(theme.ink)
            .lineLimit(1)
            .textSelection(.enabled)
        if let version {
            HStack(spacing: 4) {
                if arrow {
                    MonogroveIcon(name: "LucideCornerUpRight", size: 12)
                }
                Text(version)
            }
            .font(MonogroveTypography.version)
            .foregroundStyle(theme.muted)
        }
    }
}

private struct LevelLabel: View {
    @Environment(MonogroveTheme.self) private var theme

    let level: AdvisoryLevel

    var body: some View {
        HStack(spacing: 5) {
            SeverityGlyph(level: level.glyphLevel, tone: level.palette)
            Text(level.title)
        }
        .font(MonogroveTypography.compactMedium)
        .foregroundStyle(theme.secondaryInk)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(level.title) severity")
    }
}

private struct InlineLink: View {
    @Environment(MonogroveTheme.self) private var theme

    let title: String
    var font: Font = MonogroveTypography.metadata
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 3) {
                Text(title)
                Image(systemName: "arrow.up.right")
                    .font(.monogrove(size: 0.72 * 12, weight: .semibold))
            }
            .font(font)
            .foregroundStyle(theme.accentInk)
        }
        .buttonStyle(.plain)
        .pointerStyle(.link)
        .accessibilityAddTraits(.isLink)
    }
}

private struct ReviewSectionHeader<Trailing: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let title: String
    @ViewBuilder var trailing: Trailing

    var body: some View {
        HStack(spacing: 10) {
            Text(title)
                .font(.monogrove(size: 12, weight: .medium))
                .foregroundStyle(theme.secondaryInk)
                .accessibilityAddTraits(.isHeader)
            Spacer()
            trailing
        }
        .padding(.bottom, 8)
    }
}

extension ReviewSectionHeader where Trailing == EmptyView {
    init(title: String) {
        self.title = title
        self.trailing = EmptyView()
    }
}

/// Count, then a select-all or clear toggle: the trailing control of every
/// selectable project list.
private struct SelectionSummary: View {
    @Environment(MonogroveTheme.self) private var theme

    let total: [String]
    @Binding var selection: Set<String>

    var body: some View {
        let all = selection.count == total.count
        Text("\(selection.count) of \(total.count) selected")
            .font(MonogroveTypography.compact)
            .monospacedDigit()
            .foregroundStyle(theme.muted)
        Button(all ? "Clear" : "Select all") {
            selection = all ? [] : Set(total)
        }
        .buttonStyle(.plain)
        .font(MonogroveTypography.compactMedium)
        .foregroundStyle(theme.accentInk)
    }
}

/// A selectable project row: checkbox, then whatever evidence the item has
/// for that project. Rows divide with rules and carry the blue selection rail
/// used by the project-target grid.
private struct SelectableRow<Content: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let isOn: Bool
    let accessibilityLabel: String
    let toggle: () -> Void
    @ViewBuilder let content: Content

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: 12) {
                MonogroveCheckbox(isOn: isOn)
                content
            }
            .padding(.horizontal, MonogroveMetrics.Layout.outset)
            .frame(maxWidth: .infinity, minHeight: MonogroveMetrics.Review.pathRowHeight, alignment: .leading)
            .monogroveHoverSurface(cornerRadius: MonogroveMetrics.Control.standardRadius)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .padding(.horizontal, -MonogroveMetrics.Layout.outset)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityLabel)
        .accessibilityValue(isOn ? "selected" : "not selected")
        .accessibilityAddTraits(.isToggle)
    }
}

/// Rows divided by rules. Lazy, because a finding can reach hundreds of projects.
private struct RuledList<Item: Identifiable, Row: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let items: [Item]
    @ViewBuilder let row: (Item) -> Row

    var body: some View {
        LazyVStack(spacing: 0) {
            ForEach(Array(items.enumerated()), id: \.element.id) { index, item in
                VStack(spacing: 0) {
                    if index > 0 {
                        Rectangle().fill(theme.line).frame(height: 1)
                    }
                    row(item)
                }
            }
        }
        .overlay(alignment: .top) { Rectangle().fill(theme.line).frame(height: 1) }
        .overlay(alignment: .bottom) { Rectangle().fill(theme.line).frame(height: 1) }
    }
}

// MARK: - Finding

/// Draws how a vulnerable package reaches a project, from the project root to the
/// affected package.
private struct ExposurePath: View {
    @Environment(MonogroveTheme.self) private var theme

    let project: String
    let path: [String]
    let version: String
    let level: AdvisoryLevel

    /// The helper's path runs from the project's direct dependency to the
    /// affected instance, each step as `name@version`. Everything before the
    /// leaf is drawn between the project and the leaf; long chains keep their
    /// first hop and collapse the rest so the leaf never leaves the screen.
    private var middle: [String] {
        let inner = path.dropLast().map(DependencyPathStep.name)
        guard inner.count > 2 else { return inner }
        return [inner[0], "+\(inner.count - 1)"]
    }


    var body: some View {
        HStack(spacing: 0) {
            node {
                MonogroveIcon(name: "LucideFolder", size: 11)
                    .foregroundStyle(theme.mutedSoft)
                Text(project)
                    .foregroundStyle(theme.ink)
            }
            ForEach(Array(middle.enumerated()), id: \.offset) { _, name in
                connector
                node {
                    Text(name).foregroundStyle(theme.secondaryInk)
                }
            }
            connector
            HStack(spacing: 5) {
                SeverityGlyph(level: level.glyphLevel, tone: level.palette, size: 13)
                Text(path.last.map(DependencyPathStep.name) ?? "")
                    .font(MonogroveTypography.compactMedium)
                    .foregroundStyle(theme.ink)
                Text(version)
                    .font(MonogroveTypography.compactVersion)
                    .foregroundStyle(theme.muted)
            }
            .padding(.horizontal, 7)
            .frame(height: MonogroveMetrics.Review.pathNodeHeight)
            .background(theme.surface, in: RoundedRectangle(cornerRadius: MonogroveMetrics.Control.compactRadius))
            .overlay {
                RoundedRectangle(cornerRadius: MonogroveMetrics.Control.compactRadius)
                    .strokeBorder(theme.lineStrong, lineWidth: 1)
            }
            .fixedSize()
            Spacer(minLength: 0)
        }
        .font(MonogroveTypography.compact)
        .lineLimit(1)
    }

    private func node<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        HStack(spacing: 5) { content() }
            .padding(.horizontal, 7)
            .frame(height: MonogroveMetrics.Review.pathNodeHeight)
            .background(theme.surface, in: RoundedRectangle(cornerRadius: MonogroveMetrics.Control.compactRadius))
            .overlay {
                RoundedRectangle(cornerRadius: MonogroveMetrics.Control.compactRadius)
                    .strokeBorder(theme.line, lineWidth: 1)
            }
            .layoutPriority(-1)
    }

    private var connector: some View {
        Rectangle()
            .fill(theme.lineStrong)
            .frame(width: 14, height: 1)
    }
}

private struct FindingDetail: View {
    @Environment(MonogroveTheme.self) private var theme

    let finding: ReviewFinding
    let coordinator: AppCoordinator
    @Binding var selection: Set<String>

    private var level: AdvisoryLevel { AdvisoryLevel(finding.severity) }

    /// The nearest published fix: prefer one on the installed major line.
    private var fix: (version: String, jump: VersionJump?)? {
        guard let installed = LooseVersion(finding.version) else { return nil }
        let candidates = finding.fixedIn
            .compactMap { raw in LooseVersion(raw).map { (raw, $0) } }
            .filter { $0.1 > installed }
            .sorted { $0.1 < $1.1 }
        guard let best = candidates.first(where: { $0.1.major == installed.major }) ?? candidates.first else {
            return nil
        }
        return (best.0, VersionJump(from: finding.version, to: best.0))
    }

    private var latestVersion: String? {
        coordinator.workspace.snapshot?.packages
            .first { ($0.registryName ?? $0.name) == finding.package }?
            .latestVersion
    }

    private var reach: (value: String, note: String) {
        let direct = finding.exposures.count { $0.path.count == 1 }
        if direct == finding.exposures.count { return ("Direct", "Listed in package.json") }
        if direct > 0 { return ("Both", "Direct in \(direct), transitive in \(finding.exposures.count - direct)") }
        let nearest = finding.exposures.map(\.path).min { $0.count < $1.count } ?? []
        let hops = nearest.count - 1
        let via = nearest.first.map(DependencyPathStep.name) ?? ""
        return ("Transitive", hops > 1 ? "Via \(via) · \(hops) levels" : "Via \(via)")
    }

    var body: some View {
        let projects = finding.exposures.map(\.project)
        ReviewDetailLayout {
            ReviewTitle(name: finding.package, version: finding.version)
            LevelLabel(level: level)
                .padding(.leading, 4)
        } actions: {
            Button("Investigate…") {
                Task { await coordinator.investigate(finding.package, projects: selection.sorted()) }
            }
            .buttonStyle(MonogroveButtonStyle())
            .disabled(selection.isEmpty)
            .help("Prepare an upgrade investigation prompt for your local shell.")
            Button {
                Task { await coordinator.planSecurityFix(finding.package, version: finding.version, projects: selection.sorted()) }
            } label: {
                HStack(spacing: 6) {
                    if coordinator.update.isPlanning {
                        ProgressView().controlSize(.mini)
                    } else {
                        Text("Review security fix")
                    }
                    if !selection.isEmpty { MonogroveButtonCount(count: selection.count) }
                }
            }
            .buttonStyle(MonogroveButtonStyle(kind: .primary))
            .disabled(selection.isEmpty || coordinator.update.isPlanning)
            .accessibilityHint("Creates a dry-run security fix plan. It does not change project files.")
        } facts: {
            Fact(
                label: finding.advisories.count == 1 ? "Advisory" : "Advisories",
                note: freshness(finding.check, verb: "Checked"),
                noteColor: finding.check.stale ? theme.severity(.major) : nil
            ) {
                if finding.advisories.count == 1 {
                    advisoryLink(finding.advisories[0])
                } else {
                    Text("\(finding.advisories.count)")
                }
            }
            Fact(label: "Exposed", note: ReviewFormat.count(finding.installs, "install")) {
                Text(ReviewFormat.count(projects.count, "project"))
            }
            if let fix {
                Fact(label: "Fixed in", note: fix.jump.map { "\($0.title) upgrade" }) {
                    Text(fix.version)
                }
            } else {
                Fact(label: "Fixed in", note: "No fix listed") {
                    Text("None").foregroundStyle(theme.muted)
                }
            }
            Fact(label: "Reach", note: reach.note) {
                Text(reach.value)
            }
        } content: {
            if finding.advisories.count == 1 {
                summary(finding.advisories[0])
            } else {
                VStack(alignment: .leading, spacing: 0) {
                    ReviewSectionHeader(title: "Known problems")
                    RuledList(items: finding.advisories) { advisory in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(spacing: 6) {
                                LevelLabel(level: AdvisoryLevel(advisory.severity))
                                advisoryLink(advisory)
                            }
                            summary(advisory)
                        }
                        .padding(.vertical, 10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            VStack(alignment: .leading, spacing: 0) {
                ReviewSectionHeader(title: "Versions")
                FixTrack(
                    installed: [finding.version],
                    fixes: finding.fixedIn,
                    chosenFix: fix?.version,
                    latest: latestVersion,
                    level: level
                )
            }
            VStack(alignment: .leading, spacing: 0) {
                ReviewSectionHeader(title: "How it reaches your projects") {
                    SelectionSummary(total: projects, selection: $selection)
                }
                RuledList(items: finding.exposures) { exposure in
                    SelectableRow(
                        isOn: selection.contains(exposure.project),
                        accessibilityLabel: "\(exposure.project), " + exposure.path.joined(separator: " to "),
                        toggle: { toggle(exposure.project) }
                    ) {
                        ExposurePath(
                            project: exposure.project,
                            path: exposure.path,
                            version: finding.version,
                            level: level
                        )
                        if exposure.otherRoutes > 0 {
                            Text("+\(exposure.otherRoutes) more")
                                .font(MonogroveTypography.compact)
                                .foregroundStyle(theme.muted)
                                .fixedSize()
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func advisoryLink(_ advisory: ReviewAdvisory) -> some View {
        if let raw = advisory.url {
            InlineLink(title: advisory.id, font: MonogroveTypography.compactVersion) {
                coordinator.openApprovedURL(raw, advisory: true)
            }
        } else {
            Text(advisory.id).font(MonogroveTypography.compactVersion)
        }
    }

    private func summary(_ advisory: ReviewAdvisory) -> some View {
        Text(advisory.summary)
            .font(.monogrove(size: 13))
            .foregroundStyle(theme.ink)
            .lineSpacing(4)
            .textSelection(.enabled)
            .frame(maxWidth: 600, alignment: .leading)
            .fixedSize(horizontal: false, vertical: true)
    }

    private func toggle(_ project: String) {
        if selection.contains(project) { selection.remove(project) } else { selection.insert(project) }
    }
}

/// Installed versions, published fixes and the latest release on one line,
/// evenly spaced in version order. The span from the oldest install to the
/// nearest fix carries the finding's colour: the distance a fix travels.
private struct FixTrack: View {
    @Environment(MonogroveTheme.self) private var theme

    let installed: [String]
    let fixes: [String]
    let chosenFix: String?
    let latest: String?
    let level: AdvisoryLevel

    private static let markSize: CGFloat = 10
    /// Clear space around a mark, so the line stops short of it.
    private static let markHalo: CGFloat = 3
    private static let trackHeight: CGFloat = 2
    /// Centres the track on the markers.
    private static let trackTop = (markSize + 2 * markHalo - trackHeight) / 2
    /// Room for the last mark's label, which starts under its mark.
    private static let labelWidth: CGFloat = 72

    private enum Kind { case installed, fix, latest }

    private struct Mark: Identifiable {
        let version: String
        let parsed: LooseVersion
        let kind: Kind
        var id: String { version }
    }

    private var marks: [Mark] {
        var seen = Set<String>()
        var marks: [Mark] = []
        func add(_ raw: String, _ kind: Kind) {
            guard let parsed = LooseVersion(raw), seen.insert(raw).inserted else { return }
            marks.append(Mark(version: raw, parsed: parsed, kind: kind))
        }
        installed.forEach { add($0, .installed) }
        fixes.forEach { add($0, .fix) }
        if let latest { add(latest, .latest) }
        return marks.sorted { $0.parsed < $1.parsed }
    }

    var body: some View {
        let marks = marks
        let span: (Int, Int)? = {
            guard let first = marks.firstIndex(where: { $0.kind == .installed }),
                  let fix = marks.firstIndex(where: { $0.version == chosenFix }) else { return nil }
            return (first, fix)
        }()
        GeometryReader { proxy in
            // One stop per fact column above; more stops than columns share the width.
            let column = (proxy.size.width + 2 * MonogroveMetrics.Layout.edge) / 4
            let step = marks.count > 1
                ? min(column, (proxy.size.width - Self.labelWidth) / CGFloat(marks.count - 1)) : 0
            let x = { (index: Int) in Self.markSize / 2 + CGFloat(index) * step }
            ZStack(alignment: .topLeading) {
                Capsule()
                    .fill(theme.line)
                    .frame(width: max(x(marks.count - 1) - x(0), 0), height: Self.trackHeight)
                    .offset(x: x(0), y: Self.trackTop)
                if let span, span.1 > span.0 {
                    Capsule()
                        .fill(theme.severityGraphic(level.palette))
                        .frame(width: x(span.1) - x(span.0), height: Self.trackHeight)
                        .offset(x: x(span.0), y: Self.trackTop)
                }
                ForEach(Array(marks.enumerated()), id: \.element.id) { index, mark in
                    VStack(alignment: .leading, spacing: 6) {
                        marker(mark)
                            .padding(.leading, -Self.markHalo)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(mark.version)
                                .font(MonogroveTypography.compactVersion)
                                .foregroundStyle(mark.kind == .installed ? theme.ink : theme.secondaryInk)
                            Text(caption(mark))
                                .font(MonogroveTypography.compact)
                                .foregroundStyle(captionColor(mark))
                        }
                        .fixedSize()
                    }
                    .offset(x: x(index) - Self.markSize / 2)
                }
            }
        }
        .frame(height: 54)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(marks.map { "\($0.version) \(caption($0))" }.joined(separator: ", "))
    }

    @ViewBuilder
    private func marker(_ mark: Mark) -> some View {
        switch mark.kind {
        case .installed:
            Circle()
                .fill(theme.severityGraphic(level.palette))
                .frame(width: Self.markSize, height: Self.markSize)
                .padding(Self.markHalo)
                .background(Circle().fill(theme.surface))
        case .fix:
            Circle()
                .strokeBorder(theme.severityGraphic(.patch), lineWidth: 2)
                .background(Circle().fill(mark.version == chosenFix ? theme.severityGraphic(.patch) : theme.surface))
                .frame(width: Self.markSize, height: Self.markSize)
                .padding(Self.markHalo)
                .background(Circle().fill(theme.surface))
        case .latest:
            RoundedRectangle(cornerRadius: 2)
                .strokeBorder(theme.mutedSoft, lineWidth: 2)
                .background(RoundedRectangle(cornerRadius: 2).fill(theme.surface))
                .frame(width: Self.markSize, height: Self.markSize)
                .padding(Self.markHalo)
                .background(Circle().fill(theme.surface))
        }
    }

    private func caption(_ mark: Mark) -> String {
        switch mark.kind {
        case .installed: "Installed"
        case .fix: mark.version == chosenFix ? "Nearest fix" : "Fix"
        case .latest: "Latest"
        }
    }

    private func captionColor(_ mark: Mark) -> Color {
        switch mark.kind {
        case .installed: theme.severity(level.palette)
        case .fix: mark.version == chosenFix ? theme.severity(.patch) : theme.muted
        case .latest: theme.muted
        }
    }
}

@MainActor
private func freshness(_ check: CheckOutcome, verb: String) -> String {
    if check.status != "checked" { return "Not \(verb.lowercased())" }
    guard let when = ReviewFormat.relative(check.lastSuccess) else { return "Never \(verb.lowercased())" }
    return check.stale ? "Stale · \(verb.lowercased()) \(when)" : "\(verb) \(when)"
}

// MARK: - Release

private struct ReleaseDetail: View {
    @Environment(MonogroveTheme.self) private var theme

    let release: ReleaseEvidence
    let coordinator: AppCoordinator
    @Binding var selection: Set<String>

    /// Installed version per project, from the package's version spread.
    private var installed: [String: String] {
        let spread = coordinator.workspace.snapshot?.packages
            .first { ($0.registryName ?? $0.name) == release.package }?
            .versionSpread ?? []
        var result: [String: String] = [:]
        for usage in spread {
            for project in usage.projects { result[project] = usage.version }
        }
        return result
    }

    var body: some View {
        // Worked out once here: every row reads them.
        let deferred = Set(release.deferredProjects ?? [])
        let projects = Set(release.projects ?? []).sorted()
        let installed = installed
        let installedVersions = Set(projects.compactMap { installed[$0] })
        let widestJump = installedVersions
            .compactMap { VersionJump(from: $0, to: release.version) }
            .max { $0.severity < $1.severity }
        let lowestInstalled = installedVersions
            .compactMap { raw in LooseVersion(raw).map { (raw, $0) } }
            .min { $0.1 < $1.1 }?.0
        let selectedActive = selection.subtracting(deferred).sorted()
        let selectedDeferred = selection.intersection(deferred).sorted()
        ReviewDetailLayout {
            ReviewTitle(name: release.package, version: release.version, arrow: true)
        } actions: {
            if !deferred.isEmpty {
                Button("Restore") {
                    Task { await coordinator.deferRelease(release, projects: selectedDeferred, deferred: false) }
                }
                .buttonStyle(MonogroveButtonStyle())
                .disabled(selectedDeferred.isEmpty)
                .help("Bring this release back into review for the selected deferred projects.")
            }
            Button("Defer") {
                Task { await coordinator.deferRelease(release, projects: selectedActive, deferred: true) }
            }
            .buttonStyle(MonogroveButtonStyle())
            .disabled(selectedActive.isEmpty)
            .help("Postpone this release for the selected projects. Security findings still appear.")
            Button {
                Task { await coordinator.investigate(release.package, projects: selection.sorted()) }
            } label: {
                HStack(spacing: 6) {
                    Text("Investigate…")
                    if !selection.isEmpty { MonogroveButtonCount(count: selection.count) }
                }
            }
            .buttonStyle(MonogroveButtonStyle(kind: .primary))
            .disabled(selection.isEmpty)
            .accessibilityHint("Prepares an upgrade investigation prompt for your local shell.")
        } facts: {
            Fact(
                label: "Projects",
                note: deferred.isEmpty ? "None deferred" : "\(deferred.count) deferred"
            ) {
                Text("\(projects.count - deferred.intersection(projects).count) to review")
            }
            Fact(
                label: "Upgrade",
                note: widestJump.map { "\($0.title) upgrade" }
            ) {
                if let lowestInstalled {
                    Text("\(lowestInstalled) → \(release.version)")
                } else {
                    Text(release.version)
                }
            }
            Fact(label: "Published", note: ReviewFormat.relative(release.publishedAt)) {
                Text(ReviewFormat.calendarDay(release.publishedAt) ?? "Unknown")
                    .foregroundStyle(release.publishedAt == nil ? theme.muted : theme.ink)
            }
            Fact(
                label: "Release notes",
                note: freshness(release.check, verb: "Checked"),
                noteColor: release.check.status == "checked" ? nil : theme.severity(.major)
            ) {
                if let raw = release.source {
                    InlineLink(title: "Publisher", font: MonogroveTypography.detailTitle) {
                        coordinator.openApprovedURL(raw)
                    }
                } else {
                    Text("Unavailable").foregroundStyle(theme.muted)
                }
            }
        } content: {
            if let excerpt = release.excerpt {
                VStack(alignment: .leading, spacing: 8) {
                    Text(excerpt)
                        .font(.monogrove(size: 13))
                        .foregroundStyle(theme.ink)
                        .lineSpacing(4)
                        .lineLimit(14)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                    Text("From the publisher · not measured on your projects")
                        .font(MonogroveTypography.compact)
                        .foregroundStyle(theme.muted)
                        .help(release.qualifier)
                }
                .frame(maxWidth: 600, alignment: .leading)
            }
            VStack(alignment: .leading, spacing: 0) {
                ReviewSectionHeader(title: "Projects") {
                    SelectionSummary(total: projects, selection: $selection)
                }
                RuledList(items: projects.map(IdentifiedString.init)) { item in
                    let project = item.id
                    let isDeferred = deferred.contains(project)
                    SelectableRow(
                        isOn: selection.contains(project),
                        accessibilityLabel: [project, installed[project], isDeferred ? "deferred" : nil].compactMap { $0 }.joined(separator: ", "),
                        toggle: {
                            if selection.contains(project) { selection.remove(project) } else { selection.insert(project) }
                        }
                    ) {
                        Text(project)
                            .font(MonogroveTypography.packageName)
                            .foregroundStyle(isDeferred ? theme.muted : theme.ink)
                            .lineLimit(1)
                        if isDeferred {
                            MonogroveChip(title: "Deferred")
                        }
                        Spacer(minLength: 12)
                        if let current = installed[project] {
                            VersionTransition(from: current, to: release.version, muted: isDeferred)
                        }
                    }
                }
            }
        }
    }
}

private struct IdentifiedString: Identifiable {
    let id: String
}

/// `3.4.17 → 4.0.0`, with the jump's dot and word so colour is never alone.
private struct VersionTransition: View {
    @Environment(MonogroveTheme.self) private var theme

    let from: String
    let to: String
    var muted = false

    var body: some View {
        let jump = VersionJump(from: from, to: to)
        HStack(spacing: 6) {
            Text(from)
                .foregroundStyle(theme.muted)
            Image(systemName: "arrow.right")
                .font(.monogrove(size: 9, weight: .semibold))
                .foregroundStyle(theme.mutedSoft)
            Text(to)
                .foregroundStyle(theme.secondaryInk)
            if let jump {
                HStack(spacing: 6) {
                    Text(jump.title)
                        .font(MonogroveTypography.compact)
                        .foregroundStyle(theme.muted)
                    SeverityGlyph(level: jump.severity.glyphLevel)
                }
                .frame(width: MonogroveMetrics.Detail.severityWidth, alignment: .trailing)
            }
        }
        .font(MonogroveTypography.compactVersion)
        .fixedSize()
        .opacity(muted ? 0.55 : 1)
    }
}

// MARK: - Guidance

private struct GuidanceDetail: View {
    @Environment(MonogroveTheme.self) private var theme

    let note: DependencyGuidance
    let coordinator: AppCoordinator
    @State private var copied = false

    private var package: PackageSpread? {
        coordinator.workspace.snapshot?.packages.first { $0.name == note.package }
    }

    var body: some View {
        ReviewDetailLayout {
            ReviewTitle(name: note.title)
        } actions: {
            Button("Dismiss") { coordinator.dismissGuidance(note.id) }
                .buttonStyle(MonogroveButtonStyle())
                .help("Hide this guidance on this Mac.")
            if let prompt = note.prompt {
            Button {
                coordinator.copyToPasteboard(prompt)
                copied = true
                Task {
                    try? await Task.sleep(for: .seconds(1.6))
                    copied = false
                }
            } label: {
                Label(copied ? "Copied" : "Copy assessment prompt", systemImage: copied ? "checkmark" : "doc.on.doc")
            }
            .buttonStyle(MonogroveButtonStyle(kind: .primary))
            }
        } facts: {
            Fact(label: "Used in", note: package.map { ReviewFormat.count($0.versionSpread.count, "version") }) {
                Text(ReviewFormat.count(package?.projectCount ?? 0, "project"))
            }
            Fact(label: "Confidence", note: note.confidence.capitalized) {
                LevelMeter(level: LevelMeter.level(note.confidence))
            }
            Fact(label: "Effort", note: note.effort.capitalized) {
                LevelMeter(level: LevelMeter.level(note.effort))
            }
            Fact(label: "Reviewed", note: note.category) {
                Text(ReviewFormat.calendarDay(note.reviewedAt) ?? "Not dated")
            }
        } content: {
            SwapDiagram(from: note.package, to: note.suggested)
            VStack(alignment: .leading, spacing: 10) {
                Text(note.reason)
                    .font(.monogrove(size: 13))
                    .foregroundStyle(theme.ink)
                    .lineSpacing(4)
                    .fixedSize(horizontal: false, vertical: true)
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text("When to keep it")
                        .font(MonogroveTypography.compactMedium)
                        .foregroundStyle(theme.secondaryInk)
                    Text(note.whenToIgnore)
                        .font(MonogroveTypography.compact)
                        .foregroundStyle(theme.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: 600, alignment: .leading)
            if let prompt = note.prompt {
                VStack(alignment: .leading, spacing: 0) {
                    ReviewSectionHeader(title: "Assessment prompt") {
                        Text("Reports before changing files")
                            .font(MonogroveTypography.compact)
                            .foregroundStyle(theme.muted)
                    }
                    Text(prompt)
                        .font(MonogroveTypography.compact)
                        .foregroundStyle(theme.secondaryInk)
                        .lineSpacing(3)
                        .textSelection(.enabled)
                        .padding(MonogroveMetrics.Layout.edge)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(theme.secondarySurface, in: RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius))
                        .overlay {
                            RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius).strokeBorder(theme.line, lineWidth: 1)
                        }
                }
            }
        }
    }
}

/// The guidance in one picture: what you have, and what could replace it.
private struct SwapDiagram: View {
    @Environment(MonogroveTheme.self) private var theme

    let from: String
    let to: String

    var body: some View {
        HStack(spacing: 0) {
            side(label: "In use", value: from, emphasis: false)
            ZStack {
                Rectangle().fill(theme.lineStrong).frame(height: 1)
                Image(systemName: "arrow.right")
                    .font(.monogrove(size: 10, weight: .semibold))
                    .foregroundStyle(theme.muted)
                    .padding(.horizontal, 6)
                    .background(theme.surface)
            }
            .frame(width: 56)
            side(label: "Instead", value: to, emphasis: true)
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .combine)
    }

    private func side(label: String, value: String, emphasis: Bool) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label)
                .font(MonogroveTypography.compact)
                .foregroundStyle(theme.muted)
            Text(value)
                .font(MonogroveTypography.detailTitle)
                .foregroundStyle(theme.ink)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.vertical, 12)
        .frame(minWidth: 150, maxWidth: 280, alignment: .leading)
        .background(
            emphasis ? theme.surface : theme.secondarySurface,
            in: RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius)
        )
        .overlay {
            RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius)
                .strokeBorder(emphasis ? theme.lineStrong : theme.line, lineWidth: 1)
        }
    }
}

// MARK: - Incomplete checks

private struct IncompleteChecksDetail: View {
    @Environment(MonogroveTheme.self) private var theme

    let queue: ReviewQueue

    private struct Row: Identifiable {
        let name: String
        let status: String
        let reason: String?
        let isPackage: Bool
        var id: String { name + status }
    }

    var body: some View {
        let graphTotal = queue.graphTotal
        let graphChecked = graphTotal - queue.coverageGaps.count
        ReviewDetailLayout {
            ReviewTitle(name: "Incomplete checks")
        } actions: {
            EmptyView()
        } facts: {
            Fact(label: "Projects", note: "\(graphChecked) of \(graphTotal) fully checked") {
                CoverageBar(done: graphChecked, total: graphTotal)
            }
            Fact(label: "Security checks", note: queue.securityGaps.isEmpty ? "All packages checked" : ReviewFormat.count(queue.securityGaps.count, "package") + " not checked") {
                Text(queue.securityGaps.isEmpty ? "Complete" : "Partial")
                    .foregroundStyle(queue.securityGaps.isEmpty ? theme.ink : theme.severity(.major))
            }
        } content: {
            if !queue.coverageGaps.isEmpty {
                section("Projects not fully checked", rows: queue.coverageGaps.map {
                    Row(name: $0.project, status: $0.status == "missing" ? "Not checked" : $0.status.capitalized, reason: $0.reason, isPackage: false)
                })
            }
            if !queue.securityGaps.isEmpty {
                section("Packages without a current security check", rows: queue.securityGaps.map { gap in
                    Row(
                        name: gap.package,
                        status: gap.check.status == "checked" && gap.check.stale ? "Stale" : gap.check.status.capitalized,
                        reason: gap.check.reason ?? ReviewFormat.relative(gap.check.lastSuccess).map { "Last checked \($0)" },
                        isPackage: true
                    )
                })
            }
        }
    }

    private func name(_ row: Row) -> some View {
        Text(row.name)
            .font(MonogroveTypography.packageName)
            .foregroundStyle(theme.ink)
            .lineLimit(1)
    }

    private func status(_ row: Row) -> some View {
        Text(row.status)
            .font(MonogroveTypography.compactMedium)
            .foregroundStyle(theme.severity(.major))
    }

    private func reason(_ row: Row) -> some View {
        Text(row.reason ?? "")
            .font(MonogroveTypography.compact)
            .foregroundStyle(theme.muted)
            .lineLimit(2)
    }

    private func section(_ title: String, rows: [Row]) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ReviewSectionHeader(title: title) {
                Text("\(rows.count)")
                    .font(MonogroveTypography.compact)
                    .monospacedDigit()
                    .foregroundStyle(theme.muted)
            }
            RuledList(items: rows) { row in
                HStack(spacing: MonogroveMetrics.Layout.iconGap) {
                    Image(systemName: "exclamationmark.triangle")
                        .font(.monogrove(size: 10.5))
                        .foregroundStyle(theme.severityGraphic(.major))
                        .frame(width: MonogroveMetrics.Layout.iconColumn)
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 12) {
                            name(row).frame(width: 200, alignment: .leading)
                            status(row).frame(width: 92, alignment: .leading)
                            reason(row).frame(minWidth: 240, maxWidth: .infinity, alignment: .leading)
                        }
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 12) {
                                name(row)
                                Spacer(minLength: 0)
                                status(row)
                            }
                            reason(row)
                        }
                        .padding(.vertical, 8)
                    }
                }
                .frame(minHeight: MonogroveMetrics.Review.pathRowHeight)
                .accessibilityElement(children: .combine)
            }
        }
    }
}

private struct CoverageBar: View {
    @Environment(MonogroveTheme.self) private var theme

    let done: Int
    let total: Int

    var body: some View {
        GeometryReader { proxy in
            ZStack(alignment: .leading) {
                Capsule().fill(theme.line)
                Capsule()
                    .fill(theme.severityGraphic(done == total ? .patch : .major))
                    .frame(width: total == 0 ? 0 : proxy.size.width * CGFloat(done) / CGFloat(total))
            }
        }
        .frame(width: 120, height: MonogroveMetrics.Detail.distributionBarHeight)
        .accessibilityHidden(true)
    }
}
