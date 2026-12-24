import AppKit
import SwiftUI

struct UpdateInspector: View {
    @Environment(MonogroveTheme.self) private var theme
    @State private var restoreRunButtonFocus = false
    let coordinator: AppCoordinator

    var body: some View {
        VStack(spacing: 0) {
            inspectorHeader
            Divider()
            if coordinator.update.isExecuting {
                UpdateProgressView(progress: coordinator.update.progress)
            } else if let result = coordinator.update.result {
                UpdateResultView(result: result, coordinator: coordinator)
            } else if let plan = coordinator.update.plan {
                UpdatePlanView(
                    plan: plan,
                    coordinator: coordinator,
                    restoreRunButtonFocus: restoreRunButtonFocus
                )
            } else {
                EmptyPlanView(coordinator: coordinator)
            }
            if let error = coordinator.update.errorMessage {
                Divider()
                Label(error, systemImage: "exclamationmark.triangle")
                    .labelStyle(IconColumnLabelStyle())
                    .font(.monogrove(size: 11.5))
                    .foregroundStyle(theme.severity(.critical))
                    .padding(.horizontal, MonogroveMetrics.Layout.edge)
                    .padding(.vertical, 10)
                    .frame(maxWidth: .infinity, minHeight: MonogroveMetrics.Layout.footerHeight, alignment: .leading)
                    .accessibilityLabel("Update error: \(error)")
            }
        }
        .background(theme.secondarySurface)
        .onChange(of: coordinator.presentedSheet == nil) { _, isDismissed in
            restoreRunButtonFocus = isDismissed && coordinator.update.plan != nil
        }
    }

    private var inspectorHeader: some View {
        HStack(spacing: 8) {
            Text("Update plan")
                .font(.monogrove(size: 12, weight: .medium))
                .foregroundStyle(theme.secondaryInk)
            Spacer()
            MonogroveTabs(
                accessibilityLabel: "Update strategy",
                options: [
                    (title: "Fix", value: UpdateStrategy.security),
                    (title: "Range", value: UpdateStrategy.currentRange),
                    (title: "Next", value: UpdateStrategy.nextMajor),
                    (title: "Latest", value: UpdateStrategy.latest)
                ],
                selection: Binding(
                    get: { coordinator.update.strategy },
                    set: { strategy in
                        Task { await coordinator.changeUpdateStrategy(strategy) }
                    }
                )
            )
            .accessibilityHint("Chooses how far to update each package.")
            .selectableOutset(.trailing)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.bandHeight)
    }
}

private struct EmptyPlanView: View {
    @Environment(MonogroveTheme.self) private var theme
    let coordinator: AppCoordinator

    var body: some View {
        VStack(spacing: 12) {
            Spacer()
            MonogroveIcon(name: "LucideSquareTerminal", size: 18)
                .foregroundStyle(theme.mutedSoft)
                .accessibilityHidden(true)
            Text(emptyMessage)
                .font(MonogroveTypography.compact)
                .foregroundStyle(theme.muted)
            if !coordinator.selection.selectedProjectNames.isEmpty {
                Button {
                    Task {
                        await coordinator.planSelectedProjects(strategy: coordinator.update.strategy)
                    }
                } label: {
                    Label("Dry run all updates", systemImage: "square.stack.3d.up")
                        .font(.monogrove(size: 12, weight: .medium))
                }
                .buttonStyle(MonogroveButtonStyle())
                .disabled(coordinator.update.isPlanning)
                .accessibilityHint("Creates a dry run for every outdated dependency in the selected projects.")
            }
            Spacer()
        }
        .padding(20)
    }

    private var emptyMessage: String {
        coordinator.selectedPackage == nil ? "No package selected" : "No dry run yet"
    }
}

private struct UpdatePlanView: View {
    @Environment(MonogroveTheme.self) private var theme
    let plan: UpdatePlan
    let coordinator: AppCoordinator
    let restoreRunButtonFocus: Bool

