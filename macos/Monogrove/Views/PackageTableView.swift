import AppKit
import SwiftUI

/// SwiftUI adapter for AppKit's virtualized package table.
///
/// `makeNSView` creates the persistent native control once; `updateNSView`
/// applies later state changes. The nested coordinator is an AppKit
/// delegate/data-source adapter, not application state storage.
struct PackageTableView: NSViewRepresentable {
    let packages: [PackageSpread]
    @Binding var selectedID: String?

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeNSView(context: Context) -> NSScrollView {
        let table = KeyboardTableView()
        table.headerView = nil
        // The automatic style adds its own insets, pushing rows off the
        // sidebar's edges.
        table.style = .plain
        table.rowHeight = MonogroveMetrics.Sidebar.packageRowHeight
        table.intercellSpacing = .zero
        table.selectionHighlightStyle = .none
        table.usesAlternatingRowBackgroundColors = false
        table.backgroundColor = MonogroveColors.surface2
        table.allowsEmptySelection = false
        table.focusRingType = .exterior
        table.setAccessibilityLabel("Packages")

        let column = NSTableColumn(identifier: NSUserInterfaceItemIdentifier("Package"))
        column.resizingMask = .autoresizingMask
        table.addTableColumn(column)
        table.delegate = context.coordinator
        table.dataSource = context.coordinator
        table.onSpace = { [weak coordinator = context.coordinator] row in
            coordinator?.select(row: row)
        }

        let scroll = NSScrollView()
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

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        context.coordinator.parent = self
        guard let table = context.coordinator.table else { return }
        if context.coordinator.renderedPackages != packages {
            context.coordinator.renderedPackages = packages
            table.reloadData()
        }
        if let selectedID,
           let row = packages.firstIndex(where: { $0.id == selectedID }),
           table.selectedRow != row {
            let previousRow = table.selectedRow
            table.selectRowIndexes(IndexSet(integer: row), byExtendingSelection: false)
            table.scrollRowToVisible(row)
            let rowsToRefresh = IndexSet([previousRow, row].filter { $0 >= 0 })
            table.reloadData(
                forRowIndexes: rowsToRefresh,
                columnIndexes: IndexSet(integer: 0)
            )
        }
    }

    @MainActor
    final class Coordinator: NSObject, NSTableViewDataSource, NSTableViewDelegate {
        var parent: PackageTableView
        weak var table: NSTableView?
        var renderedPackages: [PackageSpread] = []

        init(parent: PackageTableView) {
            self.parent = parent
        }

        func numberOfRows(in tableView: NSTableView) -> Int {
            parent.packages.count
        }

        func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
            guard parent.packages.indices.contains(row) else { return nil }
            let identifier = NSUserInterfaceItemIdentifier("PackageCell")
            let cell = (tableView.makeView(withIdentifier: identifier, owner: nil) as? PackageTableCell)
                ?? PackageTableCell(identifier: identifier)
            cell.configure(with: parent.packages[row], selected: tableView.selectedRow == row)
            return cell
        }

        func tableView(_ tableView: NSTableView, rowViewForRow row: Int) -> NSTableRowView? {
            PackageTableRowView()
        }

        func tableViewSelectionDidChange(_ notification: Notification) {
            guard let table, parent.packages.indices.contains(table.selectedRow) else { return }
            let previousRow = parent.packages.firstIndex { $0.id == parent.selectedID }
            parent.selectedID = parent.packages[table.selectedRow].id
            let rowsToRefresh = IndexSet(
                [previousRow, table.selectedRow].compactMap { $0 }.filter { $0 >= 0 }
            )
            table.reloadData(
                forRowIndexes: rowsToRefresh,
                columnIndexes: IndexSet(integer: 0)
            )
        }

