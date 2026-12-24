import AppKit
import SwiftUI

/// A native button for the two places where Monogrove owns the window focus
/// contract: entering the destructive confirmation sheet and returning from
/// it. SwiftUI's `FocusState` intentionally follows the user's keyboard-
/// navigation preference; AppKit lets these safety-critical controls become
/// first responder consistently while retaining a genuine `NSButton` role.
struct NativeFocusButton: NSViewRepresentable {
    enum Emphasis {
        case standard
        case prominent(NSColor)
    }

    let title: String
    var keyEquivalent = ""
    var emphasis: Emphasis = .standard
    var requestsFocus = false
    var accessibilityHint: String?
    let action: () -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(action: action)
    }

    func makeNSView(context: Context) -> FocusableButton {
        let button = FocusableButton(
            title: title,
            target: context.coordinator,
            action: #selector(Coordinator.performAction)
        )
        button.bezelStyle = .rounded
        configure(button, context: context)
        return button
    }

    func updateNSView(_ button: FocusableButton, context: Context) {
        configure(button, context: context)
    }

    private func configure(_ button: FocusableButton, context: Context) {
        button.title = title
        button.keyEquivalent = keyEquivalent
        button.setAccessibilityLabel(title)
        button.setAccessibilityHelp(accessibilityHint)
        context.coordinator.action = action

        switch emphasis {
        case .standard:
            button.bezelColor = nil
        case .prominent(let color):
            button.bezelColor = color
        }

        if requestsFocus && !context.coordinator.hasIssuedFocusRequest {
            context.coordinator.hasIssuedFocusRequest = true
            button.requestFocus()
        } else if !requestsFocus {
            context.coordinator.hasIssuedFocusRequest = false
        }
    }

    final class Coordinator: NSObject {
        var action: () -> Void
        var hasIssuedFocusRequest = false

        init(action: @escaping () -> Void) {
            self.action = action
        }

        @objc func performAction() {
            action()
        }
    }
}

final class FocusableButton: NSButton {
    private var requestsFocusWhenAttached = false
    private var isObservingSheetEnd = false

    // These safety controls stay keyboard reachable even if the user's normal
    // focus loop excludes buttons. This affects only programmatic focus; it
    // does not add every button in the app to the Tab sequence.
    override var acceptsFirstResponder: Bool { true }

    // Command-period is the Mac's other cancel key, and AppKit does not send it
    // to a button whose key equivalent is Escape.
    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        if keyEquivalent == "\u{1B}",
           isEnabled,
           event.charactersIgnoringModifiers == ".",
           event.modifierFlags.intersection([.command, .shift, .option, .control]) == .command {
            performClick(nil)
            return true
        }
        return super.performKeyEquivalent(with: event)
    }

    func requestFocus() {
        requestsFocusWhenAttached = true
        focusIfPossible()
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if window == nil, isObservingSheetEnd {
            NotificationCenter.default.removeObserver(
                self,
                name: NSWindow.didEndSheetNotification,
                object: nil
            )
            isObservingSheetEnd = false
        }
        focusIfPossible()
    }

    private func focusIfPossible() {
        guard requestsFocusWhenAttached, let window else { return }

        // AppKit restores the parent's previous responder after a sheet has
        // fully ended. If we focus during that transition our request is
        // immediately overwritten, so wait for the semantic lifecycle event
        // instead of guessing at the animation duration.
        if window.attachedSheet != nil {
            guard !isObservingSheetEnd else { return }
            isObservingSheetEnd = true
            NotificationCenter.default.addObserver(
                self,
                selector: #selector(sheetDidEnd),
                name: NSWindow.didEndSheetNotification,
                object: window
            )
            return
        }

        performFocus()
    }

    @objc private func sheetDidEnd() {
        NotificationCenter.default.removeObserver(
            self,
            name: NSWindow.didEndSheetNotification,
            object: nil
        )
        isObservingSheetEnd = false
        performFocus()
    }

    private func performFocus() {
        guard requestsFocusWhenAttached else { return }
        requestsFocusWhenAttached = false
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            window?.makeFirstResponder(self)
        }
    }
}