    private var isSinglePackage: Bool {
        (plan.projectScope ?? []).isEmpty
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(planHeadline)
                    .font(MonogroveTypography.sectionTitle)
                    .foregroundStyle(theme.ink)
                    .lineLimit(1)
                Spacer(minLength: 8)
                Text(planSubline)
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.muted)
                    .lineLimit(1)
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.bandHeight)
            Divider()
            if plan.impactedProjects != nil || !(plan.gitStatus ?? [:]).isEmpty {
                PlanEvidence(plan: plan)
                Divider()
            }
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(plan.projects) { target in
                        PlanTargetRow(target: target, showsPackage: !isSinglePackage)
                        Divider()
                            .padding(.horizontal, MonogroveMetrics.Layout.edge)
                    }
                }
            }
            .background(theme.surface)
            Divider()
            VStack(alignment: .leading, spacing: 10) {
                if let verification = plan.verification {
                    Text(verification)
                        .font(MonogroveTypography.compact)
                        .foregroundStyle(theme.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                HStack {
                    Button("Back") {
                        coordinator.resetReviewedPlan()
                    }
                    .accessibilityHint("Discards this reviewed plan without changing project files.")
                    Spacer()
                    NativeFocusButton(
                        title: "Run update…",
                        emphasis: .prominent(MonogroveColors.accent),
                        requestsFocus: restoreRunButtonFocus,
                        accessibilityHint: coordinator.runNeedsConfirmation
                            ? "Opens a confirmation sheet. No command runs yet."
                            : "Runs the reviewed update plan.",
                        action: coordinator.requestRun
                    )
                    .fixedSize()
                }
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .padding(.vertical, plan.verification == nil ? 0 : 12)
            .frame(minHeight: MonogroveMetrics.Layout.footerHeight)
        }
    }

    private var planHeadline: String {
        guard !(plan.projectScope ?? []).isEmpty else { return plan.package }
        return "All outdated packages"
    }

    private var planSubline: String {
        let scope = plan.projectScope ?? []
        guard !scope.isEmpty else {
            return "\(plan.count) project\(plan.count == 1 ? "" : "s")"
        }
        if scope.count == 1 {
            return "\(plan.count) package\(plan.count == 1 ? "" : "s") in \(scope[0])"
        }
        return "\(plan.count) package\(plan.count == 1 ? "" : "s") across \(scope.count) projects"
    }
}

/// One target in a dry-run plan: where it lands, the exact command, and the
/// version move. Rows are ruled, not boxed, so a long plan reads as one list.
private struct PlanTargetRow: View {
    @Environment(MonogroveTheme.self) private var theme

    let target: UpdateTarget
    let showsPackage: Bool

    private var title: String {
        showsPackage ? (target.package ?? target.project) : target.project
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(title)
                    .font(MonogroveTypography.rowTitle)
                    .foregroundStyle(theme.ink)
                if showsPackage, target.package != nil {
                    Text(target.project)
                        .font(MonogroveTypography.body)
                        .foregroundStyle(theme.muted)
                }
                Spacer(minLength: 8)
                HStack(spacing: 4) {
                    Text(target.oldVersion)
                        .foregroundStyle(theme.muted)
                    Image(systemName: "arrow.right")
                        .imageScale(.small)
                        .foregroundStyle(theme.mutedSoft)
                    Text(target.newVersion)
                        .foregroundStyle(theme.secondaryInk)
                }
                .font(MonogroveTypography.compactVersion)
                .layoutPriority(1)
            }
            .lineLimit(1)
            Text(target.command)
                .font(MonogroveTypography.command)
                .foregroundStyle(theme.secondaryInk)
                .lineLimit(2)
                .textSelection(.enabled)
            HStack(spacing: 10) {
                Text(target.kindLabel)
                if let catalog = target.catalogFile {
                    Text("Catalog in \((catalog as NSString).lastPathComponent)")
                }
            }
            .font(MonogroveTypography.compact)
            .foregroundStyle(theme.muted)
            .lineLimit(1)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}

private struct UpdateProgressView: View {
    let progress: UpdateProgress?

    var body: some View {
        VStack(spacing: 14) {
            ProgressView(
                value: Double(progress?.done ?? 0),
                total: Double(max(progress?.total ?? 1, 1))
            )
            .frame(maxWidth: 240)
            Text("Running update")
                .font(.monogrove(size: 16, weight: .semibold))
            if let progress {
                Text("\(progress.done) of \(progress.total)")
                    .foregroundStyle(.secondary)
                if let current = progress.current {
                    Text(current.project)
                        .font(MonogroveTypography.compact)
                }
            } else {
                Text("Starting package manager…")
                    .foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .combine)
    }
}

private struct UpdateResultView: View {
    @Environment(MonogroveTheme.self) private var theme

