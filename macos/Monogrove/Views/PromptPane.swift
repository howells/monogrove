import SwiftUI

/// The prompt as a page to read, with its settings and Copy above it.
struct PromptPane: View {
    @Environment(MonogroveTheme.self) private var theme

    let coordinator: AppCoordinator
    let pointed: PointedRow?

    private var state: PromptState { coordinator.prompt }

    var body: some View {
        VStack(spacing: 0) {
            ViewThatFits(in: .horizontal) {
                header(isNarrow: false)
                header(isNarrow: true)
            }
            Divider()
            GeometryReader { geometry in
                ScrollView {
                    page
                        .frame(maxWidth: .infinity, minHeight: isEmpty ? geometry.size.height - 2 * MonogroveMetrics.Prompt.pageMargin : nil, alignment: isEmpty ? .center : .topLeading)
                        .background {
                            RoundedRectangle(cornerRadius: MonogroveMetrics.Prompt.pageRadius)
                                .fill(theme.surface)
                                .stroke(theme.line, lineWidth: 1)
                                .shadow(color: .black.opacity(0.06), radius: 1.5, y: 1)
                        }
                        .padding(MonogroveMetrics.Prompt.pageMargin)
                }
            }
        }
        .background(theme.canvas)
    }

    private func header(isNarrow: Bool) -> some View {
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 1) {
                Text(isNarrow ? "Prompt" : "Prompt for your agent")
                    .font(MonogroveTypography.detailTitle)
                    .foregroundStyle(theme.ink)
                    .accessibilityAddTraits(.isHeader)
                Text("Changes as you tick")
                    .font(MonogroveTypography.compactVersion)
                    .foregroundStyle(theme.muted)
            }
            .lineLimit(1)
            Spacer(minLength: 0)
            MonogroveTabs(
                accessibilityLabel: "Task",
                options: [(title: "Update", value: PromptTask.update), (title: "Investigate", value: .investigate)],
                selection: Bindable(state).task
            )
            versionMenu(isNarrow: isNarrow)
            CopyPromptButton(coordinator: coordinator, title: isNarrow ? "Copy" : "Copy prompt")
        }
        .padding(.horizontal, MonogroveMetrics.Layout.edge)
        .frame(height: MonogroveMetrics.Layout.headerHeight)
    }

    private func versionMenu(isNarrow: Bool) -> some View {
        Menu {
            Picker("Versions", selection: Bindable(state).strategy) {
                ForEach(UpdateStrategy.promptOptions, id: \.value) { Text($0.title).tag($0.value) }
            }
            .pickerStyle(.inline)
            .labelsHidden()
        } label: {
            let option = UpdateStrategy.promptOptions.first { $0.value == state.strategy }
            HStack(spacing: 6) {
                Text((isNarrow ? option?.short : option?.title) ?? "")
                MonogroveIcon(name: "LucideChevronDown", size: 14)
                    .foregroundStyle(theme.muted)
                    .padding(.trailing, -MonogroveMetrics.Layout.chevronInset)
            }
        }
        .menuStyle(.button)
        .buttonStyle(MonogroveButtonStyle())
        .menuIndicator(.hidden)
        .fixedSize()
        .accessibilityLabel("Versions")
        .accessibilityValue(UpdateStrategy.promptOptions.first { $0.value == state.strategy }?.title ?? "")
    }

    // MARK: Page

    private var isEmpty: Bool { state.errorMessage != nil || state.written?.text.isEmpty != false }

    @ViewBuilder
    private var page: some View {
        if let error = state.errorMessage {
            notice("Couldn’t write the prompt", TextFormat.sentence(error))
        } else if let written = state.written {
            if written.text.isEmpty {
                empty(written)
            } else {
                PromptPage(state: state, written: written, pointed: pointed)
            }
        }
    }

    @ViewBuilder
    private func empty(_ written: WrittenPrompt) -> some View {
        if !written.projects.isEmpty {
            notice("Tick a project to continue", "The prompt covers the projects you tick.")
        } else if written.packages.isEmpty {
            notice(state.task == .update ? "Nothing to update" : "Nothing to look into", state.strategy == .suggested ? nil : "Suggested versions may have more.")
        } else {
            notice("Tick a package to start the prompt", "Then copy it into Claude Code, Codex or another agent.")
        }
    }

    private func notice(_ title: String, _ detail: String?) -> some View {
        VStack(spacing: 8) {
            Text(title)
                .font(MonogroveTypography.pageHeading)
                .foregroundStyle(theme.ink)
            if let detail {
                Text(detail)
                    .font(MonogroveTypography.reading)
                    .foregroundStyle(theme.secondaryInk)
                    .textSelection(.enabled)
            }
        }
        .multilineTextAlignment(.center)
        .padding(MonogroveMetrics.Prompt.pageInset)
    }
}

