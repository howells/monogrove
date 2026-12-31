import AppKit
import SwiftUI

/// One project's updates, worst first, to tick for a prompt.
struct ProjectPanel: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    let repository: Repository
    let starredPackages: [String]
    @State private var expanded: Set<UpdateLevel> = []

    private var state: ProjectsState { coordinator.projects }

    var body: some View {
        let groups = RepositoryGroups(repository, starredPackages: starredPackages)
        VStack(spacing: 0) {
            header
            Divider()
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(groups.vulnerable, id: \.level) { group in
                        heading(group.level.title, count: group.updates.count, tone: group.level.tone)
                        ForEach(group.updates) { row($0) }
                    }
                    if !groups.starred.isEmpty {
                        heading("Starred", count: groups.starred.count)
                        ForEach(groups.starred) { row($0) }
                    }
                    if !groups.other.isEmpty {
                        heading(groups.vulnerable.isEmpty && groups.starred.isEmpty ? "Updates" : "Other updates", count: groups.otherCount)
                        ForEach(groups.other, id: \.level) { group in
                            levelRow(group.level, group.updates)
                            if expanded.contains(group.level) {
                                ForEach(group.updates) { row($0) }
                            }
                        }
                    }
                    notes
                }
                .padding(.bottom, MonogroveMetrics.Layout.edge)
            }
            if !repository.updates.isEmpty {
                Divider()
                footer
            }
        }
        .background(theme.secondarySurface)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(repository.name)
    }

    private var header: some View {
        HStack(spacing: 4) {
            VStack(alignment: .leading, spacing: 1) {
                Text(repository.name)
                    .font(MonogroveTypography.detailTitle)
                    .foregroundStyle(theme.ink)
                Text(displayPath)
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.muted)
                    .help(repository.path)
            }
            .lineLimit(1)
            .truncationMode(.middle)
            .frame(maxWidth: .infinity, alignment: .leading)
            StarButton(name: repository.name, isOn: repository.mark == .starred, size: 16) {
                mark(repository.mark == .starred ? nil : .starred)
            }
            Menu {
                Button(repository.mark == .ignored ? "Stop ignoring" : "Ignore project") {
                    mark(repository.mark == .ignored ? nil : .ignored)
                }
                Divider()
                Button("Show in Finder") {
                    NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: repository.path)])
                }
                Button("Copy path") { coordinator.copyToPasteboard(repository.path) }
            } label: {
                MonogroveIcon(name: "LucideEllipsis", size: 16)
                    .foregroundStyle(theme.muted)
                    .frame(width: MonogroveMetrics.Control.minimumHitRegion, height: MonogroveMetrics.Control.minimumHitRegion)
                    .contentShape(Rectangle())
            }
            .menuStyle(.button)
            .buttonStyle(.plain)
            .menuIndicator(.hidden)
            .fixedSize()
            .accessibilityLabel("More for \(repository.name)")
        }
        .padding(.leading, MonogroveMetrics.Layout.edge)
        .padding(.trailing, MonogroveMetrics.Layout.edge - 4)
        .frame(height: MonogroveMetrics.Layout.headerHeight)
    }

    private var displayPath: String { (repository.path as NSString).abbreviatingWithTildeInPath }

    private func mark(_ mark: ProjectMark?) {
        Task { await coordinator.mark(repository, as: mark) }
    }

    private func heading(_ title: String, count: Int, tone: Severity? = nil) -> some View {
        HStack(spacing: 8) {
            if let tone { SeverityGlyph(level: .alert, tone: tone) }
            Text(title)
                .font(MonogroveTypography.heading)
                .foregroundStyle(theme.ink)
            Text("\(count)")
                .font(MonogroveTypography.version)
                .foregroundStyle(theme.muted)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.top, 16)
        .padding(.bottom, 4)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }

    private func row(_ update: RepositoryUpdate) -> some View {
        HStack(alignment: .top, spacing: 10) {
            tick([update.package], label: update.package)
                .disabled(!update.canUpdate)
                .opacity(update.canUpdate ? 1 : 0.4)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    name(update.package)
                        .font(MonogroveTypography.packageName)
                        .truncationMode(.middle)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    versions(update)
                }
                if let detail = detail(update) {
                    Text(detail)
                        .font(MonogroveTypography.compact)
                        .foregroundStyle(theme.muted)
                        .fixedSize(horizontal: false, vertical: true)
                        .lineLimit(2)
                        .help(detail)
                }
            }
            .lineLimit(1)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.vertical, 6)
    }

    /// Packages leaves out an ignored project, so its names aren't links there.
    @ViewBuilder
    private func name(_ package: String) -> some View {
        if repository.mark == .ignored {
            Text(package)
                .foregroundStyle(theme.ink)
        } else {
            Button("\(package) ›") { coordinator.openPackage(package, from: origin) }
                .buttonStyle(.plain)
                .foregroundStyle(theme.accentInk)
                .accessibilityLabel("Show \(package)")
        }
    }

    private func versions(_ update: RepositoryUpdate) -> some View {
        HStack(spacing: 4) {
            if let change = update.versions.first {
                Text(change.from)
                    .foregroundStyle(theme.muted)
                if let to = change.to {
                    MonogroveIcon(name: "LucideArrowRight", size: 10)
                        .foregroundStyle(theme.mutedSoft)
                    Text(to)
                        .foregroundStyle(theme.secondaryInk)
                }
            }
        }
        .font(MonogroveTypography.compactVersion)
        .fixedSize()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(update.versions.map { change in change.to.map { "\(change.from) to \($0)" } ?? change.from }.joined(separator: ", "))
    }

    /// What is wrong, then where, leaving out anything the panel already says.
    private func detail(_ update: RepositoryUpdate) -> String? {
        var parts: [String] = []
        if let summary = update.summary, !summary.isEmpty { parts.append(summary) }
        if let installer = update.installedBy {
            parts.append("installed by \(installer)")
        } else if repository.projects.count > 1 {
            let places = update.projects.map { repository.folder(of: $0) ?? "the root" }
            parts.append(places.count == 1 ? "in \(places[0])" : "in \(places.count) workspaces")
        }
        if update.versions.count > 1 { parts.append("\(update.versions.count) versions") }
        if !update.canUpdate { parts.append("no fix yet") }
        guard let first = parts.first else { return nil }
        return ([first.prefix(1).uppercased() + first.dropFirst()] + parts.dropFirst()).joined(separator: ", ")
    }

    private func levelRow(_ level: UpdateLevel, _ updates: [RepositoryUpdate]) -> some View {
        let isOpen = expanded.contains(level)
        return HStack(spacing: 10) {
            tick(updates.map(\.package), label: "Every \(level.title.lowercased()) update")
            Button {
                expanded.formSymmetricDifference([level])
            } label: {
                HStack(spacing: 8) {
                    Text(level.title)
                        .font(MonogroveTypography.packageName)
                        .foregroundStyle(theme.ink)
                    Spacer()
                    Text("\(updates.count)")
                        .font(MonogroveTypography.compactVersion)
                        .foregroundStyle(theme.secondaryInk)
                    MonogroveIcon(name: "LucideChevronRight", size: 14)
                        .foregroundStyle(theme.mutedSoft)
                        .rotationEffect(.degrees(isOpen ? 90 : 0))
                        .padding(.trailing, -MonogroveMetrics.Layout.chevronInset)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("\(level.title), \(TextFormat.count(updates.count, "update"))")
            .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: 28)
    }

    private func tick(_ packages: [String], label: String) -> some View {
        let isOn = state.ticked.isSuperset(of: packages)
        return Button { state.toggle(packages) } label: {
            MonogroveCheckbox(isOn: isOn)
                .contentShape(Rectangle().inset(by: -4))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
        .accessibilityValue(isOn ? "selected" : "not selected")
        .accessibilityAddTraits(.isToggle)
    }

    @ViewBuilder
    private var notes: some View {
        let lines = [
            repository.updates.isEmpty && repository.latestUnknown == nil ? "Everything is up to date." : nil,
            repository.latestUnknown.map { "Couldn’t find the latest version of \(TextFormat.count($0, "package"))." },
        ].compactMap { $0 } + (repository.securityGaps ?? []).map { "Not fully checked for security problems. \($0)." }
        if !lines.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(lines, id: \.self) { Text($0).fixedSize(horizontal: false, vertical: true) }
            }
            .font(MonogroveTypography.body)
            .foregroundStyle(theme.muted)
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .padding(.top, 16)
        }
    }

    private var footer: some View {
        HStack(spacing: 10) {
            Text("\(TextFormat.count(state.ticked.count, "package")) selected")
                .font(MonogroveTypography.compactVersion)
                .foregroundStyle(theme.muted)
            Spacer()
            Button("Write prompt") {
                coordinator.openPrompt(
                    .update, strategy: .suggested, packages: state.ticked,
                    projects: [repository.path], from: origin
                )
            }
            .buttonStyle(MonogroveButtonStyle(kind: .primary))
            .disabled(state.ticked.isEmpty)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.footerHeight)
    }

    private var origin: ReturnPoint { ReturnPoint(pane: .projects, title: repository.name) }
}
