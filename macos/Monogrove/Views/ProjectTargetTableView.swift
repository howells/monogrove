import AppKit
import SwiftUI

/// Virtualized project grid implemented on one `NSTableView`. Each AppKit row
/// hosts one or two logical targets, depending on the table's width; this
/// retains native cell reuse while presenting a dense grid.
struct UsageProjectTable: NSViewRepresentable {
    let rows: [PackageProjectUsage]
    @Binding var selection: Set<String>
    @Binding var anchor: Int?

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeNSView(context: Context) -> NSScrollView {
        let table = UsageKeyboardTableView()
        table.headerView = nil
        // The automatic (inset) style adds its own gutter on top of the cell
        // insets, pushing checkboxes far inside the toolbar's left edge.
        table.style = .plain
        table.rowHeight = MonogroveMetrics.Targets.rowHeight
        table.intercellSpacing = .zero
        table.allowsEmptySelection = true
        table.selectionHighlightStyle = .none
        table.backgroundColor = MonogroveColors.surface
        table.setAccessibilityLabel("Projects to update")
        table.setAccessibilityHelp(
            """
            Use arrow keys to move, Space to toggle, \
            Shift with an arrow to extend selection, and Command-A to select \
            all outdated projects.
            """
        )

        let column = NSTableColumn(identifier: .init("UsageProject"))
        column.resizingMask = .autoresizingMask
        table.addTableColumn(column)
        table.delegate = context.coordinator
        table.dataSource = context.coordinator
        table.onToggle = { [weak coordinator = context.coordinator] index in
            coordinator?.toggle(index: index)
        }
        table.onExtend = { [weak coordinator = context.coordinator] destination in
            coordinator?.extend(to: destination)
        }
        table.onMove = { [weak coordinator = context.coordinator] destination in
            coordinator?.move(to: destination)
        }
        table.onSelectAllEligible = { [weak coordinator = context.coordinator] in
            coordinator?.selectAllEligible()
        }

        let scroll = NSScrollView()
        scroll.documentView = table
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.drawsBackground = false
        scroll.backgroundColor = MonogroveColors.surface
        // Left on, AppKit replaces the insets below with its own (zero here),
        // and the first row touches the toolbar's divider.
        scroll.automaticallyAdjustsContentInsets = false
        scroll.contentInsets = NSEdgeInsets(
            top: MonogroveMetrics.Layout.listInset,
            left: 0,
            bottom: MonogroveMetrics.Layout.listInset,
            right: 0
        )
        context.coordinator.table = table
        table.logicalItemCount = rows.count
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        context.coordinator.parent = self
        context.coordinator.refresh(rows: rows, selection: selection)
    }

    @MainActor
    final class Coordinator: NSObject, NSTableViewDataSource, NSTableViewDelegate {
        var parent: UsageProjectTable
        weak var table: UsageKeyboardTableView?

        private var renderedRows: [PackageProjectUsage] = []
        private var renderedSelection: Set<String> = []
        private var currentIndex = 0

        init(parent: UsageProjectTable) {
            self.parent = parent
        }

        private var columns: Int { table?.columns ?? 2 }

        func refresh(rows: [PackageProjectUsage], selection: Set<String>) {
            guard let table else { return }
            table.logicalItemCount = rows.count
            if renderedRows != rows {
                renderedRows = rows
                renderedSelection = selection
                currentIndex = min(currentIndex, max(rows.count - 1, 0))
                table.currentIndex = currentIndex
                table.reloadData()
                return
            }
            guard renderedSelection != selection else { return }
            let changedProjects = renderedSelection.symmetricDifference(selection)
            renderedSelection = selection
            let changedRows = IndexSet(rows.indices.compactMap {
                changedProjects.contains(rows[$0].projectName) ? $0 / columns : nil
            })
            guard !changedRows.isEmpty else { return }
            table.reloadData(
                forRowIndexes: changedRows,
                columnIndexes: IndexSet(integer: 0)
            )
        }

        func numberOfRows(in tableView: NSTableView) -> Int {
            (parent.rows.count + columns - 1) / columns
        }

