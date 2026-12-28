import AppKit
import Observation
import SwiftUI

extension Font {
    /// Fixed point sizes, drawn for the 1280 × 820 reference window.
    ///
    /// Don't replace them with semantic text styles. Those would merge sizes such
    /// as 11.5 and 12.5 into one and flatten the hierarchy.
    static func monogrove(
        size: CGFloat,
        weight: Font.Weight = .regular,
        design: Font.Design = .default
    ) -> Font {
        .system(size: size, weight: weight, design: design)
    }
}

/// Status colours, for icons, dots and bars only. The words beside them stay in
/// ink, so a screen of findings reads as text with a few marked places.
enum StatusGraphicColors {
    static let success = dynamic(
        light: MonogroveColors.rgb(0x008A57),
        dark: MonogroveColors.rgb(0x5BD99A)
    )
    static let warning = dynamic(
        light: MonogroveColors.rgb(0xB86200),
        dark: MonogroveColors.rgb(0xF2B04B)
    )
    static let minor = dynamic(
        light: MonogroveColors.rgb(0x9A7E00),
        dark: MonogroveColors.rgb(0xE8D05B)
    )
    static let danger = dynamic(
        light: MonogroveColors.rgb(0xD93642),
        dark: MonogroveColors.rgb(0xF3787E)
    )

    private static func dynamic(light: NSColor, dark: NSColor) -> NSColor {
        MonogroveColors.dynamic(light: light, dark: dark)
    }
}

enum MonogroveColors {
    static func rgb(_ value: UInt32, alpha: CGFloat = 1) -> NSColor {
        NSColor(
            srgbRed: CGFloat((value >> 16) & 0xFF) / 255,
            green: CGFloat((value >> 8) & 0xFF) / 255,
            blue: CGFloat(value & 0xFF) / 255,
            alpha: alpha
        )
    }

    static func dynamic(light: NSColor, dark: NSColor) -> NSColor {
        NSColor(name: nil) { appearance in
            let best = appearance.bestMatch(from: [.darkAqua, .aqua])
            return best == .darkAqua ? dark : light
        }
    }

    // Every grey is neutral, like the Mac's own window chrome. A warm or cool cast
    // makes the window look foreign beside its neighbours.
    static let canvas = dynamic(light: rgb(0xF2F2F2), dark: rgb(0x212121))
    static let surface = dynamic(light: rgb(0xFFFFFF), dark: rgb(0x292929))
    static let surface2 = dynamic(light: rgb(0xF2F2F2), dark: rgb(0x212121))
    static let hover = dynamic(light: rgb(0xEAEAEA), dark: rgb(0x303030))
    /// A selected row: one step firmer than hover, still neutral, so colour
    /// stays reserved for state.
    static let selection = dynamic(light: rgb(0xE2E2E2), dark: rgb(0x383838))
    /// The groove a set of tabs sits in, and the raised tab that is chosen.
    static let tabTrack = dynamic(light: rgb(0xE4E4E4), dark: rgb(0x323232))
    static let raisedTab = dynamic(light: rgb(0xFDFDFD), dark: rgb(0x4A4A4A))
    /// The outline of an empty control, at least 3:1 on every surface.
    static let controlOutline = dynamic(light: rgb(0x868686), dark: rgb(0x929292))
    static let line = dynamic(light: rgb(0xE4E4E4), dark: rgb(0x383838))
    static let lineStrong = dynamic(light: rgb(0xCFCFCF), dark: rgb(0x555555))
    static let ink = dynamic(light: rgb(0x303030), dark: rgb(0xE8E8E8))
    static let ink2 = dynamic(light: rgb(0x484848), dark: rgb(0xCFCFCF))
    static let muted = dynamic(light: rgb(0x686868), dark: rgb(0xA3A3A3))
    /// For icons and other marks. Too light for text.
    static let mutedSoft = dynamic(light: rgb(0x8C8C8C), dark: rgb(0x858585))
    /// One slate accent, shared with the terminal UI, for the primary action,
    /// checked targets and selected distribution. Everything else is neutral.
    static let accent = dynamic(light: rgb(0x2F5F82), dark: rgb(0x8FAECB))
    static let accentSoft = dynamic(light: rgb(0xE3EBF2), dark: rgb(0x26384A))
    static let accentInk = dynamic(light: rgb(0x24506F), dark: rgb(0xAFC6DC))
    /// Text on a filled accent. The dark accent is light enough that white
    /// text falls below 3:1, so dark appearance sets deep ink on it instead.
    static let onAccent = dynamic(light: rgb(0xFFFFFF), dark: rgb(0x0F1B27))
}

/// The app's colours, backed by AppKit's dynamic `NSColor` values so they follow
/// appearance and accessibility changes. Views read them from the environment.
@MainActor
@Observable
final class MonogroveTheme {
    let canvas = Color(nsColor: MonogroveColors.canvas)
    let surface = Color(nsColor: MonogroveColors.surface)
    let secondarySurface = Color(nsColor: MonogroveColors.surface2)
    let hover = Color(nsColor: MonogroveColors.hover)
    let selection = Color(nsColor: MonogroveColors.selection)
    let tabTrack = Color(nsColor: MonogroveColors.tabTrack)
    let raisedTab = Color(nsColor: MonogroveColors.raisedTab)
    let controlOutline = Color(nsColor: MonogroveColors.controlOutline)
    let line = Color(nsColor: MonogroveColors.line)
    let lineStrong = Color(nsColor: MonogroveColors.lineStrong)
    let ink = Color(nsColor: MonogroveColors.ink)
    let secondaryInk = Color(nsColor: MonogroveColors.ink2)
    let muted = Color(nsColor: MonogroveColors.muted)
    let mutedSoft = Color(nsColor: MonogroveColors.mutedSoft)
    let accent = Color(nsColor: MonogroveColors.accent)
    let accentSoft = Color(nsColor: MonogroveColors.accentSoft)
    let accentInk = Color(nsColor: MonogroveColors.accentInk)
    let onAccent = Color(nsColor: MonogroveColors.onAccent)

    func severityGraphic(_ severity: Severity) -> Color {
        switch severity {
        case .current: Color(nsColor: MonogroveColors.mutedSoft)
        case .patch: Color(nsColor: StatusGraphicColors.success)
        case .minor: Color(nsColor: StatusGraphicColors.minor)
        case .major: Color(nsColor: StatusGraphicColors.warning)
        case .critical: Color(nsColor: StatusGraphicColors.danger)
        case .unknown: Color(nsColor: MonogroveColors.mutedSoft)
        }
    }
}

struct IconActionButton: View {
    let title: String
    let systemImage: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .frame(
                    minWidth: MonogroveMetrics.Control.minimumHitRegion,
                    minHeight: MonogroveMetrics.Control.minimumHitRegion
                )
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .help(title)
    }
}

struct MonogroveIcon: View {
    let name: String
    var size: CGFloat

    var body: some View {
        // Always beside a label, so VoiceOver skips it rather than reading the
        // asset name.
        Image(decorative: name)
            .resizable()
            .renderingMode(.template)
            .scaledToFit()
            .frame(width: size, height: size)
    }
}
