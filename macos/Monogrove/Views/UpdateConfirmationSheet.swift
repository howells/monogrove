import SwiftUI

struct UpdateConfirmationSheet: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focusedControl: FocusedControl?

    enum FocusedControl: Hashable {
        case acknowledge
        case run
    }

    let plan: UpdatePlan
    let confirmation: UpdateConfirmationState
    let cancel: () -> Void
    let run: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            Label {
                Text("Confirm project changes")
                    .foregroundStyle(theme.ink)
            } icon: {
                Image(systemName: "exclamationmark.triangle.fill")
                    .foregroundStyle(theme.severityGraphic(.major))
            }
            .labelStyle(IconColumnLabelStyle())
            .imageScale(.small)
            .font(.monogrove(size: 18, weight: .medium))

            Text("Monogrove will run \(plan.count) reviewed package-manager command\(plan.count == 1 ? "" : "s"). These commands can change package.json files and lockfiles.")
                .font(.monogrove(size: 13))
                .fixedSize(horizontal: false, vertical: true)

            if !plan.otherAffectedProjects.isEmpty || plan.verification != nil {
                VStack(alignment: .leading, spacing: 6) {
                    if !plan.otherAffectedProjects.isEmpty {
                        Text("Also affects \(plan.otherAffectedProjects.formatted(.list(type: .and)))")
                            .foregroundStyle(theme.secondaryInk)
                    }
                    if let verification = plan.verification {
                        Text(verification).foregroundStyle(theme.muted)
                    }
                }
                .font(.monogrove(size: 12))
                .fixedSize(horizontal: false, vertical: true)
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(theme.secondarySurface, in: RoundedRectangle(cornerRadius: 6))
            }
            Toggle(
                isOn: Binding(
                    get: { confirmation.acknowledged },
                    set: { confirmation.acknowledged = $0 }
                )
            ) {
                Text("I reviewed the commands and understand these project files will change.")
                    // The checkbox leaves 21pt before its label; the icon column leaves 22.
                    .padding(.leading, 1)
            }
            .focused($focusedControl, equals: .acknowledge)
            .accessibilityHint("This acknowledgement and the countdown are both required.")

            HStack {
                if confirmation.isReady {
                    Label("Ready to run", systemImage: "checkmark.circle")
                        .foregroundStyle(theme.ink)
                } else if confirmation.hasElapsed {
                    Label(
                        "Acknowledge the review to continue",
                        systemImage: "checkmark.square"
                    )
                    .foregroundStyle(theme.muted)
                } else {
                    Label(
                        "Available in \(confirmation.secondsRemaining) \(confirmation.secondsRemaining == 1 ? "second" : "seconds")",
                        systemImage: "clock"
                    )
                    .foregroundStyle(theme.muted)
                }
                Spacer()
            }
            .labelStyle(IconColumnLabelStyle())
            .font(.monogrove(size: 12))

            Divider()
            HStack {
                Spacer()
                NativeFocusButton(
                    title: "Cancel",
                    keyEquivalent: "\u{1B}",
                    requestsFocus: true,
                    action: cancelAndDismiss
                )
                    .fixedSize()

                Button("Run update") {
                    guard confirmation.isReady else { return }
                    run()
                    dismiss()
                }
                .keyboardShortcut(.defaultAction)
                .buttonStyle(.borderedProminent)
                .disabled(!confirmation.isReady)
                .focused($focusedControl, equals: .run)
                .accessibilityHint(
                    confirmation.isReady
                        ? "Runs the reviewed update plan."
                        : "Disabled until acknowledgement and countdown are complete."
                )
            }
        }
        .padding(20)
        .frame(width: 500)
        .interactiveDismissDisabled(true)
        .onDisappear { confirmation.cancel() }
    }

    private func cancelAndDismiss() {
        cancel()
        dismiss()
    }
}