    let result: UpdateRun
    let coordinator: AppCoordinator

    private var missingTools: [(name: String, count: Int)] {
        let grouped = Dictionary(
            grouping: result.projects.compactMap(\.missingPackageManager),
            by: { $0 }
        )
        return grouped.map { ($0.key, $0.value.count) }.sorted { $0.name < $1.name }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    Label(
                        result.updated == result.count ? "Update complete" : "Update finished with errors",
                        systemImage: result.updated == result.count ? "checkmark.circle" : "exclamationmark.triangle"
                    )
                    .labelStyle(IconColumnLabelStyle())
                    .imageScale(.small)
                    .font(.monogrove(size: 15, weight: .semibold))
                    Text("\(result.updated) of \(ReviewFormat.count(result.count, "update")) applied.")
                        .font(.monogrove(size: 12))
                        .foregroundStyle(.secondary)
                        .padding(.leading, MonogroveMetrics.Layout.iconColumn + MonogroveMetrics.Layout.iconGap)
                }
                Spacer(minLength: 0)
                Button("Done") {
                    coordinator.clearUpdateSummary()
                }
                .accessibilityHint("Dismisses this summary and returns to update planning.")
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.doubleBandHeight)
            Divider()
            if !missingTools.isEmpty {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(missingTools, id: \.name) { tool in
                        InspectorNotice(
                            systemImage: "exclamationmark.triangle",
                            text: "\(tool.name) is unavailable for \(ReviewFormat.count(tool.count, "update")). Install \(tool.name), then rescan and try again.",
                            tone: .major
                        )
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(theme.severityGraphic(.major).opacity(0.10))
                Divider()
            }
            if result.projects.contains(where: { $0.observed != nil || $0.changedFiles != nil }) {
                InspectorNotice(
                    systemImage: "info.circle",
                    text: "Dependencies were updated, but no tests or builds were run."
                )
                Divider()
            }
            List(result.projects) { target in
                VStack(spacing: 0) {
                    HStack(alignment: .firstTextBaseline, spacing: MonogroveMetrics.Layout.iconGap) {
                        Image(systemName: target.success == true ? "checkmark.circle.fill" : "xmark.circle.fill")
                            .foregroundStyle(theme.severityGraphic(target.success == true ? .patch : .critical))
                            .frame(width: MonogroveMetrics.Layout.iconColumn)
                            .accessibilityLabel(target.success == true ? "Succeeded" : "Failed")
                        VStack(alignment: .leading, spacing: 5) {
                            VStack(alignment: .leading, spacing: 3) {
                                Text(target.project).font(.monogrove(size: 12, weight: .semibold))
                                if let error = target.error {
                                    Text(error).font(.monogrove(size: 11)).foregroundStyle(.secondary)
                                }
                                if target.outcomeUnknown == true {
                                    Text("Outcome unknown")
                                        .font(.monogrove(size: 10.5, weight: .semibold))
                                } else if target.mutationApplied == true, target.success != true {
                                    Text("Dependency files changed before the command failed. Review the changed files.")
                                        .font(.monogrove(size: 10.5))
                                }
                            }
                            if !(target.changedFiles ?? []).isEmpty || !(target.observed ?? []).isEmpty || target.securityPackage != nil {
                                TargetEvidence(target: target)
                            }
                            if let output = target.output, !output.isEmpty {
                                DisclosureGroup("Command output") {
                                    Text(output)
                                        .font(.monogrove(size: 10.5, design: .monospaced))
                                        .textSelection(.enabled)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                }
                                .font(.monogrove(size: 10.5))
                            }
                            if target.outputTruncated == true || target.outputOmitted == true {
                                Text(
                                    target.outputOmitted == true
                                        ? "Some command output was left out because it was too long."
                                        : "Command output was truncated."
                                )
                                .font(.monogrove(size: 10.5))
                                .foregroundStyle(.secondary)
                            }
                        }
                    }
                    .padding(.horizontal, MonogroveMetrics.Layout.edge - MonogroveMetrics.Layout.outset)
                    .padding(.vertical, 10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .accessibilityElement(children: .contain)
                    Divider()
                        .padding(.horizontal, MonogroveMetrics.Layout.edge - MonogroveMetrics.Layout.outset)
                }
                .monogroveListRow()
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .disclosureGroupStyle(RowDisclosureStyle())
            .background(theme.surface)
            .accessibilityLabel("Update results")
        }
    }
}

/// A compact amber band for anything in the plan or result that the user should
/// weigh before running it. It matches the lifecycle-script notice.
private struct InspectorNotice: View {
    @Environment(MonogroveTheme.self) private var theme