private struct CopyPromptButton: View {
    let coordinator: AppCoordinator
    let title: String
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
            ZStack {
                label(title, "LucideCopy").opacity(copied ? 0 : 1)
                label("Copied", "LucideCheck").opacity(copied ? 1 : 0)
            }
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

    private func label(_ title: String, _ icon: String) -> some View {
        HStack(spacing: 6) {
            MonogroveIcon(name: icon, size: 14)
            Text(title)
        }
    }
}

// MARK: - The page

/// The same words that are copied, set as a document.
private struct PromptPage: View {
    @Environment(MonogroveTheme.self) private var theme

    let state: PromptState
    let written: WrittenPrompt
    let pointed: PointedRow?

    var body: some View {
        let changes = written.folders.flatMap(\.changes)
        let isOnePackage = Set(changes.map(\.package)).count == 1
        let single = written.folders.count == 1 ? written.folders.first : nil
        let widths = VersionWidths(changes)
        LazyVStack(alignment: .leading, spacing: 0) {
            Text(written.title)
                .font(MonogroveTypography.pageTitle)
                .tracking(-0.45)
                .foregroundStyle(theme.ink)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
                .accessibilityAddTraits(.isHeader)
            if let single {
                Text(single.folder)
                    .font(MonogroveTypography.pageBody)
                    .foregroundStyle(theme.muted)
                    .textSelection(.enabled)
                    .padding(.top, 6)
            }
            if let tokens = written.longTokenCount { longNotice(tokens) }
            Color.clear.frame(height: single == nil && !isOnePackage ? 4 : 24)
            ForEach(written.folders) { folder in
                if single == nil, !isOnePackage {
                    PromptPath(folder: folder)
                        .font(MonogroveTypography.pageBody)
                        .padding(.top, 24)
                        .padding(.bottom, 8)
                }
                // The lazy stack drops lines whose identity repeats, so each one includes its folder.
                ForEach(folder.changes.enumerated().map { (id: "\(folder.path) \($0)", change: $1) }, id: \.id) { _, change in
                    PromptLine(
                        change: change, folder: single == nil && isOnePackage ? folder : nil, widths: widths,
                        isPointed: isPointed(change, in: folder)
                    )
                }
                if single != nil || !isOnePackage || folder.id == written.folders.last?.id {
                    Rectangle().fill(theme.line).frame(height: 1)
                }
            }
            heading(written.heading)
            ForEach(Array(written.instructions.enumerated()), id: \.element.id) { index, instruction in
                PromptInstructionRow(number: index + 1, text: instruction.text) { state.include(instruction, false) }
            }
            AddInstruction(state: state, written: written)
                .padding(.top, 4)
            heading(written.endingHeading)
            Text(written.ending)
                .font(MonogroveTypography.pageBody)
                .lineSpacing(4)
                .foregroundStyle(theme.ink)
                .textSelection(.enabled)
        }
        .padding(.horizontal, MonogroveMetrics.Prompt.pageInset)
        .padding(.top, 32)
        .padding(.bottom, 36)
    }

