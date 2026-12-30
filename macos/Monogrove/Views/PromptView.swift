import SwiftUI

/// Writes a prompt for the user's own coding agent. The packages and projects
/// chosen on the left appear in the text on the right as they are ticked, and
/// Monogrove runs nothing.
struct PromptView: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    /// The row under the pointer, whose lines are marked in the text.
    @State private var pointed: PointedRow?

    private var state: PromptState { coordinator.prompt }

    var body: some View {
        HStack(spacing: 0) {
            packages
                .frame(width: MonogroveMetrics.Workspace.sidebarWidth)
                .overlay(alignment: .trailing) { WorkspaceSeparator() }
            projects
                .frame(width: MonogroveMetrics.Prompt.projectsWidth)
                .overlay(alignment: .trailing) { WorkspaceSeparator() }
            PromptPane(coordinator: coordinator, pointed: pointed)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .task(id: state.request) { await coordinator.writePrompt() }
    }

    private var packages: some View {
        let visible = state.visiblePackages
        return SelectionColumn(
            searchLabel: "Filter packages",
            search: Bindable(state).packageSearch,
            selected: visible.count { state.packages.contains($0.name) },
            total: visible.count,
            selectAll: { state.packages.formUnion(visible.map(\.name)) },
            clear: { state.packages.subtract(visible.map(\.name)) },
            accessory: { severityMenu }
        ) {
            ForEach(visible) { package in
                SelectableRow(
                    isOn: state.packages.contains(package.name),
                    accessibilityLabel: "\(package.name), \(package.severityTitle), \(TextFormat.count(package.projects, "project"))",
                    toggle: { state.toggle(package: package.name) }
                ) {
                    rowName(package.name)
                    SeverityGlyph(level: package.glyph.level, tone: package.glyph.tone)
                    rowCount(package.projects)
                }
                .onHover { point(at: .package(package.name), $0) }
            }
        }
    }

    private var projects: some View {
        let visible = state.visibleProjects
        return SelectionColumn(
            searchLabel: "Filter projects",
            search: Bindable(state).projectSearch,
            selected: visible.count { !state.exceptProjects.contains($0.name) },
            total: visible.count,
            selectAll: { state.exceptProjects.subtract(visible.map(\.name)) },
            clear: { state.exceptProjects.formUnion(visible.map(\.name)) },
            accessory: { EmptyView() }
        ) {
            ForEach(visible) { project in
                SelectableRow(
                    isOn: !state.exceptProjects.contains(project.name),
                    accessibilityLabel: "\(project.name), \(TextFormat.count(project.changes, "package"))",
                    toggle: { state.toggle(project: project.name) }
                ) {
                    rowName(project.name)
                    rowCount(project.changes)
                }
                .onHover { point(at: .project(project.name), $0) }
            }
        }
    }

    private var severityMenu: some View {
        let present = Set((state.written?.packages ?? []).map(\.severity))
        return QuietMenu(
            accessibilityLabel: "Filter packages by severity",
            options: [(title: "Any severity", value: String?.none)]
                + PromptPackage.severities.filter { present.contains($0.value) }.map { (title: $0.title, value: String?.some($0.value)) },
            selection: Bindable(state).severityFilter,
            dividesFirst: true
        )
    }

    private func rowName(_ name: String) -> some View {
        Text(name)
            .font(MonogroveTypography.packageName)
            .foregroundStyle(theme.ink)
            .lineLimit(1)
            .truncationMode(.middle)
            .frame(maxWidth: .infinity, alignment: .leading)
            .help(name)
    }

    private func rowCount(_ count: Int) -> some View {
        Text("\(count)")
            .font(MonogroveTypography.compactVersion)
            .foregroundStyle(theme.muted)
            .frame(minWidth: MonogroveMetrics.Prompt.countWidth, alignment: .trailing)
    }

    private func point(at row: PointedRow, _ isInside: Bool) {
        if isInside { pointed = row } else if pointed == row { pointed = nil }
    }
}

enum PointedRow: Equatable {
    case package(String)
    case project(String)
}

