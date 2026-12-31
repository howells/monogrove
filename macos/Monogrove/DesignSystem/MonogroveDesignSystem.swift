import AppKit
import SwiftUI

/// The interface's fixed sizes, named for what they measure and drawn for a
/// 1280 × 820 reference window.
enum MonogroveMetrics {
    enum Workspace {
        static let initialWidth: CGFloat = 1_280
        static let initialHeight: CGFloat = 820
        static let minimumWidth: CGFloat = 1_040
        static let minimumHeight: CGFloat = 680
        static let titlebarHeight: CGFloat = 48
        /// The window buttons, and the space before the tabs beside them.
        static let windowButtonsWidth: CGFloat = 92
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
        /// Lucide's chevron is drawn this far inside its box. Taking it off the
        /// trailing edge centres the chevron on the last digit of the counts below.
        static let chevronInset: CGFloat = 3.5
        /// One row of a header, excluding the divider beneath it.
        static let bandHeight: CGFloat = 39
        /// A pane's header with a title and a line under it.
        static let headerHeight: CGFloat = 51
        /// With its divider, the same height as the titlebar.
        static let footerHeight: CGFloat = 47
        static let noticeHeight: CGFloat = 40
        /// Space between a divider and the first or last row of a list.
        static let listInset: CGFloat = 8
    }

    enum Sidebar {
        static let packageRowHeight: CGFloat = 30
        /// The bar that heads a group and stays in view above its rows.
        static let headingHeight: CGFloat = 32
        /// Leaves a point clear above and below, so neighbouring rows never touch.
        static let highlightHeight: CGFloat = 28
    }

    enum Packages {
        /// Room for each group's version, so what follows starts on one edge.
        static let versionWidth: CGFloat = 72
        static let groupHeight: CGFloat = 34
        /// A checkbox and its gap, so projects start under their version.
        static let placeInset: CGFloat = 28
        static let placeWidth: CGFloat = 260
        static let placeHeight: CGFloat = 32
        /// A comfortable line of text.
        static let readingWidth: CGFloat = 620
    }

    enum Control {
        static let rowHeight: CGFloat = 30
        static let checkboxSize: CGFloat = 16
        static let compactHeight: CGFloat = 24
        static let standardHeight: CGFloat = 28
        static let minimumHitRegion: CGFloat = 24
        static let standardRadius: CGFloat = 6
        static let compactRadius: CGFloat = 5
        static let selectedSegmentRadius: CGFloat = 4
    }

    enum Projects {
        static let rowHeight: CGFloat = 36
        static let highlightHeight: CGFloat = 34
        static let minimumNameWidth: CGFloat = 180
        static let packageWidth: CGFloat = 130
        /// Where a version starts under its package's star.
        static let packageInset: CGFloat = 20
        static let versionWidth: CGFloat = 50
        static let updatesNumberWidth: CGFloat = 24
        static let chartHeight: CGFloat = 18
    }

    enum Prompt {
        /// The same as the Packages tab's list.
        static let packagesWidth = Workspace.sidebarWidth
        static let projectsWidth: CGFloat = 224
        static let countWidth: CGFloat = 24
        /// The canvas around the page, and the page's own margin.
        static let pageMargin: CGFloat = 24
        static let pageInset: CGFloat = 48
        static let pageRadius: CGFloat = 8
        static let lineHeight: CGFloat = 38
        static let fromWidth: CGFloat = 64
        static let arrowWidth: CGFloat = 32
        static let toWidth: CGFloat = 48
        /// An instruction's number and its gap.
        static let numberWidth: CGFloat = 28
    }

}

/// Text is regular. Medium marks titles, headings and headline facts. Only the
/// prompt's page, which is a document, goes heavier.
enum MonogroveTypography {
    static let pageTitle = Font.monogrove(size: 26, weight: .semibold)
    static let pageHeading = Font.monogrove(size: 15, weight: .semibold)
    static let pageBody = Font.monogrove(size: 14)
    static let pageStrong = Font.monogrove(size: 14, weight: .medium)
    static let detailTitle = Font.monogrove(size: 15, weight: .medium)
    static let sectionTitle = Font.monogrove(size: 13, weight: .medium)
    static let heading = Font.monogrove(size: 12, weight: .medium)
    static let packageName = Font.monogrove(size: 12.5)
    static let body = Font.monogrove(size: 12)
    /// Sentences to be read.
    static let reading = Font.monogrove(size: 13)
    static let compact = Font.monogrove(size: 11.5)
    static let control = Font.monogrove(size: 11)
    /// Versions are values, not code: tabular sans keeps columns aligned
    /// without the texture of a monospaced face.
    static let version = Font.monogrove(size: 12).monospacedDigit()
    static let compactVersion = Font.monogrove(size: 11.5).monospacedDigit()
    /// Shell commands are code, so they keep a monospaced face.
    static let command = Font.monogrove(size: 11.5, design: .monospaced)
}

@MainActor
enum MonogroveAppKitTypography {
    static let packageName = NSFont.systemFont(ofSize: 12.5, weight: .regular)

    static let packageCount = NSFont.monospacedDigitSystemFont(
        ofSize: 11.5,
        weight: .regular
    )
    static let heading = NSFont.systemFont(ofSize: 12, weight: .medium)
}

enum MonogroveMotion {
    static let hoverDuration = 0.10
    /// A project's row can cross the whole window on its way to another group.
    static let regroupDuration = 0.5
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
    /// A row in a plain list. The list insets it by `Layout.outset`, so the row
    /// pads itself by the rest of the way to `Layout.edge`.
    func monogroveListRow() -> some View {
        // The list is a point short on the trailing side.
        listRowInsets(.init(top: 0, leading: 0, bottom: 0, trailing: -1))
            .listRowSeparator(.hidden)
            .listRowBackground(Color.clear)
    }

    /// Applies the hover treatment shared by compact rows and controls. It respects
    /// Reduce Motion.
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
