import SwiftUI

/// What updating the ticked projects will run, then what it did.
struct UpdatePanel: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    /// What is being updated, for before there is a plan to say so.
    let package: String?

    private var state: UpdatePlanState { coordinator.update }

    var body: some View {
        VStack(spacing: 0) {
            if state.isExecuting {
                header("Updating \(name)", detail: progressSummary)
                working(value: state.progress.map { Double($0.done) / Double(max($0.total, 1)) }, detail: state.progress?.current?.project)
            } else if let result = state.result {
                UpdateResult(result: result, coordinator: coordinator)
            } else if state.plan != nil || !state.blocked.isEmpty {
                plan
            } else if let error = state.errorMessage {
                header("Can’t update \(name)", detail: "Nothing has changed.")
                ScrollView {
                    message(error)
                        .padding(MonogroveMetrics.Layout.edge)
                }
                footer
            } else {
                header("Update \(name)", detail: "Nothing changes yet")
                working(value: nil, detail: "Working out the commands")
            }
        }
        .background(theme.secondarySurface)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Update")
    }

    private var name: String { state.plan?.package ?? package ?? "package" }

    private func header(_ title: String, detail: String) -> some View {
        PanelHeader(title: title, detail: detail)
    }

    // MARK: Working

    private var progressSummary: String {
        guard let progress = state.progress else { return "Starting" }
        return "\(progress.done) of \(progress.total) done"
    }

    private func working(value: Double?, detail: String?) -> some View {
        VStack(spacing: 12) {
            if let value {
                ProgressView(value: value)
                    .tint(theme.accent)
                    .frame(maxWidth: 240)
            } else {
                ProgressView()
                    .controlSize(.small)
            }
            if let detail {
                Text(detail)
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.muted)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(state.isExecuting ? "Updating \(name)" : "Preparing the preview")
        .accessibilityValue(state.progress.map { "\($0.done) of \($0.total)" } ?? "")
    }

    // MARK: Preview

    @ViewBuilder
    private var plan: some View {
        let ready = state.plan?.projects ?? []
        PanelHeader(title: title(ready), detail: standing(ready))
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                if !state.blocked.isEmpty {
                    PanelHeading("Can’t update yet")
                    ForEach(state.blocked) { target in
                        UpdateTargetRow(target: target, package: name, reason: Self.missing(target))
                    }
                    if !ready.isEmpty { PanelHeading("Ready") }
                }
                ForEach(ready) { UpdateTargetRow(target: $0, package: name) }
                notes(ready)
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .padding(.top, state.blocked.isEmpty ? 6 : 0)
            .padding(.bottom, MonogroveMetrics.Layout.edge)
        }
        footer
    }

    private func title(_ ready: [UpdateTarget]) -> String {
        let versions = Set((ready + state.blocked).filter { $0.package == nil || $0.package == name }.map(\.newVersion))
        guard versions.count == 1, let version = versions.first, version != UpdateTarget.newestAllowed else { return "Update \(name)" }
        return "Update to \(version)"
    }

    private func standing(_ ready: [UpdateTarget]) -> String {
        let count = coordinator.projectCount(ready)
        if !state.blocked.isEmpty {
            return "\(count) of \(TextFormat.count(coordinator.projectCount(ready + state.blocked), "project")) ready"
        }
        guard let page = coordinator.packagePage else { return TextFormat.count(count, "project") }
        let places = page.versions.filter { page.canTick($0, strategy: coordinator.strategy(for: page)) }
        let total = Set(places.flatMap(\.places).map(\.path)).count
        if count < total { return "\(count) of the \(total) projects behind" }
        return total == 1 ? "The only project behind" : "All \(total) projects behind"
    }

    private static func missing(_ target: UpdateTarget) -> String {
        let name = target.missingPackageManager ?? target.packageManager
        return "\(name) isn’t installed. Install it, then rescan."
    }

    @ViewBuilder
    private func notes(_ ready: [UpdateTarget]) -> some View {
        if let plan = state.plan {
            VStack(alignment: .leading, spacing: 10) {
                let others = plan.otherAffectedProjects
                if !others.isEmpty {
                    Text("Also changes what \(others.formatted(.list(type: .and))) \(others.count == 1 ? "installs" : "install"), because of a shared lockfile.")
                        .foregroundStyle(theme.secondaryInk)
                }
                let repositories = Set(ready.compactMap { coordinator.repository(of: $0.project)?.path })
                    .compactMap { path in coordinator.workspace.snapshot?.repositories.first { $0.path == path } }
                let untracked = repositories.filter { !$0.inGit }.map(\.name).sorted()
                if repositories.contains(where: \.inGit) {
                    HStack(alignment: .firstTextBaseline, spacing: MonogroveMetrics.Layout.iconGap) {
                        PanelTick()
                        Text(repositories.count == 1 ? "No uncommitted dependency changes" : "No uncommitted dependency changes in any")
                            .foregroundStyle(theme.secondaryInk)
                    }
                }
                if !untracked.isEmpty {
                    Text("Not in Git, so there’s no way back: \(untracked.formatted(.list(type: .and))).")
                        .foregroundStyle(theme.secondaryInk)
                }
            }
            .font(MonogroveTypography.compact)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.top, 14)
        }
    }

    private func message(_ text: String) -> some View {
        Text(TextFormat.sentence(text))
            .font(MonogroveTypography.reading)
            .foregroundStyle(theme.secondaryInk)
            .lineSpacing(4)
            .fixedSize(horizontal: false, vertical: true)
            .textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var footer: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let error = state.errorMessage, state.plan != nil {
                HStack(alignment: .firstTextBaseline, spacing: MonogroveMetrics.Layout.iconGap) {
                    SeverityGlyph(level: .alert)
                        .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 2 }
                    message(error)
                }
            }
            if state.plan != nil {
                Text("Install scripts may run. Tests and builds won’t.")
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.muted)
            }
            HStack {
                Button("Close", action: coordinator.resetUpdate)
                    .buttonStyle(MonogroveButtonStyle())
                Spacer()
                if let plan = state.plan {
                    let count = TextFormat.count(coordinator.projectCount(plan.projects), "project")
                    Button("Update \(count)\(coordinator.runNeedsConfirmation ? "…" : "")", action: coordinator.requestRun)
                        .buttonStyle(MonogroveButtonStyle(kind: .primary))
                }
            }
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.vertical, state.plan == nil ? 9 : 12)
        .overlay(alignment: .top) { Rectangle().fill(theme.line).frame(height: 1) }
    }
}

