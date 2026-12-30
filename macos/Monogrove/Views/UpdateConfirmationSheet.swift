import SwiftUI

/// The last look before commands change more than one project.
struct UpdateConfirmationSheet: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.dismiss) private var dismiss
    @FocusState private var isCancelFocused: Bool

    let plan: UpdatePlan
    /// How many projects it updates. One can have several workspaces.
    let projectCount: Int
    let confirmation: UpdateConfirmationState
    let cancel: () -> Void
    let run: () -> Void

    var body: some View {
        let projects = TextFormat.count(projectCount, "project")
        VStack(alignment: .leading, spacing: 0) {
            Text("Update \(plan.package) in \(projects)?")
                .font(MonogroveTypography.detailTitle)
                .foregroundStyle(theme.ink)
                .accessibilityAddTraits(.isHeader)
                .padding(.bottom, 16)
            Divider()
            ViewThatFits(in: .vertical) {
                targets
                ScrollView { targets }
            }
            .frame(maxHeight: 340)
            VStack(alignment: .leading, spacing: 6) {
                if !plan.otherAffectedProjects.isEmpty {
                    Text("Also changes what \(plan.otherAffectedProjects.formatted(.list(type: .and))) installs, because of a shared lockfile.")
                }
                Text("This changes package.json and the lockfile in each. Install scripts may run. Tests and builds won’t.")
            }
            .font(MonogroveTypography.body)
            .foregroundStyle(theme.secondaryInk)
            .lineSpacing(3)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.top, 16)
            Button { confirmation.acknowledged.toggle() } label: {
                HStack(spacing: 8) {
                    MonogroveCheckbox(isOn: confirmation.acknowledged)
                    Text(plan.projects.count == 1 ? "I’ve read the command" : "I’ve read the \(plan.projects.count) commands")
                        .font(MonogroveTypography.reading)
                        .foregroundStyle(theme.ink)
                }
                .frame(minHeight: MonogroveMetrics.Control.minimumHitRegion)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(confirmation.acknowledged ? "selected" : "not selected")
            .accessibilityAddTraits(.isToggle)
            .padding(.vertical, 12)
            HStack(spacing: 8) {
                Spacer()
                if confirmation.acknowledged, !confirmation.hasElapsed {
                    Text("Ready in \(confirmation.secondsRemaining)")
                        .font(MonogroveTypography.compactVersion)
                        .foregroundStyle(theme.muted)
                }
                Button("Cancel", action: close)
                    .buttonStyle(MonogroveButtonStyle())
                    .keyboardShortcut(.cancelAction)
                    // The cancel shortcut covers Escape alone, and Macs also cancel with ⌘.
                    .background {
                        Button("Cancel", action: close)
                            .keyboardShortcut(".", modifiers: .command)
                            .opacity(0)
                            .accessibilityHidden(true)
                    }
                    .focused($isCancelFocused)
                Button("Update \(projects)") {
                    guard confirmation.isReady else { return }
                    run()
                    dismiss()
                }
                .buttonStyle(MonogroveButtonStyle(kind: .primary))
                .keyboardShortcut(.defaultAction)
                .disabled(!confirmation.isReady)
            }
        }
        .padding(20)
        .frame(width: 440)
        .background(theme.surface)
        .defaultFocus($isCancelFocused, true)
        .interactiveDismissDisabled(true)
        .onDisappear { confirmation.cancel() }
    }

    private func close() {
        cancel()
        dismiss()
    }

    private var targets: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(plan.projects) { UpdateTargetRow(target: $0, package: plan.package) }
        }
    }
}
