import SwiftUI

/// The name of a group in a list, which closes and opens it.
struct GroupHeading: View {
    @Environment(MonogroveTheme.self) private var theme

    let title: String
    /// The colour of its alert square, for a security problem.
    let tone: Severity?
    let count: String
    /// Nil when it can't be closed.
    let isOpen: Bool?
    let accessibilityLabel: String
    let toggle: () -> Void

    var body: some View {
        Group {
            if let isOpen {
                Button(action: toggle) { label }
                    .buttonStyle(.plain)
                    .accessibilityValue(isOpen ? "Expanded" : "Collapsed")
            } else {
                label.accessibilityElement(children: .ignore)
            }
        }
        .accessibilityLabel(accessibilityLabel)
        .accessibilityAddTraits(.isHeader)
    }

    private var label: some View {
        HStack(spacing: MonogroveMetrics.Layout.iconGap) {
            if let tone { SeverityGlyph(level: .alert, tone: tone) }
            Text(title)
                .font(MonogroveTypography.heading)
                .foregroundStyle(theme.ink)
            Text(count)
                .font(MonogroveTypography.compactVersion)
                .foregroundStyle(theme.muted)
            Spacer(minLength: 0)
            if let isOpen {
                MonogroveIcon(name: "LucideChevronDown", size: 14)
                    .foregroundStyle(theme.muted)
                    .rotationEffect(.degrees(isOpen ? 0 : -90))
                    .padding(.trailing, -MonogroveMetrics.Layout.chevronInset)
            }
        }
        .padding(.trailing, MonogroveMetrics.Layout.edge)
        .frame(maxHeight: .infinity)
        .contentShape(Rectangle())
    }
}

/// The bar a group's heading sits on, across the whole list.
struct GroupBar: ViewModifier {
    @Environment(MonogroveTheme.self) private var theme

    func body(content: Content) -> some View {
        content
            .frame(height: MonogroveMetrics.Sidebar.headingHeight)
            .background(theme.hover)
            .overlay(alignment: .bottom) { Rectangle().fill(theme.lineStrong).frame(height: 1) }
            // Drawn above the bar, so it is out of sight when the bar is at the top.
            .overlay(alignment: .top) { Rectangle().fill(theme.lineStrong).frame(height: 1).offset(y: -1) }
    }
}
