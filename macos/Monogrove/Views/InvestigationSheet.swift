import AppKit
import SwiftUI

/// The upgrade investigation hand-off: an editable prompt and the directory
/// it applies to. Monogrove starts no agent and runs no prompt itself.
struct InvestigationSheet: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.dismiss) private var dismiss
    @State var draft: InvestigationDraft
    @State private var terminalError: String?
    @State private var copied = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("Upgrade investigation")
                .font(MonogroveTypography.detailTitle)
                .foregroundStyle(theme.ink)
            .padding(.horizontal, 20)
            .padding(.top, 18)
            .padding(.bottom, 14)

            HStack(spacing: 8) {
                MonogroveIcon(name: "LucideFolder", size: 13)
                    .foregroundStyle(theme.mutedSoft)
                Text(draft.directory)
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.secondaryInk)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .textSelection(.enabled)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 20)
            .frame(height: MonogroveMetrics.Layout.bandHeight)
            .background(theme.secondarySurface)
            .overlay(alignment: .top) { Rectangle().fill(theme.line).frame(height: 1) }
            .overlay(alignment: .bottom) { Rectangle().fill(theme.line).frame(height: 1) }

            TextEditor(text: $draft.prompt)
                .font(.monogrove(size: 12, design: .monospaced))
                .foregroundStyle(theme.ink)
                .lineSpacing(3)
                .scrollContentBackground(.hidden)
                .padding(.horizontal, 15)
                .padding(.vertical, 12)
                .background(theme.surface)
                .accessibilityLabel("Investigation prompt")

            HStack(spacing: 8) {
                if let terminalError {
                    Label {
                        Text(terminalError)
                            .foregroundStyle(theme.ink)
                    } icon: {
                        Image(systemName: "exclamationmark.triangle")
                            .foregroundStyle(theme.severityGraphic(.critical))
                    }
                    .font(MonogroveTypography.compact)
                    .lineLimit(2)
                }
                Spacer()
                Button("Done") { dismiss() }
                    .buttonStyle(MonogroveButtonStyle())
                    .keyboardShortcut(.cancelAction)
                Button("Open Terminal", action: openTerminal)
                    .buttonStyle(MonogroveButtonStyle())
                    .help("Opens a shell in this directory.")
                Button(action: copyPrompt) {
                    Label(copied ? "Copied" : "Copy prompt", systemImage: copied ? "checkmark" : "doc.on.doc")
                }
                .buttonStyle(MonogroveButtonStyle(kind: .primary))
                .keyboardShortcut(.defaultAction)
            }
            .padding(.horizontal, 20)
            .padding(.vertical, 14)
            .background(theme.secondarySurface)
            .overlay(alignment: .top) { Rectangle().fill(theme.line).frame(height: 1) }
        }
        .frame(minWidth: 680, minHeight: 500)
        .background(theme.surface)
    }

    private func copyPrompt() {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(draft.prompt, forType: .string)
        copied = true
        Task {
            try? await Task.sleep(for: .seconds(1.6))
            copied = false
        }
    }

    private func openTerminal() {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/bin/open")
        process.arguments = ["-a", "Terminal", draft.directory]
        do { try process.run() } catch { terminalError = error.localizedDescription }
    }
}