/// A list to tick, with its filter above and its totals below.
private struct SelectionColumn<Accessory: View, Rows: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let searchLabel: String
    @Binding var search: String
    let selected: Int
    let total: Int
    let selectAll: () -> Void
    let clear: () -> Void
    @ViewBuilder let accessory: Accessory
    @ViewBuilder let rows: Rows

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                FilterField(label: searchLabel, text: $search)
                accessory
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.bandHeight)
            Divider()
            ScrollView {
                LazyVStack(spacing: 0) { rows }
                    .padding(.horizontal, MonogroveMetrics.Layout.edge)
                    .padding(.vertical, MonogroveMetrics.Layout.listInset)
            }
            Divider()
            HStack(spacing: 12) {
                Text(selected == 0 ? "None selected" : "\(selected) of \(total) selected")
                    .monospacedDigit()
                    .foregroundStyle(theme.secondaryInk)
                Spacer(minLength: 0)
                if selected > 0 { action("Clear", clear) }
                if selected < total { action("Select all", selectAll) }
            }
            .font(MonogroveTypography.compact)
            .lineLimit(1)
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.footerHeight)
        }
        .background(theme.secondarySurface)
    }

    private func action(_ title: String, _ perform: @escaping () -> Void) -> some View {
        Button(title, action: perform)
            .buttonStyle(.plain)
            .foregroundStyle(theme.accentInk)
            .frame(minHeight: MonogroveMetrics.Control.minimumHitRegion)
            .contentShape(Rectangle())
    }
}

// MARK: - Text

private struct PromptPane: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    let pointed: PointedRow?

    private var state: PromptState { coordinator.prompt }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                MonogroveTabs(
                    accessibilityLabel: "Task",
                    options: [(title: "Update", value: PromptTask.update), (title: "Investigate", value: .investigate)],
                    selection: Bindable(state).task
                )
                MonogroveTabs(
                    accessibilityLabel: "Update strategy",
                    options: UpdateStrategy.promptTabs,
                    selection: Bindable(state).strategy
                )
                Spacer(minLength: 0)
                CopyPromptButton(coordinator: coordinator)
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.bandHeight)
            Divider()
            if let error = state.errorMessage {
                ContentUnavailableView("Couldn’t write the prompt", systemImage: "exclamationmark.triangle", description: Text(error))
            } else if let written = state.written {
                GeometryReader { geometry in
                    ScrollView {
                        if written.text.isEmpty {
                            PromptStarters(coordinator: coordinator, written: written)
                        } else {
                            PromptText(state: state, written: written, pointed: pointed, width: geometry.size.width)
                        }
                    }
                }
            } else {
                Spacer()
            }
        }
        .background(theme.surface)
    }
}

private struct CopyPromptButton: View {
    let coordinator: AppCoordinator
    @State private var copies = 0
    @State private var copied = false

    var body: some View {
        Button {
            Task {
                guard await coordinator.copyPrompt() else { return }
                copies += 1
            }
        } label: {
            // The longer label sets the width, so nothing beside it moves.
            Label("Copy prompt", systemImage: "doc.on.doc")
                .opacity(copied ? 0 : 1)
                .overlay { if copied { Label("Copied", systemImage: "checkmark") } }
        }
        .buttonStyle(MonogroveButtonStyle(kind: .primary))
        .fixedSize()
        .disabled(coordinator.prompt.written?.text.isEmpty ?? true)
        .keyboardShortcut("c", modifiers: [.command, .shift])
        .help("Copy prompt (⇧⌘C)")
        .accessibilityLabel(copied ? "Copied" : "Copy prompt")
        .task(id: copies) {
            guard copies > 0 else { return }
            copied = true
            try? await Task.sleep(for: .seconds(1.6))
            if !Task.isCancelled { copied = false }
        }
        // A changed prompt is no longer the one that was copied.
        .onChange(of: coordinator.prompt.written?.text) { copied = false }
    }
}

/// The prompt as it will be copied, with a tick beside each line that can be
/// left out.
private struct PromptText: View {
    @Environment(MonogroveTheme.self) private var theme

    let state: PromptState
    let written: WrittenPrompt
    let pointed: PointedRow?
    let width: CGFloat

    private var gutter: CGFloat { MonogroveMetrics.Prompt.gutter }