    private func heading(_ text: String) -> some View {
        Text(text)
            .font(MonogroveTypography.pageHeading)
            .foregroundStyle(theme.ink)
            .padding(.top, 30)
            .padding(.bottom, 8)
            .accessibilityAddTraits(.isHeader)
    }

    private func longNotice(_ tokens: Int) -> some View {
        Text("This is about \(tokens.formatted()) tokens, which may be too long for an agent. Tick fewer packages or projects.")
            .font(MonogroveTypography.reading)
            .foregroundStyle(theme.secondaryInk)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.top, 12)
    }

    private func isPointed(_ change: PromptChange, in folder: PromptFolder) -> Bool {
        switch pointed {
        case .package(let name): change.package == name
        case .project(let path): folder.path == path
        case nil: false
        }
    }
}

/// Room for the longest versions, so every line has the same columns.
private struct VersionWidths {
    let from: CGFloat
    let to: CGFloat

    init(_ changes: [PromptChange]) {
        func width(_ versions: [String?], atLeast minimum: CGFloat) -> CGFloat {
            max(minimum, CGFloat(versions.map { $0?.count ?? 0 }.max() ?? 0) * 8 + 4)
        }
        from = width(changes.map(\.from), atLeast: MonogroveMetrics.Prompt.fromWidth)
        to = changes.contains { $0.to != nil } ? width(changes.map(\.to), atLeast: MonogroveMetrics.Prompt.toWidth) : 0
    }
}

private struct PromptPath: View {
    @Environment(MonogroveTheme.self) private var theme

    let folder: PromptFolder

    var body: some View {
        let name = (folder.folder as NSString).lastPathComponent
        let parent = String(folder.folder.dropLast(name.count))
        Text("\(Text(parent).foregroundStyle(theme.muted))\(Text(name).foregroundStyle(theme.ink))")
            .lineLimit(1)
            .truncationMode(.middle)
            .textSelection(.enabled)
            .help(folder.folder)
    }
}

/// One package in one project, with where it is and the versions it moves between.
private struct PromptLine: View {
    @Environment(MonogroveTheme.self) private var theme

    let change: PromptChange
    /// Names the line when every one is the same package.
    let folder: PromptFolder?
    let widths: VersionWidths
    let isPointed: Bool

    var body: some View {
        HStack(spacing: 0) {
            HStack(spacing: 10) {
                if let folder {
                    PromptPath(folder: folder)
                } else {
                    Text(change.package)
                        .foregroundStyle(theme.ink)
                        .truncationMode(.middle)
                        .textSelection(.enabled)
                        .help(change.package)
                }
                if let note = change.note {
                    Text(note)
                        .foregroundStyle(theme.muted)
                        .truncationMode(.tail)
                        .layoutPriority(-1)
                        .help(note)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.trailing, 12)
            Text(change.from ?? "")
                .foregroundStyle(theme.muted)
                .frame(width: widths.from, alignment: .leading)
            if let to = change.to {
                MonogroveIcon(name: "LucideArrowRight", size: 13)
                    .foregroundStyle(theme.mutedSoft)
                    .frame(width: MonogroveMetrics.Prompt.arrowWidth, alignment: .leading)
                Text(to)
                    .font(MonogroveTypography.pageStrong.monospacedDigit())
                    .foregroundStyle(theme.ink)
                    .frame(width: widths.to, alignment: .leading)
            }
        }
        .font(MonogroveTypography.pageBody.monospacedDigit())
        .lineLimit(1)
        .frame(height: MonogroveMetrics.Prompt.lineHeight - 1)
        .background {
            if isPointed { theme.accentSoft.padding(.horizontal, -10) }
        }
        .padding(.top, 1)
        .overlay(alignment: .top) { Rectangle().fill(theme.line).frame(height: 1) }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(
            [folder?.folder ?? change.package, change.note, [change.from, change.to].compactMap { $0 }.joined(separator: " to ")]
                .compactMap { $0 }.joined(separator: ", ")
        )
    }
}

// MARK: - Instructions

private struct PromptInstructionRow: View {
    @Environment(MonogroveTheme.self) private var theme
    @State private var isHovered = false
    @FocusState private var isFocused: Bool

