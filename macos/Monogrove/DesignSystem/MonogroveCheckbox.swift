import SwiftUI

/// Points are in a 16-point box with the origin at the top left.
private enum CheckboxArt {
    static let size = MonogroveMetrics.Control.checkboxSize
    static let radius: CGFloat = 4
    static let strokeWidth: CGFloat = 1.5
    static let tick = [CGPoint(x: 4.9, y: 8.3), CGPoint(x: 7.1, y: 10.5), CGPoint(x: 11.1, y: 5.8)]
    static let dash = [CGPoint(x: 5.1, y: 8), CGPoint(x: 10.9, y: 8)]
}

struct MonogroveCheckbox: View {
    @Environment(MonogroveTheme.self) private var theme

    let isOn: Bool
    /// Some of what it stands for is ticked. Only shown while `isOn` is false.
    var isMixed = false

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: CheckboxArt.radius)
        ZStack {
            if isOn || isMixed {
                shape.fill(theme.accent)
                Path { $0.addLines(isOn ? CheckboxArt.tick : CheckboxArt.dash) }
                    .stroke(
                        theme.onAccent,
                        style: StrokeStyle(lineWidth: CheckboxArt.strokeWidth, lineCap: .round, lineJoin: .round)
                    )
            } else {
                shape.fill(theme.surface)
                shape.strokeBorder(theme.controlOutline, lineWidth: 1)
            }
        }
        .frame(width: CheckboxArt.size, height: CheckboxArt.size)
        .accessibilityHidden(true)
    }
}

/// A row to tick: a checkbox, then whatever the row says.
struct SelectableRow<Content: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let isOn: Bool
    let accessibilityLabel: String
    /// Rows of several lines align their checkbox with the first.
    var alignment = VerticalAlignment.center
    let toggle: () -> Void
    @ViewBuilder let content: Content

    var body: some View {
        Button(action: toggle) {
            HStack(alignment: alignment, spacing: 12) {
                MonogroveCheckbox(isOn: isOn)
                content
            }
            .padding(.vertical, alignment == .top ? 7 : 0)
            .padding(.horizontal, MonogroveMetrics.Layout.outset)
            .frame(maxWidth: .infinity, minHeight: MonogroveMetrics.Control.rowHeight, alignment: .leading)
            .monogroveHoverSurface(cornerRadius: MonogroveMetrics.Control.standardRadius)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .padding(.horizontal, -MonogroveMetrics.Layout.outset)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityLabel)
        .accessibilityValue(isOn ? "selected" : "not selected")
        .accessibilityAddTraits(.isToggle)
    }
}
