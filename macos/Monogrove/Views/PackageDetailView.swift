import SwiftUI

struct PackageDetail: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator

    var body: some View {
        Group {
            if let package = coordinator.selectedPackage {
                SelectedPackageDetail(package: package, coordinator: coordinator)
            } else {
                ContentUnavailableView("Select a package", systemImage: "shippingbox")
            }
        }
        .background(theme.surface)
    }
}

private struct SelectedPackageDetail: View {
    let package: PackageSpread
    let coordinator: AppCoordinator

    var body: some View {
        VStack(spacing: 0) {
            PackageDetailHeader(package: package, coordinator: coordinator)
            if PackageNotices.hasContent(package: package, coordinator: coordinator) {
                Divider()
                PackageNotices(package: package, coordinator: coordinator)
            }
            Divider()
            GeometryReader { geometry in
                VerticalDetailSplit {
                    VersionUsageList(package: package, coordinator: coordinator)
                } bottom: {
                    PackageProjectUsageCollection(coordinator: coordinator)
                }
                .frame(width: geometry.size.width, height: geometry.size.height)
            }
        }
    }
}

private struct PackageDetailHeader: View {
    @Environment(MonogroveTheme.self) private var theme

    let package: PackageSpread
    let coordinator: AppCoordinator

    private var selectedProjectCount: Int {
        coordinator.selection.selectedUsageProjectNames.count
    }

    private var isReviewDisabled: Bool {
        coordinator.update.isPlanning
            || package.worstSeverity == .current
            || coordinator.selection.selectedUsageProjectNames.isEmpty
    }

    var body: some View {
        HStack(spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(package.name)
                    .font(MonogroveTypography.detailTitle)
                    .foregroundStyle(theme.ink)
                    .lineLimit(1)
                    .textSelection(.enabled)
                summary
            }
            Spacer(minLength: 0)
            if package.checks != nil {
                AdvisoryPermissionMenu(package: package, coordinator: coordinator)
            }
            Button("Write prompt", action: writePrompt)
                .buttonStyle(MonogroveButtonStyle())
                .disabled(package.worstSeverity == .current || coordinator.selection.selectedUsageProjectNames.isEmpty)
                .help("Write a prompt for your coding agent")
            reviewButton
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.doubleBandHeight)
    }

    /// The one line under the name: how widely the package is spread and
    /// what it could move to. The version stays tabular so it reads as a value.
    private var summary: some View {
        HStack(spacing: 10) {
            Text(spread)
            if !package.latestVersion.isEmpty {
                Text("Latest \(Text(package.latestVersion).font(MonogroveTypography.version).foregroundStyle(theme.secondaryInk))")
            }
            if package.isCatalog == true {
                Text("Catalog")
            }
            if package.isInternal {
                Text("Internal")
            }
        }
        .font(MonogroveTypography.metadata)
        .foregroundStyle(theme.muted)
        .lineLimit(1)
    }

    private var spread: String {
        let versions = package.versionSpread.count
        let projects = package.projectCount
        return "\(versions) version\(versions == 1 ? "" : "s") across \(projects) project\(projects == 1 ? "" : "s")"
    }

    private var reviewButton: some View {
        Button(action: reviewUpdate) {
            HStack(spacing: 6) {
                // The label keeps its width while planning, so nothing beside it moves.
                Text("Dry run")
                    .opacity(coordinator.update.isPlanning ? 0 : 1)
                    .overlay {
                        if coordinator.update.isPlanning {
                            ProgressView().controlSize(.mini)
                        }
                    }
                if selectedProjectCount > 0 {
                    MonogroveButtonCount(count: selectedProjectCount)
                }
            }
        }
        .buttonStyle(MonogroveButtonStyle(kind: .primary))
        .disabled(isReviewDisabled)
        .accessibilityLabel("Dry run")
        .accessibilityValue(ReviewFormat.count(selectedProjectCount, "project"))
        .accessibilityHint("Creates a dry-run plan. It does not change project files.")
    }

    private func writePrompt() {
        coordinator.openPrompt(
            .update,
            strategy: coordinator.update.strategy,
            package: package.name,
            projects: coordinator.selection.selectedUsageProjectNames
        )
    }

    private func reviewUpdate() {
        Task {
            await coordinator.planSelectedPackage(strategy: coordinator.update.strategy)
        }
    }
}

/// Package-level security permission. Public OSV lookups send the package
/// name off the machine, so the choice stays explicit but out of the way.
private struct AdvisoryPermissionMenu: View {
    @Environment(MonogroveTheme.self) private var theme

    let package: PackageSpread
    let coordinator: AppCoordinator

    private var name: String { package.registryName ?? package.name }

    var body: some View {
        Menu {
            Button("Allow public security lookup") {
                Task { await coordinator.setAdvisoryPermission(name, allowed: true) }
            }
            Button("Revoke public security lookup") {
                Task { await coordinator.setAdvisoryPermission(name, allowed: false) }
            }
        } label: {
            MonogroveIcon(name: "LucideShieldAlert", size: 14)
                .foregroundStyle(theme.muted)
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .frame(
            minWidth: MonogroveMetrics.Control.minimumHitRegion,
            minHeight: MonogroveMetrics.Control.minimumHitRegion
        )
        .help("Sends this package name to OSV.dev for security checks. Applies only to this registry.")
        .accessibilityLabel("Security lookup permission")
    }
}

private struct PackageNotices: View {
    @Environment(MonogroveTheme.self) private var theme