    var body: some View {
        LazyVStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 6) {
                Text(written.title)
                    .font(MonogroveTypography.detailTitle)
                Text(written.scope)
                    .font(MonogroveTypography.reading)
            }
            .foregroundStyle(theme.ink)
            .textSelection(.enabled)
            .padding(.leading, gutter)
            if let tokens = written.longTokenCount { longNotice(tokens) }
            Color.clear.frame(height: 16)
            ForEach(written.folders) { folder in
                PromptFolderRow(folder: folder, pointed: pointed, width: width - 2 * MonogroveMetrics.Layout.edge - gutter)
                    .padding(.leading, gutter)
            }
            Color.clear.frame(height: 16)
            ForEach(written.instructions) { instruction($0) }
            AddInstructionField(add: state.addInstruction)
            Text(written.ending)
                .font(MonogroveTypography.reading)
                .foregroundStyle(theme.ink)
                .textSelection(.enabled)
                .padding(.leading, gutter)
                .padding(.top, 16)
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.vertical, 24)
    }

    private func longNotice(_ tokens: Int) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 0) {
            Image(systemName: "exclamationmark.triangle")
                .foregroundStyle(theme.severityGraphic(.major))
                .frame(width: MonogroveMetrics.Control.checkboxSize)
                .padding(.trailing, gutter - MonogroveMetrics.Control.checkboxSize)
                .accessibilityHidden(true)
            Text("This is about \(tokens.formatted()) tokens, which may be too long for an agent. Choose fewer packages or projects.")
                .fixedSize(horizontal: false, vertical: true)
        }
        .font(MonogroveTypography.body)
        .foregroundStyle(theme.secondaryInk)
        .padding(.top, 12)
    }

    private func instruction(_ instruction: PromptInstruction) -> some View {
        HStack(alignment: .top, spacing: 8) {
            SelectableRow(
                isOn: instruction.included,
                accessibilityLabel: instruction.text,
                alignment: .top,
                toggle: { state.toggle(instruction: instruction.id) }
            ) {
                Text(instruction.text)
                    .font(MonogroveTypography.reading)
                    .lineSpacing(3)
                    .foregroundStyle(instruction.included ? theme.ink : theme.muted)
                    .fixedSize(horizontal: false, vertical: true)
                    .multilineTextAlignment(.leading)
            }
            if instruction.isAdded {
                IconActionButton(title: "Remove instruction", systemImage: "xmark") {
                    state.removeInstruction(instruction.text)
                }
                .font(.monogrove(size: 10))
                .foregroundStyle(theme.muted)
                .padding(.top, 3)
            }
        }
    }
}

private struct PromptFolderRow: View {
    @Environment(MonogroveTheme.self) private var theme

    let folder: PromptFolder
    let pointed: PointedRow?
    let width: CGFloat

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(folder.changes.enumerated()), id: \.offset) { index, change in
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    Text(index == 0 ? folder.path : "")
                        .foregroundStyle(theme.ink)
                        .truncationMode(.middle)
                        .frame(width: width * 0.4 - 12, alignment: .leading)
                        .help(folder.path)
                    VStack(alignment: .leading, spacing: 0) {
                        HStack(alignment: .firstTextBaseline, spacing: 12) {
                            Text(change.package)
                                .truncationMode(.middle)
                                .frame(width: width * 0.28 - 12, alignment: .leading)
                                .help(change.package)
                            Text(change.versions)
                                .monospacedDigit()
                        }
                        .foregroundStyle(theme.ink)
                        if let note = change.note {
                            Text(note)
                                .font(MonogroveTypography.compact)
                                .foregroundStyle(theme.muted)
                                .help(note)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .font(MonogroveTypography.reading)
                .lineLimit(1)
                .padding(.vertical, 2)
                .background {
                    if isPointed(change) {
                        RoundedRectangle(cornerRadius: MonogroveMetrics.Control.selectedSegmentRadius)
                            .fill(theme.accentSoft)
                            .padding(.horizontal, -MonogroveMetrics.Layout.outset)
                    }
                }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel([folder.path, change.package, change.versions, change.note].compactMap { $0 }.joined(separator: ", "))
            }
        }
        .padding(.vertical, 3)
    }

    private func isPointed(_ change: PromptChange) -> Bool {
        switch pointed {
        case .package(let name): change.package == name
        case .project(let name): change.projects.contains(name)
        case nil: false
        }
    }
}

private struct AddInstructionField: View {
    @Environment(MonogroveTheme.self) private var theme
    @FocusState private var focused: Bool
    @State private var text = ""

    let add: (String) -> Void

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: "plus")
                .font(.monogrove(size: 11))
                .foregroundStyle(theme.muted)
                .frame(width: MonogroveMetrics.Control.checkboxSize)
                .accessibilityHidden(true)
            TextField("Add an instruction", text: $text)
                .textFieldStyle(.plain)
                .font(MonogroveTypography.reading)
                .focused($focused)
                .onSubmit {
                    add(text)
                    text = ""
                    focused = true
                }
                .accessibilityLabel("Add an instruction")
        }
        .frame(minHeight: MonogroveMetrics.Control.rowHeight)
        .contentShape(Rectangle())
        .onTapGesture { focused = true }
    }
}

// MARK: - Nothing selected