        func select(row: Int) {
            guard parent.packages.indices.contains(row) else { return }
            let previousRow = table?.selectedRow ?? -1
            table?.selectRowIndexes(IndexSet(integer: row), byExtendingSelection: false)
            parent.selectedID = parent.packages[row].id
            table?.reloadData(
                forRowIndexes: IndexSet([previousRow, row].filter { $0 >= 0 }),
                columnIndexes: IndexSet(integer: 0)
            )
        }
    }
}

@MainActor
private final class KeyboardTableView: NSTableView {
    var onSpace: ((Int) -> Void)?

    override func keyDown(with event: NSEvent) {
        if event.keyCode == 49 {
            onSpace?(selectedRow)
            return
        }
        super.keyDown(with: event)
    }
}

@MainActor
private final class PackageTableCell: NSTableCellView {
    private let nameLabel = NSTextField(labelWithString: "")
    private let countLabel = NSTextField(labelWithString: "")
    private let severityGlyph = SeverityGlyphView()
    private let criticalIcon = NSImageView()

    init(identifier: NSUserInterfaceItemIdentifier) {
        super.init(frame: .zero)
        self.identifier = identifier

        nameLabel.font = MonogroveAppKitTypography.packageName(selected: false)
        nameLabel.lineBreakMode = .byTruncatingTail
        countLabel.font = MonogroveAppKitTypography.packageCount
        countLabel.textColor = MonogroveColors.muted
        countLabel.alignment = .right
        criticalIcon.contentTintColor = AccessibleStatusColors.danger

        for view in [nameLabel, countLabel, severityGlyph, criticalIcon] {
            view.translatesAutoresizingMaskIntoConstraints = false
            addSubview(view)
        }
        let layout = MonogroveMetrics.Layout.self
        NSLayoutConstraint.activate([
            severityGlyph.leadingAnchor.constraint(equalTo: leadingAnchor, constant: layout.edge),
            severityGlyph.centerYAnchor.constraint(equalTo: centerYAnchor),
            severityGlyph.widthAnchor.constraint(equalToConstant: layout.iconColumn),
            severityGlyph.heightAnchor.constraint(equalToConstant: layout.iconColumn),
            nameLabel.leadingAnchor.constraint(equalTo: severityGlyph.trailingAnchor, constant: layout.iconGap),
            nameLabel.centerYAnchor.constraint(equalTo: centerYAnchor),
            criticalIcon.leadingAnchor.constraint(equalTo: nameLabel.trailingAnchor, constant: 5),
            criticalIcon.centerYAnchor.constraint(equalTo: centerYAnchor),
            criticalIcon.widthAnchor.constraint(equalToConstant: 12),
            countLabel.leadingAnchor.constraint(greaterThanOrEqualTo: criticalIcon.trailingAnchor, constant: 6),
            countLabel.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -layout.edge),
            countLabel.centerYAnchor.constraint(equalTo: centerYAnchor),
            countLabel.widthAnchor.constraint(greaterThanOrEqualToConstant: 28)
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(with package: PackageSpread, selected: Bool) {
        nameLabel.stringValue = package.name
        countLabel.stringValue = "\(package.projectCount)"
        nameLabel.font = MonogroveAppKitTypography.packageName(selected: selected)
        nameLabel.textColor = MonogroveColors.ink
        countLabel.textColor = selected ? MonogroveColors.ink2 : MonogroveColors.muted
        severityGlyph.level = package.worstSeverity.glyphLevel
        severityGlyph.tone = package.worstSeverity == .critical ? package.advisoryTone() : nil
        let hasCritical = package.advisories?.contains { $0.severity.uppercased() == "CRITICAL" } == true
        criticalIcon.image = hasCritical ? NSImage(named: "LucideShieldAlert") : nil
        criticalIcon.isHidden = !hasCritical
        setAccessibilityElement(true)
        let projectsLabel = package.projectCount == 1 ? "1 project" : "\(package.projectCount) projects"
        let latestLabel = package.latestVersion.isEmpty ? "" : ", latest \(package.latestVersion)"
        setAccessibilityLabel("\(package.name), \(package.worstSeverity.title)\(latestLabel), \(projectsLabel)")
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
