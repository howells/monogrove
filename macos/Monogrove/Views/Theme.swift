import AppKit
import Observation
import SwiftUI

extension Font {
    /// Reproduces the original React/Wails type scale literally. CSS pixels in
    /// the canonical 1280 × 820 reference map one-to-one to macOS points.
    ///
    /// Do not replace these values with broad semantic text styles: doing so
    /// collapses distinct sizes such as 11.5, 12.5, and 15 into the same
    /// platform style and destroys the original hierarchy.
    static func monogrove(
        size: CGFloat,
        weight: Font.Weight = .regular,
        design: Font.Design = .default
    ) -> Font {
        .system(size: size, weight: weight, design: design)
    }
}

enum AccessibleStatusColors {
    static let success = dynamic(
        light: NSColor(srgbRed: 0.00, green: 0.34, blue: 0.16, alpha: 1),
        dark: NSColor(srgbRed: 0.48, green: 0.88, blue: 0.58, alpha: 1)
    )
    static let warning = dynamic(
        light: NSColor(srgbRed: 0.48, green: 0.25, blue: 0.00, alpha: 1),
        dark: NSColor(srgbRed: 1.00, green: 0.72, blue: 0.34, alpha: 1)
    )
    static let minor = dynamic(
        light: NSColor(srgbRed: 0.40, green: 0.29, blue: 0.00, alpha: 1),
        dark: NSColor(srgbRed: 1.00, green: 0.84, blue: 0.38, alpha: 1)
    )
    static let danger = dynamic(
        light: NSColor(srgbRed: 0.62, green: 0.00, blue: 0.04, alpha: 1),
        dark: NSColor(srgbRed: 1.00, green: 0.48, blue: 0.48, alpha: 1)
    )

    private static func dynamic(light: NSColor, dark: NSColor) -> NSColor {
        MonogroveColors.dynamic(light: light, dark: dark)
    }
}

/// Saturated status colours used by non-text graphics such as six-point dots,
/// distribution bars, and selection chips. Text keeps using
/// `AccessibleStatusColors`, whose darker light-mode values meet contrast
/// requirements. Keeping the two roles separate restores the crisp semantic
/// accents from the original interface without weakening readable labels.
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

    static let canvas = dynamic(light: rgb(0xF7F6F3), dark: rgb(0x202126))
    static let surface = dynamic(light: rgb(0xFFFFFF), dark: rgb(0x2B2C32))
    static let surface2 = dynamic(light: rgb(0xF8F8F6), dark: rgb(0x24252A))
    static let hover = dynamic(light: rgb(0xF1F0ED), dark: rgb(0x33343B))
    /// A selected row: one step firmer than hover, still neutral, so colour
    /// stays reserved for state.
    static let selection = dynamic(light: rgb(0xE9E7E2), dark: rgb(0x3A3B43))
    /// The chosen one of a few controls. It has no row around it to help, so it
    /// is a step firmer than a selected row.
    static let selectedControl = dynamic(light: rgb(0xDDDAD3), dark: rgb(0x4B4C56))
    /// The outline of an empty control, at least 3:1 on every surface.
    static let controlOutline = dynamic(light: rgb(0x85878E), dark: rgb(0x8E9099))
    static let line = dynamic(light: rgb(0xE6E4DF), dark: rgb(0x3C3D44))
    static let lineStrong = dynamic(light: rgb(0xCECBC4), dark: rgb(0x565861))
    static let ink = dynamic(light: rgb(0x24252B), dark: rgb(0xF2F2F4))
    static let ink2 = dynamic(light: rgb(0x4B4C53), dark: rgb(0xD6D7DB))
    static let muted = dynamic(light: rgb(0x777980), dark: rgb(0xA2A4AC))
    static let mutedSoft = dynamic(light: rgb(0xA5A6AB), dark: rgb(0x7A7C85))
    /// One slate accent, shared with the terminal UI, for the primary action,
    /// checked targets and selected distribution. Everything else is neutral.
    static let accent = dynamic(light: rgb(0x2F5F82), dark: rgb(0x8FAECB))
    static let accentSoft = dynamic(light: rgb(0xE3EBF2), dark: rgb(0x26384A))
    static let accentInk = dynamic(light: rgb(0x24506F), dark: rgb(0xAFC6DC))
    /// Text on a filled accent. The dark accent is light enough that white
    /// text falls below 3:1, so dark appearance sets deep ink on it instead.
    static let onAccent = dynamic(light: rgb(0xFFFFFF), dark: rgb(0x0F1B27))
}

/// Semantic SwiftUI colors backed by AppKit's dynamic `NSColor` values.
/// Descendants receive this through the environment, so appearance and
/// accessibility changes do not require passing a theme through every view.
@MainActor
@Observable
final class MonogroveTheme {
    let canvas = Color(nsColor: MonogroveColors.canvas)
    let surface = Color(nsColor: MonogroveColors.surface)
    let secondarySurface = Color(nsColor: MonogroveColors.surface2)
    let hover = Color(nsColor: MonogroveColors.hover)
    let selection = Color(nsColor: MonogroveColors.selection)
    let selectedControl = Color(nsColor: MonogroveColors.selectedControl)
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

    func severity(_ severity: Severity, increasedContrast: Bool = false) -> Color {
        switch severity {
        case .current: increasedContrast ? .primary : .secondary
        case .patch: Color(nsColor: AccessibleStatusColors.success)
        case .minor: Color(nsColor: AccessibleStatusColors.minor)
        case .major: Color(nsColor: AccessibleStatusColors.warning)
        case .critical: Color(nsColor: AccessibleStatusColors.danger)
        case .unknown: .secondary
        }
    }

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
