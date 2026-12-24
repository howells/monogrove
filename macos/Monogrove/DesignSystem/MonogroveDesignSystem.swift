import AppKit
import SwiftUI

/// The geometry contract inherited from the original Monogrove interface.
///
/// These are named product decisions, not generic spacing increments. Keeping
/// them here lets native views express intent and ensures the 1280 × 820
/// reference composition remains stable as the implementation evolves.
enum MonogroveMetrics {
    enum Workspace {
        static let initialWidth: CGFloat = 1_280
        static let initialHeight: CGFloat = 820
        static let minimumWidth: CGFloat = 1_040
        static let minimumHeight: CGFloat = 680
        static let titlebarHeight: CGFloat = 48
        static let sidebarWidth: CGFloat = 288
        static let inspectorWidth: CGFloat = 340
        static let separatorWidth: CGFloat = 1
    }

    /// The grid every pane shares, so edges and dividers line up across the
    /// window.
    enum Layout {
        /// Where content starts and ends: text, icons, fields and controls.
        static let edge: CGFloat = 16
        /// How far hover and selection shapes reach past the edge, so what
        /// they hold stays on it.
        static let outset: CGFloat = 8
        /// A leading icon and its gap put row text on a second shared edge.
        static let iconColumn: CGFloat = 14
        static let iconGap: CGFloat = 8
        /// Lucide's chevron is drawn this far inside its box.
        static let chevronInset: CGFloat = 3.5
        /// One row of a header, excluding the divider beneath it.
        static let bandHeight: CGFloat = 39
        /// Two bands and the divider between them.
        static let doubleBandHeight: CGFloat = 79
        /// With its divider, the same height as the titlebar.
        static let footerHeight: CGFloat = 47
        /// Space between a divider and the first or last row of a list.
        static let listInset: CGFloat = 8
    }

    enum Sidebar {
        static let packageRowHeight: CGFloat = 30
        /// Leaves a point clear above and below, so neighbouring rows never touch.
        static let highlightHeight: CGFloat = 28
    }

    enum Detail {
        static let versionRowHeight: CGFloat = 26
        static let versionSourceWidth: CGFloat = 136
        static let versionCountWidth: CGFloat = 54
        static let severityWidth: CGFloat = 76
        static let distributionBarHeight: CGFloat = 6
        static let initialSplitRatio: CGFloat = 0.48
        static let minimumVersionPaneHeight: CGFloat = 160
        static let minimumProjectsPaneHeight: CGFloat = 130
    }

    enum Targets {
        static let rowHeight: CGFloat = 36
        static let columnGap: CGFloat = 16
        /// Below two of these the grid drops to one column, so project paths
        /// keep room to read instead of truncating into each other.
        static let minimumColumnWidth: CGFloat = 240
    }

    enum Control {
        static let checkboxSize: CGFloat = 18
        static let compactHeight: CGFloat = 24
        static let standardHeight: CGFloat = 28
        static let minimumHitRegion: CGFloat = 24
        static let standardRadius: CGFloat = 6
        static let compactRadius: CGFloat = 5
        static let selectedSegmentRadius: CGFloat = 4
        static let statusDotSize: CGFloat = 6
    }

    /// Review rows are taller, to leave room for exposure paths.
    enum Review {
        /// Room for an advisory ID on one line.
        static let minimumFactWidth: CGFloat = 160
        static let pathRowHeight: CGFloat = 44
        static let pathNodeHeight: CGFloat = 24
    }

    enum Banner {
        static let updateMinimumHeight: CGFloat = 38
        static let diagnosticsVerticalInset: CGFloat = 7
    }
}

enum MonogroveTypography {
    static let detailTitle = Font.monogrove(size: 15, weight: .semibold)
    static let sectionTitle = Font.monogrove(size: 13, weight: .semibold)
    static let rowTitle = Font.monogrove(size: 12, weight: .semibold)
    static let packageName = Font.monogrove(size: 12.5)
    static let selectedPackageName = Font.monogrove(size: 12.5, weight: .medium)
    static let body = Font.monogrove(size: 12)
    static let metadata = Font.monogrove(size: 12)
    static let compact = Font.monogrove(size: 11.5)
    static let compactMedium = Font.monogrove(size: 11.5, weight: .medium)
    static let control = Font.monogrove(size: 11, weight: .medium)
    /// Versions are values, not code: tabular sans keeps columns aligned
    /// without the texture of a monospaced face.
    static let version = Font.monogrove(size: 12).monospacedDigit()
    static let compactVersion = Font.monogrove(size: 11.5).monospacedDigit()
    /// Shell commands are code, so they keep a monospaced face.
    static let command = Font.monogrove(size: 11.5, design: .monospaced)
}

@MainActor
enum MonogroveAppKitTypography {
    static func packageName(selected: Bool) -> NSFont {
        .systemFont(ofSize: 12.5, weight: selected ? .medium : .regular)
    }

    static let packageCount = NSFont.monospacedDigitSystemFont(
        ofSize: 11.5,
        weight: .regular
    )
    static let targetName = NSFont.systemFont(ofSize: 12.5, weight: .regular)
    static let targetVersion = NSFont.monospacedDigitSystemFont(
        ofSize: 11.5,
        weight: .regular
    )
}

enum MonogroveMotion {
    static let hoverDuration = 0.10
}

private struct MonogroveHoverSurface: ViewModifier {
    @Environment(MonogroveTheme.self) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var isHovered = false

    let cornerRadius: CGFloat
    let isEnabled: Bool

    func body(content: Content) -> some View {
        content
            .background(
                isHovered && isEnabled ? theme.hover : .clear,
                in: RoundedRectangle(cornerRadius: cornerRadius)
            )
            .onHover { isHovered = $0 }
            .animation(
                reduceMotion ? nil : .easeOut(duration: MonogroveMotion.hoverDuration),
                value: isHovered
            )
    }
}

extension View {
    /// Applies the shared, Reduce Motion-aware hover treatment used by compact
    /// rows and controls throughout the workspace.
    /// A row in a plain list. The list insets it by `Layout.outset`, so the row
    /// pads itself by the rest of the way to `Layout.edge`.
    func monogroveListRow() -> some View {
        // The list is a point short on the trailing side.
        listRowInsets(.init(top: 0, leading: 0, bottom: 0, trailing: -1))
            .listRowSeparator(.hidden)
            .listRowBackground(Color.clear)
    }

    func monogroveHoverSurface(
        cornerRadius: CGFloat = 0,
        isEnabled: Bool = true
    ) -> some View {
        modifier(
            MonogroveHoverSurface(
                cornerRadius: cornerRadius,
                isEnabled: isEnabled
            )
        )
    }
}