// MARK: - Parts

private struct PanelHeader: View {
    @Environment(MonogroveTheme.self) private var theme

    let title: String
    let detail: String

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(title)
                .font(MonogroveTypography.detailTitle)
                .foregroundStyle(theme.ink)
                .accessibilityAddTraits(.isHeader)
            Text(detail)
                .font(MonogroveTypography.compactVersion)
                .foregroundStyle(theme.muted)
        }
        .lineLimit(1)
        .truncationMode(.middle)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.headerHeight)
        Divider()
    }
}

private struct PanelHeading: View {
    @Environment(MonogroveTheme.self) private var theme

    let title: String

    init(_ title: String) { self.title = title }

    var body: some View {
        Text(title)
            .font(MonogroveTypography.heading)
            .foregroundStyle(theme.ink)
            .padding(.top, 16)
            .padding(.bottom, 4)
            .accessibilityAddTraits(.isHeader)
    }
}

private struct PanelTick: View {
    @Environment(MonogroveTheme.self) private var theme

    var body: some View {
        MonogroveIcon(name: "LucideCheck", size: MonogroveMetrics.Layout.iconColumn)
            .foregroundStyle(theme.severityGraphic(.patch))
            .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 2 }
    }
}

extension UpdateTarget {
    /// What the helper calls the newest version that the packages asking for one allow.
    static let newestAllowed = "compatible refresh"
}

