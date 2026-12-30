import SwiftUI

/// The two button treatments: a filled blue primary action and a
/// bordered surface action, both at the 28-point standard control height.
struct MonogroveButtonStyle: ButtonStyle {
    enum Kind {
        case primary
        case secondary
    }

    var kind: Kind = .secondary

    func makeBody(configuration: Configuration) -> some View {
        MonogroveButtonBody(configuration: configuration, kind: kind)
    }
}

private struct MonogroveButtonBody: View {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.isEnabled) private var isEnabled

    let configuration: ButtonStyleConfiguration
    let kind: MonogroveButtonStyle.Kind

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius)
        configuration.label
            .font(MonogroveTypography.body)
            .foregroundStyle(kind == .primary ? theme.onAccent : theme.ink)
            .lineLimit(1)
            .padding(.horizontal, 12)
            .frame(minHeight: MonogroveMetrics.Control.standardHeight)
            .background(kind == .primary ? theme.accent : theme.surface, in: shape)
            .overlay {
                if kind == .secondary {
                    shape.stroke(theme.line, lineWidth: 1)
                }
            }
            .contentShape(shape)
            .opacity(isEnabled ? (configuration.isPressed ? 0.82 : 1) : 0.45)
    }
}

private struct TabButtonStyle: ButtonStyle {
    let isSelected: Bool

    func makeBody(configuration: Configuration) -> some View {
        TabButtonBody(configuration: configuration, isSelected: isSelected)
    }
}

private struct TabButtonBody: View {
    @Environment(MonogroveTheme.self) private var theme

    let configuration: ButtonStyleConfiguration
    let isSelected: Bool

    var body: some View {
        configuration.label
            .font(MonogroveTypography.compact)
            .foregroundStyle(isSelected ? theme.ink : theme.secondaryInk)
            .lineLimit(1)
            .padding(.horizontal, MonogroveMetrics.Layout.outset)
            .frame(height: MonogroveMetrics.Control.compactHeight)
            .background {
                if isSelected {
                    RoundedRectangle(cornerRadius: MonogroveMetrics.Control.compactRadius)
                        .fill(theme.raisedTab)
                        .shadow(color: .black.opacity(0.14), radius: 0.75, y: 0.5)
                        .padding(1)
                }
            }
            .contentShape(Rectangle())
            .opacity(configuration.isPressed ? 0.82 : 1)
    }
}

/// One choice from a few, drawn like the Mac's segmented control: a grey groove
/// with the chosen tab raised out of it. With keyboard navigation on, the arrow
/// keys move the choice.
struct MonogroveTabs<Value: Hashable>: View {
    let accessibilityLabel: String
    let options: [(title: String, value: Value)]
    @Binding var selection: Value
    @Environment(MonogroveTheme.self) private var theme
    @FocusState private var focused: Value?

    var body: some View {
        HStack(spacing: 0) {
            ForEach(options, id: \.value) { option in
                Button(option.title) { selection = option.value }
                    .buttonStyle(TabButtonStyle(isSelected: option.value == selection))
                    .focused($focused, equals: option.value)
                    .accessibilityAddTraits(option.value == selection ? .isSelected : [])
            }
        }
        .background(theme.tabTrack, in: RoundedRectangle(cornerRadius: MonogroveMetrics.Control.standardRadius))
        .fixedSize()
        .onMoveCommand { direction in
            switch direction {
            case .left: move(by: -1)
            case .right: move(by: 1)
            default: break
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityLabel)
    }

    private func move(by step: Int) {
        guard let current = options.firstIndex(where: { $0.value == selection }),
              options.indices.contains(current + step) else { return }
        selection = options[current + step].value
        focused = selection
    }
}

/// One choice from a list, shown as its current value and a chevron at the end of
/// a sidebar header.
struct QuietMenu<Value: Hashable>: View {
    @Environment(MonogroveTheme.self) private var theme

    let accessibilityLabel: String
    let options: [(title: String, value: Value)]
    @Binding var selection: Value
    var counts: [Value: Int] = [:]
    /// Sets the first option apart, when it means "no filter".
    var dividesFirst = false

    private var title: String { options.first { $0.value == selection }?.title ?? "" }

    var body: some View {
        Menu {
            Picker(accessibilityLabel, selection: $selection) {
                ForEach(options, id: \.value) { option in
                    Text(option.title).badge(counts[option.value] ?? 0).tag(option.value)
                    if dividesFirst, option.value == options.first?.value { Divider() }
                }
            }
            .pickerStyle(.inline)
            .labelsHidden()
        } label: {
            HStack(spacing: 4) {
                Text(title)
                    .font(MonogroveTypography.compact)
                    .foregroundStyle(theme.secondaryInk)
                MonogroveIcon(name: "LucideChevronDown", size: 14)
                    .foregroundStyle(theme.mutedSoft)
                    .padding(.trailing, -MonogroveMetrics.Layout.chevronInset)
            }
            .frame(minHeight: MonogroveMetrics.Control.minimumHitRegion)
            .contentShape(Rectangle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .accessibilityLabel(accessibilityLabel)
        .accessibilityValue(title)
    }
}

/// An icon in the shared icon column, then text on the shared text edge.
struct IconColumnLabelStyle: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: MonogroveMetrics.Layout.iconGap) {
            configuration.icon
                .frame(width: MonogroveMetrics.Layout.iconColumn)
            configuration.title
        }
    }
}

/// A disclosure that draws its own arrow. In a list the standard one is hidden,
/// so nothing shows that the row opens.
struct RowDisclosureStyle: DisclosureGroupStyle {
    func makeBody(configuration: Configuration) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                configuration.isExpanded.toggle()
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: "chevron.right")
                        .imageScale(.small)
                        .rotationEffect(.degrees(configuration.isExpanded ? 90 : 0))
                        .foregroundStyle(.secondary)
                    configuration.label
                }
                .frame(minHeight: MonogroveMetrics.Control.minimumHitRegion)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(configuration.isExpanded ? "Expanded" : "Collapsed")
            if configuration.isExpanded {
                configuration.content
            }
        }
    }
}

/// The filter at the top of a list.
struct FilterField: View {
    @Environment(MonogroveTheme.self) private var theme
    @FocusState private var focused: Bool

    let label: String
    @Binding var text: String

    var body: some View {
        HStack(spacing: MonogroveMetrics.Layout.iconGap) {
            MonogroveIcon(name: "LucideSearch", size: MonogroveMetrics.Layout.iconColumn)
                .foregroundStyle(theme.mutedSoft)
                .accessibilityHidden(true)
            TextField(label, text: $text)
                .font(MonogroveTypography.compact)
                .textFieldStyle(.plain)
                .focused($focused)
                .accessibilityLabel(label)
        }
        .frame(height: MonogroveMetrics.Layout.bandHeight)
        // The whole row is the field, not only its text.
        .contentShape(Rectangle())
        .onTapGesture { focused = true }
    }
}