        func tableView(
            _ tableView: NSTableView,
            viewFor tableColumn: NSTableColumn?,
            row: Int
        ) -> NSView? {
            let firstIndex = row * columns
            guard parent.rows.indices.contains(firstIndex) else { return nil }
            let identifier = NSUserInterfaceItemIdentifier("UsageProjectPairCell")
            let cell = (
                tableView.makeView(
                    withIdentifier: identifier,
                    owner: nil
                ) as? UsageProjectPairCell
            ) ?? UsageProjectPairCell(identifier: identifier)
            guard let firstItem = item(at: firstIndex) else { return nil }
            cell.configure(
                first: firstItem,
                second: columns == 2 ? item(at: firstIndex + 1) : nil,
                columns: columns
            )
            return cell
        }

        func toggle(index: Int) {
            guard parent.rows.indices.contains(index),
                  parent.rows[index].isEligible else {
                return
            }
            let project = parent.rows[index].projectName
            if parent.selection.contains(project) {
                parent.selection.remove(project)
            } else {
                parent.selection.insert(project)
            }
            parent.anchor = index
            move(to: index)
        }

        func extend(to destination: Int) {
            guard parent.rows.indices.contains(destination) else { return }
            let start = parent.anchor ?? currentIndex
            guard parent.rows.indices.contains(start) else { return }
            let range = min(start, destination)...max(start, destination)
            for index in range where parent.rows[index].isEligible {
                parent.selection.insert(parent.rows[index].projectName)
            }
            parent.anchor = start
            move(to: destination)
        }

        func move(to destination: Int) {
            guard parent.rows.indices.contains(destination), let table else { return }
            let previous = currentIndex
            currentIndex = destination
            table.currentIndex = destination
            table.reloadData(
                forRowIndexes: IndexSet([previous / columns, destination / columns]),
                columnIndexes: IndexSet(integer: 0)
            )
            table.scrollRowToVisible(destination / columns)
        }

        func selectAllEligible() {
            parent.selection = Set(
                parent.rows.filter(\.isEligible).map(\.projectName)
            )
            parent.anchor = nil
            table?.reloadData()
        }

        private func item(at index: Int) -> UsageProjectPairCell.Item? {
            guard parent.rows.indices.contains(index) else { return nil }
            let usage = parent.rows[index]
            return UsageProjectPairCell.Item(
                usage: usage,
                checked: parent.selection.contains(usage.projectName),
                keyboardFocused: currentIndex == index,
                action: { [weak self] in self?.toggle(index: index) }
            )
        }
    }
}

@MainActor
final class UsageKeyboardTableView: NSTableView {
    var onToggle: ((Int) -> Void)?
    var onExtend: ((Int) -> Void)?
    var onMove: ((Int) -> Void)?
    var onSelectAllEligible: (() -> Void)?
    var logicalItemCount = 0
    var currentIndex = 0
    /// Logical targets per row: two when both columns get their minimum width.
    private(set) var columns = 2

    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        let metrics = MonogroveMetrics.Targets.self
        let pairWidth = 2 * (MonogroveMetrics.Layout.edge + metrics.minimumColumnWidth) + metrics.columnGap
        let fitting = newSize.width >= pairWidth ? 2 : 1
        guard fitting != columns else { return }
        // Reflow around the same project: the one at the top of the view, or
        // the keyboard cursor while the grid has focus.
        let visible = rows(in: visibleRect)
        let topIndex = visible.length > 0 ? visible.location * columns : 0
        columns = fitting
        reloadData()
        if window?.firstResponder === self {
            scrollRowToVisible(currentIndex / columns)
        } else {
            // The top of the list sits above row 0, inside the scroll inset.
            let y = topIndex == 0
                ? -(enclosingScrollView?.contentInsets.top ?? 0)
                : rect(ofRow: topIndex / columns).minY
            scroll(NSPoint(x: 0, y: y))
        }
    }

    override func keyDown(with event: NSEvent) {
        if event.modifierFlags.contains(.command),
           event.charactersIgnoringModifiers?.lowercased() == "a" {
            onSelectAllEligible?()
            return
        }
        if event.keyCode == 49 {
            onToggle?(currentIndex)
            return
        }
        let delta: Int? = switch event.keyCode {
        case 123: -1
        case 124: 1
        case 125: columns
        case 126: -columns
        default: nil
        }
        if let delta {
            let destination = min(
                max(currentIndex + delta, 0),
                max(logicalItemCount - 1, 0)
            )
            if event.modifierFlags.contains(.shift) {
                onExtend?(destination)
            } else {
                onMove?(destination)
            }
            return
        }
        super.keyDown(with: event)
    }
}
