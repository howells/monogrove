import AppKit
import SwiftUI

/// The list of packages in its groups. AppKit's table keeps thousands of rows quick
/// and gives the arrow keys for free.
struct PackageTableView: NSViewRepresentable {
    enum Row: Equatable {
        case heading(title: String, tone: Severity?, count: Int)
        case package(PackageRow)

        var name: String? {
            if case .package(let row) = self { row.name } else { nil }
        }
    }

    let rows: [Row]
    let selected: String?
    let select: (String) -> Void

    init(sections: [PackageOverview.Section], selected: String?, select: @escaping (String) -> Void) {
        rows = sections.flatMap { section in
            (section.title.map { [Row.heading(title: $0, tone: section.tone, count: section.rows.count)] } ?? []) + section.rows.map(Row.package)
        }
        self.selected = selected
        self.select = select
    }

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeNSView(context: Context) -> PackageScrollView {
        let table = NSTableView()
        table.headerView = nil
        // The automatic style adds its own insets, pushing rows off the
        // sidebar's edges.
        table.style = .plain
        table.rowHeight = MonogroveMetrics.Sidebar.packageRowHeight
        table.intercellSpacing = .zero
        table.selectionHighlightStyle = .none
        table.usesAlternatingRowBackgroundColors = false
        table.backgroundColor = MonogroveColors.surface2
        table.focusRingType = .exterior
        table.setAccessibilityLabel("Packages")

        let column = NSTableColumn(identifier: NSUserInterfaceItemIdentifier("Package"))
        column.resizingMask = .autoresizingMask
        table.addTableColumn(column)
        table.delegate = context.coordinator
        table.dataSource = context.coordinator

        let scroll = PackageScrollView()
        scroll.documentView = table
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.drawsBackground = false
        scroll.backgroundColor = MonogroveColors.surface2
        scroll.automaticallyAdjustsContentInsets = false
        scroll.contentInsets = NSEdgeInsets(
            top: MonogroveMetrics.Layout.listInset,
            left: 0,
            bottom: MonogroveMetrics.Layout.listInset,
            right: 0
        )
        context.coordinator.table = table
        return scroll
    }

    func updateNSView(_ scroll: PackageScrollView, context: Context) {
        let coordinator = context.coordinator
        guard let table = coordinator.table else { return }
        coordinator.parent = self
        let isNew = coordinator.shownRows != rows
        guard isNew || coordinator.shownSelection != selected else { return }
        coordinator.isUpdating = true
        defer { coordinator.isUpdating = false }
        if isNew { table.reloadData() }
        coordinator.shownRows = rows
        coordinator.shownSelection = selected
        guard let row = rows.firstIndex(where: { $0.name == selected }), selected != nil else {
            table.deselectAll(nil)
            return
        }
        table.selectRowIndexes(IndexSet(integer: row), byExtendingSelection: false)
        // A group's first package keeps its heading in view above it.
        let first = row > 0 && rows[row - 1].name == nil ? row - 1 : row
        scroll.reveal(first...row)
    }

    @MainActor
    final class Coordinator: NSObject, NSTableViewDataSource, NSTableViewDelegate {
        var parent: PackageTableView
        weak var table: NSTableView?
        var shownRows: [Row] = []
        var shownSelection: String?
        /// The table reports every selection, including the ones made from here.
        var isUpdating = false

        init(parent: PackageTableView) {
            self.parent = parent
        }

        func numberOfRows(in tableView: NSTableView) -> Int {
            parent.rows.count
        }

        func tableView(_ tableView: NSTableView, heightOfRow row: Int) -> CGFloat {
            parent.rows[row].name == nil ? MonogroveMetrics.Sidebar.headingHeight : MonogroveMetrics.Sidebar.packageRowHeight
        }

        func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
            switch parent.rows[row] {
            case .heading(let title, let tone, let count):
                let cell = reuse(PackageHeadingCell.self, in: tableView)
                cell.configure(title: title, tone: tone, count: count)
                return cell
            case .package(let package):
                let cell = reuse(PackageTableCell.self, in: tableView)
                cell.configure(with: package)
                return cell
            }
        }

        private func reuse<Cell: NSTableCellView>(_ type: Cell.Type, in tableView: NSTableView) -> Cell {
            let identifier = NSUserInterfaceItemIdentifier(String(describing: type))
            if let cell = tableView.makeView(withIdentifier: identifier, owner: nil) as? Cell { return cell }
            let cell = Cell(frame: .zero)
            cell.identifier = identifier
            return cell
        }

        func tableView(_ tableView: NSTableView, rowViewForRow row: Int) -> NSTableRowView? {
            PackageTableRowView()
        }

        func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool {
            parent.rows[row].name != nil
        }

        func tableView(_ tableView: NSTableView, selectionIndexesForProposedSelection proposed: IndexSet) -> IndexSet {
            // A click on a heading or below the list leaves the choice as it is.
            guard let row = proposed.first, parent.rows[row].name != nil else { return tableView.selectedRowIndexes }
            return proposed
        }

        func tableViewSelectionDidChange(_ notification: Notification) {
            guard !isUpdating, let table, parent.rows.indices.contains(table.selectedRow),
                  let name = parent.rows[table.selectedRow].name else { return }
            shownSelection = name
            parent.select(name)
        }
    }
}