    let package: PackageSpread
    let coordinator: AppCoordinator
    @State private var showsChecks = false

    static func hasContent(package: PackageSpread, coordinator: AppCoordinator) -> Bool {
        !(package.advisories ?? []).isEmpty
            || !coordinator.visibleGuidance(for: package).isEmpty
            || release(package: package, coordinator: coordinator) != nil
            || !incompleteChecks(package).isEmpty
    }

    private static func release(package: PackageSpread, coordinator: AppCoordinator) -> ReleaseEvidence? {
        coordinator.workspace.snapshot?.releases?.first {
            $0.package == (package.registryName ?? package.name) && $0.reviewCandidate == true
        }
    }

    private static func incompleteChecks(_ package: PackageSpread) -> [DependencyCheck] {
        (package.checks ?? []).filter {
            $0.registry.status != "checked" || $0.advisory.status != "checked"
        }
    }

    var body: some View {
        HStack(spacing: 14) {
            ForEach(package.advisories ?? []) { advisory in
                advisoryButton(advisory)
            }
            if let release = Self.release(package: package, coordinator: coordinator) {
                releaseButton(release)
            }
            ForEach(coordinator.visibleGuidance(for: package)) { item in
                guidance(item)
            }
            Spacer()
            let incomplete = Self.incompleteChecks(package)
            if !incomplete.isEmpty {
                incompleteButton(incomplete)
            }
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.bandHeight)
    }

    private func advisoryButton(_ advisory: AdvisoryRef) -> some View {
        Button {
            open(advisory)
        } label: {
            let level = AdvisoryLevel(advisory.severity)
            HStack(spacing: 5) {
                SeverityGlyph(level: level.glyphLevel, tone: level.palette)
                Text(level.title)
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.secondaryInk)
                Text(advisory.id)
                    .font(MonogroveTypography.compactVersion)
                    .foregroundStyle(theme.muted)
            }
            .lineLimit(1)
        }
        .buttonStyle(.plain)
        .disabled(advisory.url == nil)
        .help(advisory.summary)
    }

    private func releaseButton(_ release: ReleaseEvidence) -> some View {
        Button {
            coordinator.showReview(selecting: ReviewItem.release(release).id)
        } label: {
            HStack(spacing: 4) {
                Image(systemName: "arrow.up.right")
                    .font(.monogrove(size: 9, weight: .bold))
                    .foregroundStyle(theme.mutedSoft)
                Text("Upgrade opportunity")
                Text(release.version)
                    .font(MonogroveTypography.compactVersion)
                    .foregroundStyle(theme.muted)
            }
            .font(MonogroveTypography.compact)
            .foregroundStyle(theme.secondaryInk)
            .lineLimit(1)
        }
        .buttonStyle(.plain)
        .disabled(!coordinator.isReviewAvailable)
        .help(release.excerpt ?? release.check.reason ?? "Release notes unavailable")
    }

    private func incompleteButton(_ checks: [DependencyCheck]) -> some View {
        Button {
            showsChecks.toggle()
        } label: {
            HStack(spacing: 5) {
                Image(systemName: "exclamationmark.triangle")
                    .font(.monogrove(size: 10))
                    .foregroundStyle(theme.severityGraphic(.major))
                Text("Not fully checked in \(checks.count) project\(checks.count == 1 ? "" : "s")")
            }
            .font(MonogroveTypography.compact)
            .foregroundStyle(theme.secondaryInk)
        }
        .buttonStyle(.plain)
        .popover(isPresented: $showsChecks, arrowEdge: .bottom) {
            VStack(alignment: .leading, spacing: 10) {
                Text("Incomplete checks")
                    .font(MonogroveTypography.heading)
                    .foregroundStyle(theme.ink)
                ForEach(Array(checks.enumerated()), id: \.offset) { _, check in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(check.project)
                            .font(MonogroveTypography.compact)
                            .foregroundStyle(theme.ink)
                        if check.registry.status != "checked" {
                            Text("Registry: \(check.registry.reason ?? check.registry.status)")
                        }
                        if check.advisory.status != "checked" {
                            Text("Security: \(check.advisory.reason ?? check.advisory.status)")
                        }
                    }
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.muted)
                }
            }
            .padding(14)
            .frame(width: 300, alignment: .leading)
        }
    }

    private func guidance(_ item: DependencyGuidance) -> some View {
        HStack(spacing: 4) {
            Image(systemName: "lightbulb")
                .foregroundStyle(theme.mutedSoft)
            Text(item.title)
                .lineLimit(1)
            IconActionButton(
                title: "Dismiss \(item.title)",
                systemImage: "xmark"
            ) {
                coordinator.dismissGuidance(item.id)
            }
        }
        .font(MonogroveTypography.compact)
        .help(item.recommendation)
    }

    private func open(_ advisory: AdvisoryRef) {
        guard let url = advisory.url else { return }
        coordinator.openApprovedURL(url, advisory: true)
    }
}
