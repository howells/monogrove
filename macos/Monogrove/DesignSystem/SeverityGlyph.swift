import AppKit
import SwiftUI

/// What a row's severity glyph shows. Version drift is drawn as the three
/// places of a semantic version with the place that changed lit, so the
/// glyph reads like the dots in `1.2.3`. A security advisory is an alert
/// square instead, coloured by the advisory's own severity.
enum SeverityGlyphLevel: Equatable {
    case none
    case patch
    case minor
    case major
    case alert

    /// The palette a level draws in unless the caller supplies its own.
    var tone: Severity {
        switch self {
        case .patch: .patch
        case .minor: .minor
        case .major: .major
        case .alert: .critical
        case .none: .unknown
        }
    }
}

extension Severity {
    var glyphLevel: SeverityGlyphLevel {
        switch self {
        case .patch: .patch
        case .minor: .minor
        case .major: .major
        case .critical: .alert
        case .current, .unknown: .none
        }
    }
}

/// The glyph's geometry, defined once on a 16-point grid and shared by the
/// SwiftUI and AppKit renderings. Coordinates are top-left origin.
enum SeverityGlyphGeometry {
    private static let placeCentres: [CGFloat] = [2.5, 8, 13.5]

    static func paths(for level: SeverityGlyphLevel, size: CGFloat) -> (filled: CGPath, empty: CGPath) {
        let scale = size / 16
        var transform = CGAffineTransform(scaleX: scale, y: scale)
        let filled = CGMutablePath()
        let empty = CGMutablePath()

        if level == .alert {
            filled.addRoundedRect(in: CGRect(x: 1, y: 1, width: 14, height: 14), cornerWidth: 3.5, cornerHeight: 3.5)
            filled.addRoundedRect(in: CGRect(x: 7, y: 3.75, width: 2, height: 5.75), cornerWidth: 1, cornerHeight: 1)
            filled.addEllipse(in: CGRect(x: 6.9, y: 10.4, width: 2.2, height: 2.2))
        } else {
            let lit: Int? = switch level {
            case .major: 0
            case .minor: 1
            case .patch: 2
            default: nil
            }
            for (index, centre) in placeCentres.enumerated() {
                if index == lit {
                    filled.addRoundedRect(
                        in: CGRect(x: centre - 2.75, y: 6.25, width: 5.5, height: 3.5),
                        cornerWidth: 1.75,
                        cornerHeight: 1.75
                    )
                } else {
                    empty.addEllipse(in: CGRect(x: centre - 1.25, y: 6.75, width: 2.5, height: 2.5))
                }
            }
        }

        return (
            filled.copy(using: &transform) ?? filled,
            empty.copy(using: &transform) ?? empty
        )
    }
}

struct SeverityGlyph: View {
    @Environment(MonogroveTheme.self) private var theme

    let level: SeverityGlyphLevel
    /// Overrides the level's palette, for scales such as advisory severity
    /// where the lowest step should not read as safe.
    var tone: Severity?
    var size: CGFloat = 14

    var body: some View {
        let paths = SeverityGlyphGeometry.paths(for: level, size: size)
        let tone = tone ?? level.tone
        ZStack {
            Path(paths.empty).fill(theme.mutedSoft)
            Path(paths.filled).fill(fill(tone), style: FillStyle(eoFill: true))
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }

    private func fill(_ tone: Severity) -> Color {
        switch tone {
        case .current, .unknown: theme.secondaryInk
        default: theme.severityGraphic(tone)
        }
    }
}

/// AppKit rendering of `SeverityGlyph` for the virtualized tables.
@MainActor
final class SeverityGlyphView: NSView {
    var level: SeverityGlyphLevel = .none {
        didSet { needsDisplay = true }
    }

    /// Overrides the level's palette, as `SeverityGlyph.tone` does.
    var tone: Severity? {
        didSet { needsDisplay = true }
    }

    override var isFlipped: Bool { true }

    override var intrinsicContentSize: NSSize { NSSize(width: 14, height: 14) }

    override func draw(_ dirtyRect: NSRect) {
        guard let context = NSGraphicsContext.current?.cgContext else { return }
        let paths = SeverityGlyphGeometry.paths(for: level, size: min(bounds.width, bounds.height))
        context.addPath(paths.empty)
        context.setFillColor(MonogroveColors.mutedSoft.cgColor)
        context.fillPath()
        context.addPath(paths.filled)
        let fill = switch tone ?? level.tone {
        case .patch: StatusGraphicColors.success
        case .minor: StatusGraphicColors.minor
        case .major: StatusGraphicColors.warning
        case .critical: StatusGraphicColors.danger
        case .current, .unknown: MonogroveColors.ink2
        }
        context.setFillColor(fill.cgColor)
        context.fillPath(using: .evenOdd)
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        needsDisplay = true
    }
}
