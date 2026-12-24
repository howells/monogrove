import AppKit
import SwiftUI

/// Hosts SwiftUI content inside an AppKit split view so the divider has native
/// resizing, keyboard, and accessibility semantics. SwiftUI does not currently
/// expose all of those macOS behaviours through its layout APIs.
struct VerticalDetailSplit<Top: View, Bottom: View>: NSViewRepresentable {
    let top: Top
    let bottom: Bottom

    init(@ViewBuilder top: () -> Top, @ViewBuilder bottom: () -> Bottom) {
        self.top = top()
        self.bottom = bottom()
    }

    func makeCoordinator() -> Coordinator {
        Coordinator()
    }

    func makeNSView(context: Context) -> AccessibleSplitView {
        let split = AccessibleSplitView()
        split.isVertical = false
        split.dividerStyle = .thin
        split.initialRatio = MonogroveMetrics.Detail.initialSplitRatio

        let topHost = NSHostingView(rootView: top)
        let bottomHost = NSHostingView(rootView: bottom)
        topHost.translatesAutoresizingMaskIntoConstraints = false
        bottomHost.translatesAutoresizingMaskIntoConstraints = false
        split.addArrangedSubview(topHost)
        split.addArrangedSubview(bottomHost)
        split.setHoldingPriority(.defaultLow, forSubviewAt: 0)
        split.setHoldingPriority(.defaultHigh, forSubviewAt: 1)
        split.topMinimum = MonogroveMetrics.Detail.minimumVersionPaneHeight
        split.bottomMinimum = MonogroveMetrics.Detail.minimumProjectsPaneHeight
        context.coordinator.topHost = topHost
        context.coordinator.bottomHost = bottomHost

        return split
    }

    func updateNSView(_ split: AccessibleSplitView, context: Context) {
        context.coordinator.topHost?.rootView = top
        context.coordinator.bottomHost?.rootView = bottom
    }

    func sizeThatFits(
        _ proposal: ProposedViewSize,
        nsView: AccessibleSplitView,
        context: Context
    ) -> CGSize? {
        guard let width = proposal.width, let height = proposal.height else {
            return nil
        }
        return CGSize(width: width, height: height)
    }

    @MainActor
    final class Coordinator {
        var topHost: NSHostingView<Top>?
        var bottomHost: NSHostingView<Bottom>?
    }
}

/// `NSSplitView` subclass that makes the divider itself a focusable accessible
/// control. The keyboard increments are part of the product's accessibility
/// contract and must survive visual refactors.
@MainActor
final class AccessibleSplitView: NSSplitView {
    var topMinimum = MonogroveMetrics.Detail.minimumVersionPaneHeight
    var bottomMinimum = MonogroveMetrics.Detail.minimumProjectsPaneHeight
    var initialRatio = MonogroveMetrics.Detail.initialSplitRatio
    private var appliedInitialPosition = false

    override var acceptsFirstResponder: Bool { true }
    override var intrinsicContentSize: NSSize {
        NSSize(width: NSView.noIntrinsicMetric, height: NSView.noIntrinsicMetric)
    }

    override func drawDivider(in rect: NSRect) {
        NSColor.separatorColor.setFill()
        rect.fill()
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        setAccessibilityElement(true)
        setAccessibilityRole(.splitter)
        setAccessibilityLabel("Package detail pane splitter")
        setAccessibilityOrientation(.horizontal)
        setAccessibilityMinValue(Int(topMinimum))
        setAccessibilityMaxValue(Int(maximumPosition))
        setAccessibilityHelp("Use Up and Down arrows to resize by 24 points, or hold Shift to resize by 80 points.")
        guard window != nil, !appliedInitialPosition else { return }
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.layoutSubtreeIfNeeded()
            DispatchQueue.main.async { [weak self] in
                guard let self,
                      self.bounds.height > self.topMinimum + self.bottomMinimum else {
                    return
                }
                self.appliedInitialPosition = true
                self.setDivider(position: self.bounds.height * self.initialRatio)
            }
        }
    }

    override func keyDown(with event: NSEvent) {
        let amount: CGFloat = event.modifierFlags.contains(.shift) ? 80 : 24
        switch event.keyCode {
        case 125: moveDivider(by: amount)
        case 126: moveDivider(by: -amount)
        case 115: setDivider(position: topMinimum)
        case 119: setDivider(position: maximumPosition)
        default: super.keyDown(with: event)
        }
    }

    override func accessibilityPerformIncrement() -> Bool {
        moveDivider(by: 24)
        return true
    }

    override func accessibilityPerformDecrement() -> Bool {
        moveDivider(by: -24)
        return true
    }

    override func accessibilityValue() -> Any? {
        guard subviews.count >= 2 else { return 0 }
        return Int(subviews[0].frame.height)
    }

    private var maximumPosition: CGFloat {
        max(topMinimum, bounds.height - dividerThickness - bottomMinimum)
    }

    private func moveDivider(by amount: CGFloat) {
        guard subviews.count >= 2 else { return }
        setDivider(position: subviews[0].frame.height + amount)
    }

    private func setDivider(position: CGFloat) {
        setPosition(min(max(position, topMinimum), maximumPosition), ofDividerAt: 0)
        setAccessibilityMinValue(Int(topMinimum))
        setAccessibilityMaxValue(Int(maximumPosition))
        setAccessibilityValue(Int(subviews.first?.frame.height ?? 0))
    }
}