/// One project to update: the versions and the exact command.
struct UpdateTargetRow: View {
    @Environment(MonogroveTheme.self) private var theme

    let target: UpdateTarget
    /// What the whole update is for. A row says so when it changes another package.
    let package: String
    /// Why it can't run, in place of its command.
    var reason: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(target.project)
                    .font(MonogroveTypography.reading)
                    .foregroundStyle(theme.ink)
                    .truncationMode(.middle)
                Spacer(minLength: 0)
                HStack(spacing: 4) {
                    if let other = target.package, other != package {
                        Text(other)
                            .foregroundStyle(theme.muted)
                    }
                    Text(target.oldVersion)
                        .foregroundStyle(theme.muted)
                    MonogroveIcon(name: "LucideArrowRight", size: 10)
                        .foregroundStyle(theme.mutedSoft)
                    Text(target.newVersion == UpdateTarget.newestAllowed ? "newest allowed" : target.newVersion)
                        .foregroundStyle(theme.ink)
                }
                .font(MonogroveTypography.compactVersion)
                .layoutPriority(1)
            }
            .lineLimit(1)
            Text(reason ?? target.command)
                .font(MonogroveTypography.compact)
                .foregroundStyle(reason == nil ? theme.muted : theme.secondaryInk)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
            if reason == nil, let catalog = target.catalogFile {
                Text("Changes the catalog in \((catalog as NSString).lastPathComponent)")
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.muted)
            }
        }
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .bottom) { Rectangle().fill(theme.line).frame(height: 1) }
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Result

private struct UpdateResult: View {
    let result: UpdateRun
    let coordinator: AppCoordinator

    private var failed: [UpdateTarget] { result.projects.filter { $0.success != true } }
    private var updated: [UpdateTarget] { result.projects.filter { $0.success == true } }

    var body: some View {
        let failed = failed
        PanelHeader(title: title, detail: updated.isEmpty ? "Nothing was updated." : "Not committed. Tests and builds not run.")
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                if !failed.isEmpty {
                    PanelHeading("Failed")
                    ForEach(failed) { ResultRow(target: $0) }
                    if !updated.isEmpty { PanelHeading("Updated") }
                }
                ForEach(updated) { ResultRow(target: $0) }
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .padding(.top, failed.isEmpty ? 6 : 0)
            .padding(.bottom, MonogroveMetrics.Layout.edge)
        }
        Divider()
        HStack {
            if failed.isEmpty { Spacer() }
            Button("Done", action: coordinator.resetUpdate)
                .buttonStyle(MonogroveButtonStyle(kind: failed.isEmpty ? .primary : .secondary))
            if !failed.isEmpty {
                Spacer()
                let count = coordinator.projectCount(failed)
                Button("Retry \(count == 1 ? failed[0].project : TextFormat.count(count, "project"))") {
                    Task { await coordinator.retry() }
                }
                .buttonStyle(MonogroveButtonStyle(kind: .primary))
                .disabled(coordinator.workspace.phase != .ready)
                .help("Preview the update again for what failed")
            }
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.footerHeight)
    }

    private var title: String {
        let all = coordinator.projectCount(result.projects)
        if failed.isEmpty { return "\(result.package) updated in \(TextFormat.count(all, "project"))" }
        return "\(result.package) failed in \(coordinator.projectCount(failed)) of \(TextFormat.count(all, "project"))"
    }
}

private struct ResultRow: View {
    @Environment(MonogroveTheme.self) private var theme
    @State private var isOpen = false

    let target: UpdateTarget

