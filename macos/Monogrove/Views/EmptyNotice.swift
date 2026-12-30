import SwiftUI

/// What an empty list or page says in place of its content, with a way on.
struct EmptyNotice<Action: View>: View {
    @Environment(MonogroveTheme.self) private var theme

    let title: String
    var detail: String?
    @ViewBuilder var action: Action

    var body: some View {
        VStack(spacing: 8) {
            Text(title)
                .font(MonogroveTypography.pageHeading)
                .foregroundStyle(theme.ink)
                .accessibilityAddTraits(.isHeader)
            if let detail {
                Text(detail)
                    .font(MonogroveTypography.reading)
                    .foregroundStyle(theme.secondaryInk)
                    .textSelection(.enabled)
            }
            action
                .buttonStyle(MonogroveButtonStyle())
                .padding(.top, 6)
        }
        .multilineTextAlignment(.center)
        .frame(maxWidth: 420)
        .padding(MonogroveMetrics.Layout.edge)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .contain)
    }
}

extension EmptyNotice where Action == EmptyView {
    init(title: String, detail: String? = nil) {
        self.init(title: title, detail: detail) { EmptyView() }
    }
}