    let number: Int
    let text: String
    let remove: () -> Void

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 0) {
            Text("\(number)")
                .monospacedDigit()
                .foregroundStyle(theme.muted)
                .frame(width: MonogroveMetrics.Prompt.numberWidth, alignment: .leading)
            Text(text)
                .lineSpacing(4)
                .foregroundStyle(theme.ink)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
            Button(action: remove) {
                MonogroveIcon(name: "LucideX", size: 12)
                    .foregroundStyle(theme.secondaryInk)
                    .frame(width: 20, height: 20)
                    .background(theme.hover, in: RoundedRectangle(cornerRadius: MonogroveMetrics.Control.selectedSegmentRadius))
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .focused($isFocused)
            .opacity(isHovered || isFocused ? 1 : 0)
            .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 5 }
            .padding(.leading, 8)
            .help("Leave this out")
            .accessibilityLabel("Leave out: \(text)")
            Spacer(minLength: 0)
        }
        .font(MonogroveTypography.pageBody)
        .padding(.vertical, 5)
        .frame(minHeight: MonogroveMetrics.Control.rowHeight)
        .contentShape(Rectangle())
        .onHover { isHovered = $0 }
    }
}

/// Offers the standard instructions that are left out, or a line to write.
private struct AddInstruction: View {
    @Environment(MonogroveTheme.self) private var theme
    @FocusState private var isFocused: Bool
    @State private var isWriting = false
    @State private var text = ""

    let state: PromptState
    let written: WrittenPrompt

    var body: some View {
        if isWriting {
            HStack(spacing: 0) {
                Text("\(written.instructions.count + 1)")
                    .monospacedDigit()
                    .foregroundStyle(theme.muted)
                    .frame(width: MonogroveMetrics.Prompt.numberWidth, alignment: .leading)
                TextField("Write an instruction", text: $text)
                    .textFieldStyle(.plain)
                    .focused($isFocused)
                    .onSubmit(finish)
                    .onExitCommand(perform: stop)
                    .accessibilityLabel("Instruction")
            }
            .font(MonogroveTypography.pageBody)
            .frame(height: MonogroveMetrics.Control.rowHeight)
            .onAppear { isFocused = true }
            .onChange(of: isFocused) { if !isFocused { finish() } }
        } else {
            Menu {
                ForEach(written.suggestions) { suggestion in
                    Button { state.include(suggestion, true) } label: {
                        Text(suggestion.text)
                        if let line = written.instructions.firstIndex(where: { $0.id == suggestion.replaces }) {
                            Text("Replaces line \(line + 1)")
                        }
                    }
                }
                if !written.suggestions.isEmpty { Divider() }
                Button("Write your own…") { isWriting = true }
            } label: {
                HStack(spacing: 0) {
                    MonogroveIcon(name: "LucidePlus", size: 13)
                        .frame(width: MonogroveMetrics.Prompt.numberWidth, alignment: .leading)
                    Text("Add an instruction")
                }
                .font(MonogroveTypography.reading)
                .foregroundStyle(theme.muted)
                .frame(height: MonogroveMetrics.Control.rowHeight)
                .contentShape(Rectangle())
            }
            .menuStyle(.button)
            .buttonStyle(.plain)
            .menuIndicator(.hidden)
            .fixedSize()
        }
    }

    /// Clicking away keeps what was written.
    private func finish() {
        guard isWriting else { return }
        state.addOwnInstruction(text)
        stop()
    }

    private func stop() {
        isWriting = false
        text = ""
    }
}

private extension UpdateStrategy {
    static let promptOptions: [(title: String, short: String, value: UpdateStrategy)] = [
        ("Suggested versions", "Suggested", .suggested),
        ("Fixed versions only", "Fixed", .security),
        ("Newest in each project’s range", "In range", .currentRange),
        ("Next major versions", "Next major", .nextMajor),
        ("Latest versions", "Latest", .latest)
    ]
}
