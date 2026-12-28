import SwiftUI

/// The dependency review: a queue of security findings, upgrade opportunities
/// and maintenance guidance beside the detail for the selected item.
///
/// It uses the same grid as the package workspace. Incomplete checks stay pinned
/// to the queue footer.
struct DependencyReview: View {
    let coordinator: AppCoordinator
    @AppStorage("reviewOrder") private var order = ReviewOrder.severity

    var body: some View {
        let queue = ReviewQueue(coordinator: coordinator, order: order)
        let selected = queue.item(for: coordinator.reviewSelectionID)
        HStack(spacing: 0) {
            ReviewQueueColumn(
                queue: queue,
                order: $order,
                selectedID: selected?.id,
                select: { coordinator.reviewSelectionID = $0 }
            )
            .frame(width: MonogroveMetrics.Workspace.sidebarWidth)
            .overlay(alignment: .trailing) { ReviewSeparator() }
            ReviewDetailColumn(
                item: selected,
                queue: queue,
                coordinator: coordinator
            )
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

// MARK: - Queue model

enum ReviewItem: Identifiable, Equatable {
    case finding(ReviewFinding)
    case release(ReleaseEvidence)
    case guidance(DependencyGuidance)
    case incompleteChecks

    var id: String {
        switch self {
        case .finding(let finding): "finding:" + finding.id
        case .release(let release): "release:" + release.id
        case .guidance(let note): "guidance:" + note.id
        case .incompleteChecks: "incomplete-checks"
        }
    }
}

/// Advisory severities arrive as free text from OSV and GitHub. They map onto
/// the dependency palette for colour only; the label always carries the word.
enum AdvisoryLevel: Int, Comparable {
    case unknown, low, moderate, high, critical

    init(_ raw: String) {
        switch raw.lowercased() {
        case "critical": self = .critical
        case "high": self = .high
        case "moderate", "medium": self = .moderate
        case "low": self = .low
        default: self = .unknown
        }
    }

    var title: String {
        switch self {
        case .critical: "Critical"
        case .high: "High"
        case .moderate: "Moderate"
        case .low: "Low"
        case .unknown: "Unrated"
        }
    }

    /// Advisories are always an alert square; `palette` sets its colour.
    var glyphLevel: SeverityGlyphLevel { .alert }

    var palette: Severity {
        switch self {
        case .critical: .critical
        case .high: .major
        case .moderate: .minor
        case .low, .unknown: .unknown
        }
    }

    static func < (lhs: Self, rhs: Self) -> Bool { lhs.rawValue < rhs.rawValue }
}

extension PackageSpread {
    /// The colour of a security escalation. The helper raises HIGH and
    /// CRITICAL advisories alike to `.critical`; the advisory evidence for
    /// the given projects, or the whole package, says which it was.
    func advisoryTone(projects: [String]? = nil) -> Severity? {
        let fromChecks = (checks ?? [])
            .filter { check in projects.map { $0.contains(check.project) } ?? true }
            .compactMap { $0.securitySeverity.map { AdvisoryLevel($0) } }
        let levels = fromChecks.isEmpty ? (advisories ?? []).map { AdvisoryLevel($0.severity) } : fromChecks
        return levels.max()?.palette
    }
}

/// How the queue is sorted.
enum ReviewOrder: String, CaseIterable {
    case severity, projects

    var title: String {
        switch self {
        case .severity: "Most severe"
        case .projects: "Most projects"
        }
    }
}

struct ReviewQueue {
    let findings: [ReviewFinding]
    let releases: [ReleaseEvidence]
    let guidance: [DependencyGuidance]
    let coverageGaps: [GraphCoverage]
    let securityGaps: [(package: String, check: CheckOutcome)]

    @MainActor
    init(coordinator: AppCoordinator, order: ReviewOrder) {
        let snapshot = coordinator.workspace.snapshot
        let bySeverity = (snapshot?.findings ?? []).sorted {
            (AdvisoryLevel($0.severity), $1.package) > (AdvisoryLevel($1.severity), $0.package)
        }
        var candidates = (snapshot?.releases ?? []).filter { $0.reviewCandidate == true }
        switch order {
        case .severity:
            findings = bySeverity
        case .projects:
            // Sorting is stable, so ties stay in the default order.
            findings = bySeverity.sorted { $0.exposures.count > $1.exposures.count }
            candidates = candidates
                .map { (release: $0, projects: Self.activeProjects($0).count) }
                .sorted { $0.projects > $1.projects }
                .map(\.release)
        }
        releases = candidates.filter { !Self.isFullyDeferred($0) }
            + candidates.filter { Self.isFullyDeferred($0) }
        guidance = (snapshot?.packages ?? []).flatMap { coordinator.visibleGuidance(for: $0) }
        graphTotal = snapshot?.graph?.coverage.count ?? 0
        coverageGaps = (snapshot?.graph?.coverage ?? []).filter { $0.status != "checked" }
        securityGaps = (snapshot?.advisoryChecks ?? [:])
            .filter { $0.value.status != "checked" || $0.value.stale }
            .sorted { $0.key < $1.key }
            .map { (package: $0.key, check: $0.value) }
    }

    let graphTotal: Int

    /// The findings under each level that has any, worst first.
    var findingsByLevel: [(level: AdvisoryLevel, findings: [ReviewFinding])] {
        Dictionary(grouping: findings) { AdvisoryLevel($0.severity) }
            .sorted { $0.key > $1.key }
            .map { (level: $0.key, findings: $0.value) }
    }

    var incompleteCount: Int { coverageGaps.count + securityGaps.count }

    /// Projects that were not fully checked come first: an empty findings list
    /// says nothing about them.
    @MainActor
    var incompleteSummary: String {
        let projects = ReviewFormat.count(coverageGaps.count, "project")
        let packages = ReviewFormat.count(securityGaps.count, "package")
        if securityGaps.isEmpty { return "\(projects) not fully checked" }
        if coverageGaps.isEmpty { return "\(packages) not checked" }
        return "Incomplete: \(projects), \(packages)"
    }

    @MainActor
    var emptyFindingsSummary: String {
        let checked = graphTotal - coverageGaps.count
        if incompleteCount == 0 { return "No known security findings" }
        if coverageGaps.isEmpty { return "None found in the packages checked" }
        if checked == 0 { return "No project could be fully checked" }
        return "None found in the \(ReviewFormat.count(checked, "project")) checked"
    }

    /// Nil when a zero would read as a clean result.
    var findingsCount: Int? {
        findings.isEmpty && incompleteCount > 0 ? nil : findings.count
    }

    var items: [ReviewItem] {
        findings.map(ReviewItem.finding)
            + releases.map(ReviewItem.release)
            + guidance.map(ReviewItem.guidance)
            + (incompleteCount > 0 ? [.incompleteChecks] : [])
    }

    func item(for id: String?) -> ReviewItem? {
        items.first { $0.id == id } ?? items.first
    }

    static func isFullyDeferred(_ release: ReleaseEvidence) -> Bool {
        let projects = Set(release.projects ?? [])
        return !projects.isEmpty && projects.isSubset(of: Set(release.deferredProjects ?? []))
    }

    static func activeProjects(_ release: ReleaseEvidence) -> [String] {
        let deferred = Set(release.deferredProjects ?? [])
        return (release.projects ?? []).filter { !deferred.contains($0) }
    }
}

@MainActor
enum ReviewFormat {
    private static let timestamp = ISO8601DateFormatter()
    private static let day: DateFormatter = {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.dateFormat = "yyyy-MM-dd"
        return formatter
    }()
    private static let relativeFormatter: RelativeDateTimeFormatter = {
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .full
        return formatter
    }()

    static func date(_ raw: String?) -> Date? {
        guard let raw else { return nil }
        return timestamp.date(from: raw) ?? day.date(from: String(raw.prefix(10)))
    }

    static func relative(_ raw: String?) -> String? {
        guard let date = date(raw) else { return nil }
        return relativeFormatter.localizedString(for: date, relativeTo: .now)
    }

    static func calendarDay(_ raw: String?) -> String? {
        date(raw)?.formatted(.dateTime.day().month(.abbreviated).year())
    }

    static func count(_ value: Int, _ noun: String) -> String {
        "\(value) \(noun)\(value == 1 ? "" : "s")"
    }
}

// MARK: - Queue column

private struct ReviewQueueColumn: View {
    @Environment(MonogroveTheme.self) private var theme

    let queue: ReviewQueue
    @Binding var order: ReviewOrder
    let selectedID: String?
    let select: (String) -> Void

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Text("Dependency review")
                    .font(MonogroveTypography.heading)
                    .foregroundStyle(theme.secondaryInk)
                Spacer(minLength: 8)
                QuietMenu(
                    accessibilityLabel: "Sort by",
                    options: ReviewOrder.allCases.map { (title: $0.title, value: $0) },
                    selection: $order
                )
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.bandHeight)
            Divider()
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0, pinnedViews: .sectionHeaders) {
                    securityFindings
                    section("Upgrade opportunities", count: queue.releases.filter { !ReviewQueue.isFullyDeferred($0) }.count) {
                        Image(systemName: "arrow.up.right")
                            .font(.monogrove(size: 9.5, weight: .semibold))
                            .foregroundStyle(theme.mutedSoft)
                    } content: {
                        if queue.releases.isEmpty {
                            emptyRow("No upgrades to review")
                        }
                        ForEach(queue.releases) { release in
                            let deferred = ReviewQueue.isFullyDeferred(release)
                            row(.release(release), label: release.package, detail: release.version, trailing: deferred ? "deferred" : "\(ReviewQueue.activeProjects(release).count)")
                                .opacity(deferred ? 0.6 : 1)
                        }
                    }
                    if !queue.guidance.isEmpty {
                        section("Maintenance guidance", count: queue.guidance.count) {
                            Image(systemName: "lightbulb")
                                .font(.monogrove(size: 10.5, weight: .medium))
                                .foregroundStyle(theme.mutedSoft)
                        } content: {
                            ForEach(queue.guidance) { note in
                                row(.guidance(note), label: note.package, detail: nil, trailing: nil)
                            }
                        }
                    }
                }
                .padding(.bottom, 10)
            }
            // A new order starts at the top of the list.
            .id(order)
            Divider()
            footer
        }
        .background(theme.secondarySurface)
    }

    /// By severity, each level is a group and its heading carries the only mark. By
    /// projects the levels mix, so each row shows its own.
    @ViewBuilder
    private var securityFindings: some View {
        if order == .severity, !queue.findings.isEmpty {
            ForEach(queue.findingsByLevel, id: \.level) { group in
                section(group.level.title, spoken: "\(group.level.title) security findings", count: group.findings.count) {
                    SeverityGlyph(level: group.level.glyphLevel, tone: group.level.palette)
                } content: {
                    ForEach(group.findings) { finding in
                        findingRow(finding, level: group.level, showsLevel: false)
                    }
                }
            }
        } else {
            section("Security findings", count: queue.findingsCount) {
                MonogroveIcon(name: "LucideShieldAlert", size: 14)
                    .foregroundStyle(theme.mutedSoft)
            } content: {
                if queue.findings.isEmpty {
                    emptyRow(queue.emptyFindingsSummary)
                }
                ForEach(queue.findings) { finding in
                    findingRow(finding, level: AdvisoryLevel(finding.severity), showsLevel: true)
                }
            }
        }
    }

    private func findingRow(_ finding: ReviewFinding, level: AdvisoryLevel, showsLevel: Bool) -> some View {
        row(
            .finding(finding),
            label: finding.package,
            detail: finding.version,
            trailing: "\(finding.exposures.count)",
            level: showsLevel ? level : nil
        )
        .accessibilityLabel("\(level.title) finding, \(finding.package) \(finding.version), \(ReviewFormat.count(finding.exposures.count, "project"))")
    }

    private func section<Glyph: View, Content: View>(
        _ title: String,
        spoken: String? = nil,
        count: Int?,
        @ViewBuilder glyph: () -> Glyph,
        @ViewBuilder content: () -> Content
    ) -> some View {
        // A section, not a stack, so the list only builds the rows on screen.
        Section {
            content()
        } header: {
            HStack(spacing: MonogroveMetrics.Layout.iconGap) {
                glyph()
                    .frame(width: MonogroveMetrics.Layout.iconColumn)
                    .accessibilityHidden(true)
                Text(title)
                    .accessibilityLabel(spoken ?? title)
                Spacer(minLength: 4)
                if let count {
                    Text("\(count)")
                        .font(MonogroveTypography.compactVersion)
                        .foregroundStyle(theme.muted)
                }
            }
            .font(MonogroveTypography.heading)
            .foregroundStyle(theme.secondaryInk)
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .padding(.top, 12)
            .padding(.bottom, 5)
            // Rows scroll under it.
            .background(theme.secondarySurface)
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)
        }
    }

    private func emptyRow(_ text: String) -> some View {
        Text(text)
            .font(MonogroveTypography.compact)
            .foregroundStyle(theme.muted)
            .padding(.leading, MonogroveMetrics.Layout.iconColumn + MonogroveMetrics.Layout.iconGap)
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Sidebar.packageRowHeight)
    }

    private func row(
        _ item: ReviewItem,
        label: String,
        detail: String?,
        trailing: String?,
        level: AdvisoryLevel? = nil
    ) -> some View {
        let isSelected = item.id == selectedID
        return Button { select(item.id) } label: {
            HStack(spacing: MonogroveMetrics.Layout.iconGap) {
                Group {
                    if let level {
                        SeverityGlyph(level: level.glyphLevel, tone: level.palette)
                    } else {
                        // Names line up under the heading's own.
                        Color.clear.frame(height: 1)
                    }
                }
                .frame(width: MonogroveMetrics.Layout.iconColumn)
                Text(label)
                    .font(MonogroveTypography.packageName)
                    .foregroundStyle(theme.ink)
                    .lineLimit(1)
                    .truncationMode(.middle)
                if let detail {
                    Text(detail)
                        .font(MonogroveTypography.compactVersion)
                        .foregroundStyle(isSelected ? theme.secondaryInk : theme.muted)
                        .lineLimit(1)
                        .layoutPriority(-1)
                }
                Spacer(minLength: 4)
                if let trailing {
                    Text(trailing)
                        .font(MonogroveTypography.compact)
                        .monospacedDigit()
                        .foregroundStyle(isSelected ? theme.secondaryInk : theme.muted)
                }
            }
            .padding(.horizontal, MonogroveMetrics.Layout.outset)
            .frame(height: MonogroveMetrics.Sidebar.highlightHeight)
            .background {
                if isSelected {
                    RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius)
                        .fill(theme.selection)
                }
            }
            .monogroveHoverSurface(cornerRadius: MonogroveMetrics.Control.standardRadius, isEnabled: !isSelected)
            .frame(height: MonogroveMetrics.Sidebar.packageRowHeight)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .padding(.horizontal, MonogroveMetrics.Layout.edge - MonogroveMetrics.Layout.outset)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private var footer: some View {
        let isSelected = selectedID == ReviewItem.incompleteChecks.id
        return Button {
            if queue.incompleteCount > 0 { select(ReviewItem.incompleteChecks.id) }
        } label: {
            HStack(spacing: MonogroveMetrics.Layout.iconGap) {
                Group {
                    if queue.incompleteCount > 0 {
                        Image(systemName: "exclamationmark.triangle")
                            .font(.monogrove(size: 10.5))
                            .foregroundStyle(theme.severityGraphic(.major))
                            .accessibilityHidden(true)
                    } else {
                        ReviewDot(color: theme.severityGraphic(.patch))
                    }
                }
                .frame(width: MonogroveMetrics.Layout.iconColumn)
                Text(queue.incompleteCount > 0 ? queue.incompleteSummary : "Every check completed")
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.secondaryInk)
                Spacer()
                if queue.incompleteCount > 0 {
                    Image(systemName: "chevron.right")
                        .font(.monogrove(size: 9, weight: .semibold))
                        .foregroundStyle(theme.mutedSoft)
                }
            }
            .padding(.horizontal, MonogroveMetrics.Layout.outset)
            .frame(height: MonogroveMetrics.Sidebar.highlightHeight)
            .background {
                if isSelected {
                    RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius)
                        .fill(theme.selection)
                }
            }
            .monogroveHoverSurface(
                cornerRadius: MonogroveMetrics.Control.standardRadius,
                isEnabled: queue.incompleteCount > 0 && !isSelected
            )
            .padding(.horizontal, MonogroveMetrics.Layout.edge - MonogroveMetrics.Layout.outset)
            .frame(height: MonogroveMetrics.Layout.footerHeight)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(queue.incompleteCount == 0)
        .accessibilityHint("Shows projects and packages whose checks could not be completed.")
    }
}

struct ReviewDot: View {
    let color: Color

    var body: some View {
        Circle()
            .fill(color)
            .frame(
                width: MonogroveMetrics.Control.statusDotSize,
                height: MonogroveMetrics.Control.statusDotSize
            )
            .accessibilityHidden(true)
    }
}

private struct ReviewSeparator: View {
    @Environment(MonogroveTheme.self) private var theme

    var body: some View {
        Rectangle()
            .fill(theme.line)
            .frame(width: MonogroveMetrics.Workspace.separatorWidth)
    }
}