    private var succeeded: Bool { target.success == true }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            if hasMore {
                Button { isOpen.toggle() } label: { headline.contentShape(Rectangle()) }
                    .buttonStyle(.plain)
                    .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
            } else {
                headline
            }
            VStack(alignment: .leading, spacing: 4) {
                ForEach(reasons, id: \.self) { Text($0).foregroundStyle(theme.secondaryInk) }
                if let files = target.changedFiles, !files.isEmpty {
                    Text(isOpen ? files.joined(separator: "\n") : Set(files.map { ($0 as NSString).lastPathComponent }).sorted().joined(separator: ", "))
                        .foregroundStyle(theme.muted)
                }
                if isOpen { evidence }
            }
            .font(MonogroveTypography.compact)
            .fixedSize(horizontal: false, vertical: true)
            .textSelection(.enabled)
            .padding(.leading, MonogroveMetrics.Layout.iconColumn + MonogroveMetrics.Layout.iconGap)
        }
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .bottom) { Rectangle().fill(theme.line).frame(height: 1) }
        .accessibilityElement(children: .contain)
    }

    private var headline: some View {
        HStack(alignment: .firstTextBaseline, spacing: MonogroveMetrics.Layout.iconGap) {
            if succeeded {
                PanelTick()
            } else {
                SeverityGlyph(level: .alert)
                    .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 2 }
            }
            Text(target.project)
                .font(MonogroveTypography.reading)
                .foregroundStyle(theme.ink)
                .truncationMode(.middle)
            Spacer(minLength: 0)
            Text(version)
                .font(MonogroveTypography.compactVersion)
                .foregroundStyle(succeeded ? theme.ink : theme.muted)
                .layoutPriority(1)
            if hasMore {
                MonogroveIcon(name: "LucideChevronRight", size: 14)
                    .foregroundStyle(theme.mutedSoft)
                    .rotationEffect(.degrees(isOpen ? 90 : 0))
                    .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 2 }
            }
        }
        .lineLimit(1)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(target.project), \(succeeded ? "updated" : "failed"), \(version)")
    }

    private var version: String {
        if target.outcomeUnknown == true { return "Unknown" }
        if !succeeded { return "Still \(target.oldVersion)" }
        guard target.newVersion == UpdateTarget.newestAllowed else { return target.newVersion }
        return Set((target.observed ?? []).map(\.version)).sorted().joined(separator: ", ")
    }

    private var reasons: [String] {
        var lines: [String] = []
        if let missing = target.missingPackageManager {
            lines.append("\(missing) isn’t installed. Install it, then rescan.")
        } else if let error = target.error {
            lines.append(TextFormat.sentence(error))
        }
        if target.outcomeUnknown == true {
            lines.append("Check this project before retrying. The update may have gone through.")
        } else if target.mutationApplied == true, !succeeded {
            lines.append("Its files changed before the command failed.")
        }
        if let package = target.securityPackage, target.securityVerified == false {
            lines.append("\(package) still has a known security problem.")
        }
        return lines
    }

    private var hasMore: Bool {
        !(target.changedFiles ?? []).isEmpty || !(target.output ?? "").isEmpty || target.securityVerified == true || !remaining.isEmpty
    }

    /// Security problems a check found after the update.
    private var remaining: [String] {
        Set(((target.observed ?? []) + (target.securityObserved ?? [])).flatMap { $0.remainingAdvisories ?? [] }).sorted()
    }

    @ViewBuilder
    private var evidence: some View {
        Text(target.command)
            .foregroundStyle(theme.muted)
        if let package = target.securityPackage, target.securityVerified == true {
            Text("Checked afterwards: \(package) has no known security problem.")
                .foregroundStyle(theme.secondaryInk)
        }
        if !remaining.isEmpty {
            Text("Still affected by \(remaining.formatted(.list(type: .and))).")
                .foregroundStyle(theme.secondaryInk)
        }
        if let output = target.output, !output.isEmpty {
            Text(output)
                .font(MonogroveTypography.command)
                .foregroundStyle(theme.secondaryInk)
                .padding(.top, 4)
        }
        if target.outputTruncated == true || target.outputOmitted == true {
            Text(target.outputOmitted == true ? "Some output was left out because it was too long." : "Output cut short.")
                .foregroundStyle(theme.muted)
        }
    }
}