/// Scrolls to the chosen row once there is a list to scroll. Before its first
/// layout a table has no height, and any row counts as out of view.
@MainActor
final class PackageScrollView: NSScrollView {
    private var pending: ClosedRange<Int>?

    func reveal(_ rows: ClosedRange<Int>) {
        pending = rows
        needsLayout = true
    }

    override func layout() {
        super.layout()
        guard let rows = pending, contentSize.height > 0, let table = documentView as? NSTableView,
              table.numberOfRows > rows.upperBound else { return }
        pending = nil
        table.scrollToVisible(table.rect(ofRow: rows.lowerBound).union(table.rect(ofRow: rows.upperBound)))
    }
}

@MainActor
private final class PackageHeadingCell: NSTableCellView {
    private let label = NSTextField(labelWithString: "")
    private let glyph = SeverityGlyphView()
    private let stack = NSStackView()

    override init(frame: NSRect) {
        super.init(frame: frame)
        label.font = MonogroveAppKitTypography.heading
        label.textColor = MonogroveColors.ink
        glyph.level = .alert
        stack.setViews([glyph, label], in: .leading)
        stack.spacing = MonogroveMetrics.Layout.iconGap
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)
        NSLayoutConstraint.activate([
            glyph.widthAnchor.constraint(equalToConstant: MonogroveMetrics.Layout.iconColumn),
            glyph.heightAnchor.constraint(equalToConstant: MonogroveMetrics.Layout.iconColumn),
            stack.leadingAnchor.constraint(equalTo: leadingAnchor, constant: MonogroveMetrics.Layout.edge),
            // Nearer the packages below it than the ones above.
            stack.centerYAnchor.constraint(equalTo: centerYAnchor, constant: 4)
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(title: String, tone: Severity?, count: Int) {
        label.stringValue = title
        glyph.isHidden = tone == nil
        glyph.tone = tone
        setAccessibilityElement(true)
        setAccessibilityLabel("\(title), \(TextFormat.count(count, "package"))")
    }
}

@MainActor
private final class PackageTableCell: NSTableCellView {
    private let nameLabel = NSTextField(labelWithString: "")
    private let valueLabel = NSTextField(labelWithString: "")

    override init(frame: NSRect) {
        super.init(frame: frame)
        nameLabel.font = MonogroveAppKitTypography.packageName
        nameLabel.textColor = MonogroveColors.ink
        nameLabel.lineBreakMode = .byTruncatingMiddle
        nameLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        valueLabel.font = MonogroveAppKitTypography.packageCount
        valueLabel.textColor = MonogroveColors.muted
        for view in [nameLabel, valueLabel] {
            view.translatesAutoresizingMaskIntoConstraints = false
            addSubview(view)
        }
        let edge = MonogroveMetrics.Layout.edge
        NSLayoutConstraint.activate([
            nameLabel.leadingAnchor.constraint(equalTo: leadingAnchor, constant: edge),
            nameLabel.centerYAnchor.constraint(equalTo: centerYAnchor),
            valueLabel.leadingAnchor.constraint(greaterThanOrEqualTo: nameLabel.trailingAnchor, constant: 8),
            valueLabel.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -edge),
            valueLabel.centerYAnchor.constraint(equalTo: centerYAnchor)
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(with package: PackageRow) {
        nameLabel.stringValue = package.name
        nameLabel.toolTip = package.name
        valueLabel.stringValue = package.value
        setAccessibilityElement(true)
        setAccessibilityLabel("\(package.name), \(package.detail)")
    }
}

@MainActor
private final class PackageTableRowView: NSTableRowView {
    private var trackingAreaReference: NSTrackingArea?
    private var isHovered = false

    override func updateTrackingAreas() {
        if let trackingAreaReference {
            removeTrackingArea(trackingAreaReference)
        }
        let area = NSTrackingArea(
            rect: bounds,
            options: [.activeInKeyWindow, .mouseEnteredAndExited, .inVisibleRect],
            owner: self,
            userInfo: nil
        )
        addTrackingArea(area)
        trackingAreaReference = area
        super.updateTrackingAreas()
    }

    override func mouseEntered(with event: NSEvent) {
        isHovered = true
        needsDisplay = true
    }

    override func mouseExited(with event: NSEvent) {
        isHovered = false
        needsDisplay = true
    }

    private var highlight: NSBezierPath {
        NSBezierPath(
            roundedRect: bounds.insetBy(
                dx: MonogroveMetrics.Layout.outset,
                dy: (bounds.height - MonogroveMetrics.Sidebar.highlightHeight) / 2
            ),
            xRadius: MonogroveMetrics.Control.standardRadius,
            yRadius: MonogroveMetrics.Control.standardRadius
        )
    }

    override func drawBackground(in dirtyRect: NSRect) {
        if isSelected {
            MonogroveColors.selection.setFill()
        } else if isHovered {
            MonogroveColors.hover.setFill()
        } else {
            return
        }
        highlight.fill()
    }

    override func drawSelection(in dirtyRect: NSRect) {
        guard isSelected else { return }
        MonogroveColors.selection.setFill()
        highlight.fill()
    }
}