/// The selections people most often want, for when nothing is ticked.
private struct PromptStarters: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    let written: WrittenPrompt

    private struct Starter: Identifiable {
        let title: String
        let glyph: SeverityGlyphLevel?
        let packages: [String]
        var strategy: UpdateStrategy?
        var id: String { title }
    }

    private var starters: [Starter] {
        func named(_ title: String, _ glyph: SeverityGlyphLevel?, _ severities: Set<String>) -> Starter {
            Starter(title: title, glyph: glyph, packages: written.packages.filter { severities.contains($0.severity) }.map(\.name))
        }
        let list = coordinator.prompt.strategy == .security
            ? [
                named("Critical and high", .alert, ["CRITICAL", "HIGH"]),
                Starter(title: "Every vulnerable package", glyph: nil, packages: written.packages.map(\.name))
            ]
            : [
                Starter(title: "Security fixes", glyph: .alert, packages: coordinator.fixablePackages, strategy: .security),
                named("Major upgrades", .major, ["major"]),
                named("Minor and patch updates", .minor, ["minor", "patch"]),
                named("Everything outdated", nil, ["major", "minor", "patch", "unknown"])
            ]
        return list.filter { !$0.packages.isEmpty }
    }

    var body: some View {
        let state = coordinator.prompt
        VStack(alignment: .leading, spacing: 0) {
            Text(heading)
                .font(MonogroveTypography.detailTitle)
                .foregroundStyle(theme.ink)
                .padding(.leading, MonogroveMetrics.Prompt.gutter)
                .padding(.bottom, 12)
            if state.packages.isEmpty || !written.projects.isEmpty && selectedPackages == 0 {
                ForEach(starters) { starter in
                    Button {
                        if let strategy = starter.strategy { state.strategy = strategy }
                        state.packages = Set(starter.packages)
                        state.exceptProjects = []
                    } label: { label(starter) }
                    .buttonStyle(.plain)
                    .padding(.horizontal, -MonogroveMetrics.Layout.outset)
                    .accessibilityLabel("\(starter.title), \(TextFormat.count(starter.packages.count, "package"))")
                }
            }
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .padding(.vertical, 24)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var selectedPackages: Int {
        written.packages.count { coordinator.prompt.packages.contains($0.name) }
    }

    private var heading: String {
        if selectedPackages > 0 { return "Select a project" }
        if !starters.isEmpty { return "Select packages, or start with" }
        return coordinator.prompt.strategy == .security ? "No security fixes found" : "No updates found"
    }

    private func label(_ starter: Starter) -> some View {
        HStack(spacing: 12) {
            Group {
                if let glyph = starter.glyph {
                    SeverityGlyph(level: glyph)
                } else {
                    MonogroveIcon(name: "LucideFiles", size: 14).foregroundStyle(theme.mutedSoft)
                }
            }
            .frame(width: MonogroveMetrics.Control.checkboxSize)
            Text(starter.title)
                .foregroundStyle(theme.ink)
            Spacer(minLength: 12)
            Text("\(starter.packages.count)")
                .monospacedDigit()
                .foregroundStyle(theme.muted)
        }
        .font(MonogroveTypography.reading)
        .padding(.horizontal, MonogroveMetrics.Layout.outset)
        .frame(width: MonogroveMetrics.Prompt.starterWidth, height: 32)
        .monogroveHoverSurface(cornerRadius: MonogroveMetrics.Control.standardRadius)
        .contentShape(Rectangle())
    }
}

private extension PromptPackage {
    static let severities: [(title: String, value: String)] = [
        ("Critical", "CRITICAL"), ("High", "HIGH"), ("Moderate", "MODERATE"), ("Low", "LOW"), ("Unrated", "UNRATED"),
        ("Major", "major"), ("Minor", "minor"), ("Patch", "patch"), ("Unknown", "unknown"), ("Up to date", "current")
    ]

    var severityTitle: String {
        Self.severities.first { $0.value == severity }?.title ?? severity
    }

    /// A security fix is rated by its advisory, anything else by the size of the jump.
    var glyph: (level: SeverityGlyphLevel, tone: Severity?) {
        if let drift = Severity(rawValue: severity) { return (drift.glyphLevel, nil) }
        return (.alert, UpdateLevel(advisory: severity).tone)
    }
}

private extension UpdateStrategy {
    /// How far to update, nearest first.
    static let promptTabs: [(title: String, value: UpdateStrategy)] = [
        ("Suggested", .suggested), ("Fix", .security), ("Range", .currentRange), ("Next", .nextMajor), ("Latest", .latest)
    ]
}