    let systemImage: String
    let text: String
    var tone: Severity = .unknown

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: MonogroveMetrics.Layout.iconGap) {
            Image(systemName: systemImage)
                .font(.monogrove(size: 10.5))
                .frame(width: MonogroveMetrics.Layout.iconColumn)
                .foregroundStyle(tone == .unknown ? theme.mutedSoft : theme.severityGraphic(tone))
            Text(text)
                .font(.monogrove(size: 11.5))
                .foregroundStyle(tone == .unknown ? theme.muted : theme.severity(tone))
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.vertical, 8)
    }
}

private struct PlanEvidence: View {
    @Environment(MonogroveTheme.self) private var theme

    let plan: UpdatePlan

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let affected = plan.impactedProjects, !affected.isEmpty {
                InspectorNotice(
                    systemImage: "point.3.connected.trianglepath.dotted",
                    text: "Shared dependency also used by " + affected.joined(separator: ", "),
                    tone: .major
                )
            }
            let status = plan.gitStatus ?? [:]
            if !status.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    InspectorNotice(systemImage: "doc.badge.ellipsis", text: "Git status", tone: .unknown)
                        .padding(.bottom, -6)
                    ForEach(status.keys.sorted(), id: \.self) { path in
                        HStack(spacing: 6) {
                            Text(status[path] ?? "")
                                .foregroundStyle(theme.muted)
                            Text(path)
                                .foregroundStyle(theme.secondaryInk)
                                .lineLimit(1)
                                .truncationMode(.head)
                        }
                        .font(.monogrove(size: 11, design: .monospaced))
                        .textSelection(.enabled)
                    }
                    .padding(.horizontal, MonogroveMetrics.Layout.edge)
                    .padding(.leading, MonogroveMetrics.Layout.iconColumn + MonogroveMetrics.Layout.iconGap)
                }
                .padding(.bottom, 8)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(theme.surface.opacity(0.5))
    }
}

private struct TargetEvidence: View {
    @Environment(MonogroveTheme.self) private var theme

    let target: UpdateTarget

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            if let files = target.changedFiles, !files.isEmpty {
                ForEach(files, id: \.self) { file in
                    Text(file)
                        .font(.monogrove(size: 10.5, design: .monospaced))
                        .foregroundStyle(theme.muted)
                        .lineLimit(1)
                        .truncationMode(.head)
                        .textSelection(.enabled)
                }
            }
            ForEach(Array((target.observed ?? []).enumerated()), id: \.offset) { _, observed in
                observation(observed)
            }
            if let securityPackage = target.securityPackage, let verified = target.securityVerified {
                Label(
                    verified ? "\(securityPackage) security fix verified" : "\(securityPackage) security fix not verified",
                    systemImage: verified ? "checkmark.shield" : "exclamationmark.shield"
                )
                .font(.monogrove(size: 11, weight: .medium))
                .foregroundStyle(verified ? theme.severity(.patch) : theme.severity(.critical))
                ForEach(Array((target.securityObserved ?? []).enumerated()), id: \.offset) { _, observed in
                    observation(observed)
                }
            }
        }
    }

    private func observation(_ observed: ObservedDependency) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 5) {
                Text(observed.project)
                Text(observed.version)
                    .font(MonogroveTypography.compactVersion)
                Text("·").foregroundStyle(theme.mutedSoft)
                Text("security \(observed.advisoryStatus)")
            }
            .font(.monogrove(size: 11))
            .foregroundStyle(theme.muted)
            .lineLimit(1)
            if let remaining = observed.remainingAdvisories, !remaining.isEmpty {
                Text("Remaining \(Text(remaining.joined(separator: ", ")).font(.monogrove(size: 10.5, design: .monospaced)))")
                    .font(.monogrove(size: 10.5))
                    .foregroundStyle(theme.severity(.critical))
                    .textSelection(.enabled)
            }
        }
    }
}
