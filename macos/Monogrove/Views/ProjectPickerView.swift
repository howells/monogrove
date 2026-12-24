import AppKit
import SwiftUI

struct ProjectPickerPopover: View {
    @Environment(\.dismiss) private var dismiss
    @FocusState private var searchFocused: Bool
    @State private var query = ""
    @State private var draftSelection: Set<String>
    @State private var treeFocusBridge = ProjectTreeFocusBridge()

    let projects: [ProjectListing]
    private let searchIndex: ProjectPickerSearchIndex
    @Binding var selection: Set<String>
    let commit: () -> Void

    init(
        projects: [ProjectListing],
        selection: Binding<Set<String>>,
        commit: @escaping () -> Void
    ) {
        self.projects = projects
        // Project metadata is immutable for the lifetime of the popover. Build
        // its folded search strings once here instead of lowercasing every
        // field in every row after each key press.
        searchIndex = ProjectPickerSearchIndex(projects: projects)
        _selection = selection
        _draftSelection = State(initialValue: selection.wrappedValue)
        self.commit = commit
    }

    private var filteredProjects: [ProjectListing] {
        searchIndex.filter(query: query)
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: MonogroveMetrics.Layout.iconGap) {
                MonogroveIcon(name: "LucideSearch", size: MonogroveMetrics.Layout.iconColumn)
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                TextField("Search projects", text: $query)
                    .font(.monogrove(size: 12))
                    .textFieldStyle(.plain)
                    .focused($searchFocused)
                    .onSubmit { commitAndDismiss() }
                    .onKeyPress(.downArrow) {
                        treeFocusBridge.moveSelection(by: 1)
                        return .handled
                    }
                    .onKeyPress(.upArrow) {
                        treeFocusBridge.moveSelection(by: -1)
                        return .handled
                    }
                    .onKeyPress(.leftArrow) {
                        treeFocusBridge.collapseSelection()
                        return .handled
                    }
                    .onKeyPress(.rightArrow) {
                        treeFocusBridge.expandSelection()
                        return .handled
                    }
                    .onKeyPress(.space) {
                        treeFocusBridge.toggleSelection() ? .handled : .ignored
                    }
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.bandHeight)
            Divider()
            ProjectOutlineView(
                projects: filteredProjects,
                selection: $draftSelection,
                commit: commitAndDismiss,
                cancel: { dismiss() },
                focusBridge: treeFocusBridge
            )
            .frame(width: 380, height: 380)
            Divider()
            HStack {
                Text("\(draftSelection.count) selected")
                    .font(.monogrove(size: 11))
                    .foregroundStyle(.secondary)
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                    .keyboardShortcut(.cancelAction)
                Button("Apply") { commitAndDismiss() }
                    .keyboardShortcut(.defaultAction)
            }
            .padding(.horizontal, MonogroveMetrics.Layout.edge)
            .frame(height: MonogroveMetrics.Layout.footerHeight)
        }
        .frame(width: 380)
        .onAppear { searchFocused = true }
    }

    private func commitAndDismiss() {
        selection = draftSelection
        commit()
        dismiss()
    }

}

@MainActor
private final class ProjectTreeFocusBridge {
    weak var outline: NSOutlineView?
    var toggleSelectedItem: (() -> Void)?

    func moveSelection(by delta: Int) {
        guard let outline, outline.numberOfRows > 0 else { return }
        let row: Int
        if outline.selectedRow < 0 {
            row = delta < 0 ? outline.numberOfRows - 1 : 0
        } else {
            row = min(max(outline.selectedRow + delta, 0), outline.numberOfRows - 1)
        }
        outline.selectRowIndexes(IndexSet(integer: row), byExtendingSelection: false)
        outline.scrollRowToVisible(row)
        NSAccessibility.post(element: outline, notification: .selectedRowsChanged)
    }

    func toggleSelection() -> Bool {
        guard outline?.selectedRow ?? -1 >= 0 else { return false }
        toggleSelectedItem?()
        return true
    }

    func expandSelection() {
        guard let outline, outline.selectedRow >= 0 else { return }
        let item = outline.item(atRow: outline.selectedRow)
        if outline.isExpandable(item) {
            outline.expandItem(item)
        }
    }

    func collapseSelection() {
        guard let outline, outline.selectedRow >= 0 else { return }
        let item = outline.item(atRow: outline.selectedRow)
        if outline.isItemExpanded(item) {
            outline.collapseItem(item)
        }
    }
}

/// AppKit bridge for the accessible hierarchical project control. A SwiftUI
/// `List` can display rows, but `NSOutlineView` supplies the native tree roles,
/// expansion state, keyboard navigation, and reusable cells required here.
private struct ProjectOutlineView: NSViewRepresentable {
    let projects: [ProjectListing]
    @Binding var selection: Set<String>
    let commit: () -> Void
    let cancel: () -> Void
    let focusBridge: ProjectTreeFocusBridge

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeNSView(context: Context) -> NSScrollView {
        let outline = KeyboardOutlineView()
        outline.headerView = nil
        outline.rowHeight = 36
        outline.indentationPerLevel = 16
        outline.style = .sourceList
        outline.allowsMultipleSelection = false
        outline.setAccessibilityLabel("Project tree")

        let column = NSTableColumn(identifier: .init("Project"))
        column.resizingMask = .autoresizingMask
        outline.addTableColumn(column)
        outline.outlineTableColumn = column
        outline.delegate = context.coordinator
        outline.dataSource = context.coordinator
        outline.onToggle = { [weak coordinator = context.coordinator] item in
            coordinator?.toggle(item)
        }
        outline.onCommit = commit
        outline.onCancel = cancel

        let scroll = NSScrollView()
        scroll.documentView = outline
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.drawsBackground = false
        context.coordinator.outline = outline
        focusBridge.outline = outline
        focusBridge.toggleSelectedItem = { [weak coordinator = context.coordinator] in
            guard let coordinator, let outline = coordinator.outline else { return }
            coordinator.toggle(outline.item(atRow: outline.selectedRow))
        }
        context.coordinator.rebuild()
        return scroll
    }

    func updateNSView(_ nsView: NSScrollView, context: Context) {
        context.coordinator.parent = self
        focusBridge.outline = context.coordinator.outline
        focusBridge.toggleSelectedItem = { [weak coordinator = context.coordinator] in
            guard let coordinator, let outline = coordinator.outline else { return }
            coordinator.toggle(outline.item(atRow: outline.selectedRow))
        }
        context.coordinator.rebuild()
    }

    @MainActor
    final class Coordinator: NSObject, NSOutlineViewDataSource, NSOutlineViewDelegate {
        var parent: ProjectOutlineView
        weak var outline: NSOutlineView?
        private var roots: [ProjectNode] = []
        private var renderedProjects: [ProjectListing]?

        init(parent: ProjectOutlineView) {
            self.parent = parent
        }

        func rebuild() {
            guard renderedProjects != parent.projects else { return }
            renderedProjects = parent.projects
            roots = ProjectTreeBuilder.build(from: parent.projects)
            outline?.reloadData()
            roots.forEach { outline?.expandItem($0) }
        }

        func outlineView(_ outlineView: NSOutlineView, numberOfChildrenOfItem item: Any?) -> Int {
            (item as? ProjectNode)?.children.count ?? roots.count
        }

        func outlineView(_ outlineView: NSOutlineView, child index: Int, ofItem item: Any?) -> Any {
            (item as? ProjectNode)?.children[index] ?? roots[index]
        }

        func outlineView(_ outlineView: NSOutlineView, isItemExpandable item: Any) -> Bool {
            guard let node = item as? ProjectNode else { return false }
            return !node.children.isEmpty
        }

        func outlineView(_ outlineView: NSOutlineView, viewFor tableColumn: NSTableColumn?, item: Any) -> NSView? {
            guard let node = item as? ProjectNode else { return nil }
            let identifier = NSUserInterfaceItemIdentifier("ProjectNode")
            let cell = (outlineView.makeView(withIdentifier: identifier, owner: nil) as? ProjectNodeCell)
                ?? ProjectNodeCell(identifier: identifier)
            cell.configure(
                node: node,
                state: state(for: node),
                isExpanded: node.children.isEmpty ? nil : outlineView.isItemExpanded(node)
            ) { [weak self] in
                self?.toggle(node)
            }
            return cell
        }

        func toggle(_ item: Any?) {
            guard let node = item as? ProjectNode else { return }
            let names = node.allProjectNames
            let allSelected = !names.isEmpty && names.allSatisfy(parent.selection.contains)
            if allSelected {
                parent.selection.subtract(names)
            } else {
                parent.selection.formUnion(names)
            }
            outline?.reloadItem(node, reloadChildren: true)
            // Every folder above shows whether all, some or none of it is chosen.
            var ancestor = outline?.parent(forItem: node)
            while let folder = ancestor {
                outline?.reloadItem(folder)
                ancestor = outline?.parent(forItem: folder)
            }
        }

        private func state(for node: ProjectNode) -> NSControl.StateValue {
            let names = node.allProjectNames
            guard !names.isEmpty else { return .off }
            let count = names.filter(parent.selection.contains).count
            if count == 0 { return .off }
            if count == names.count { return .on }
            return .mixed
        }
    }
}

/// Immutable search data for a single project-picker presentation.
///
/// This is deliberately separate from the view: it makes the performance
/// characteristic explicit and keeps the filtering logic easy to test. Think
/// of it like a memoized selector in a TypeScript app—the expensive, stable
/// normalization happens once, while each query performs allocation-free
/// lookups over those normalized values.
struct ProjectPickerSearchIndex {
    private struct Entry {
        let project: ProjectListing
        let searchableText: String
    }

    private let entries: [Entry]

    init(projects: [ProjectListing]) {
        entries = projects.map { project in
            Entry(
                project: project,
                searchableText: [project.name, project.path, project.group ?? ""]
                    .joined(separator: "\u{0}")
                    .lowercased()
            )
        }
    }

    func filter(query: String) -> [ProjectListing] {
        let value = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty else { return entries.map(\.project) }
        let foldedValue = value.lowercased()
        var matchingPaths = Set<String>()
        var matchingMonorepoRoots = Set<String>()
        for entry in entries where entry.searchableText.contains(foldedValue) {
            let project = entry.project
            matchingPaths.insert(project.path)
            if project.isMonorepoRoot == true {
                matchingMonorepoRoots.insert(project.path)
            } else if let monorepoRoot = project.monorepoRoot {
                matchingMonorepoRoots.insert(monorepoRoot)
            }
        }
        return entries.compactMap { entry in
            let project = entry.project
            let isVisible = matchingPaths.contains(project.path)
                || matchingMonorepoRoots.contains(project.path)
                || (project.monorepoRoot.map(matchingMonorepoRoots.contains) == true)
            return isVisible ? project : nil
        }
    }
}

@MainActor
enum ProjectTreeBuilder {
    static func build(from projects: [ProjectListing]) -> [ProjectNode] {
        let grouped = Dictionary(grouping: projects.filter {
            !($0.group?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        }) { $0.group! }
        let ungrouped = projects.filter {
            $0.group?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true
        }

        let folderNodes = grouped.map { group, listings in
            ProjectNode(
                id: "group:\(group)",
                title: group,
                projectName: nil,
                children: nodesWithinFolder(listings)
            )
        }
        return (folderNodes + nodesWithinFolder(ungrouped)).sorted(by: nodeSort)
    }

    private static func nodesWithinFolder(_ projects: [ProjectListing]) -> [ProjectNode] {
        let monorepoProjects = projects.filter {
            !($0.monorepoRoot?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        }
        let monorepoRootPaths = Set(monorepoProjects.compactMap(\.monorepoRoot))
        let projectsByPath = Dictionary(
            projects.map { ($0.path, $0) },
            uniquingKeysWith: { first, _ in first }
        )
        let standaloneProjects = projects.filter {
            ($0.monorepoRoot?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
                && !monorepoRootPaths.contains($0.path)
        }

        let monorepos = Dictionary(grouping: monorepoProjects) { $0.monorepoRoot! }
            .map { rootPath, listings in
                let rootListing = projectsByPath[rootPath]
                let title = rootListing?.name
                    ?? URL(fileURLWithPath: rootPath, isDirectory: true).lastPathComponent
                let workspaceNodes = listings
                    .filter { $0.isMonorepoRoot != true && $0.path != rootPath }
                    .map { listing in
                        ProjectNode(
                            id: "project:\(listing.path)",
                            title: workspaceDisplayName(listing.name, monorepoTitle: title),
                            projectName: listing.name,
                            children: []
                        )
                    }
                    .sorted(by: nodeSort)
                return ProjectNode(
                    id: "monorepo:\(rootPath)",
                    title: title,
                    projectName: rootListing?.name,
                    children: workspaceNodes
                )
            }

        let standalones = standaloneProjects.map { listing in
            ProjectNode(
                id: "project:\(listing.path)",
                title: listing.name,
                projectName: listing.name,
                children: []
            )
        }
        return (monorepos + standalones).sorted(by: nodeSort)
    }

    private static func workspaceDisplayName(_ name: String, monorepoTitle: String) -> String {
        let prefix = monorepoTitle + "/"
        return name.hasPrefix(prefix) ? String(name.dropFirst(prefix.count)) : name
    }

    private static func nodeSort(_ lhs: ProjectNode, _ rhs: ProjectNode) -> Bool {
        lhs.title.localizedStandardCompare(rhs.title) == .orderedAscending
    }
}

@MainActor
final class ProjectNode: NSObject {
    let id: String
    let title: String
    let projectName: String?
    let children: [ProjectNode]
    let allProjectNames: Set<String>

    init(id: String, title: String, projectName: String?, children: [ProjectNode]) {
        self.id = id
        self.title = title
        self.projectName = projectName
        self.children = children
        var names = Set(children.flatMap(\.allProjectNames))
        if let projectName {
            names.insert(projectName)
        }
        allProjectNames = names
    }
}

@MainActor
private final class KeyboardOutlineView: NSOutlineView {
    /// Puts the disclosure chevron on the same edge as the search icon above.
    override func frameOfOutlineCell(atRow row: Int) -> NSRect {
        super.frameOfOutlineCell(atRow: row).offsetBy(dx: 2, dy: 0)
    }

    var onToggle: ((Any?) -> Void)?
    var onCommit: (() -> Void)?
    var onCancel: (() -> Void)?

    override func keyDown(with event: NSEvent) {
        switch event.keyCode {
        case 49:
            onToggle?(item(atRow: selectedRow))
        case 36, 76:
            onCommit?()
        case 53:
            onCancel?()
        default:
            super.keyDown(with: event)
        }
    }
}

@MainActor
private final class ProjectNodeCell: NSTableCellView {
    private let checkbox = CheckboxButton()
    private let label = NSTextField(labelWithString: "")
    private var action: (() -> Void)?

    init(identifier: NSUserInterfaceItemIdentifier) {
        super.init(frame: .zero)
        self.identifier = identifier
        checkbox.target = self
        checkbox.action = #selector(toggle)
        label.font = .systemFont(ofSize: 13.5)
        for view in [checkbox, label] {
            view.translatesAutoresizingMaskIntoConstraints = false
            addSubview(view)
        }
        NSLayoutConstraint.activate([
            checkbox.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 10),
            checkbox.centerYAnchor.constraint(equalTo: centerYAnchor),
            checkbox.widthAnchor.constraint(equalToConstant: 24),
            checkbox.heightAnchor.constraint(equalToConstant: 24),
            label.leadingAnchor.constraint(equalTo: checkbox.trailingAnchor, constant: 5),
            label.centerYAnchor.constraint(equalTo: centerYAnchor),
            label.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -4)
        ])
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    func configure(
        node: ProjectNode,
        state: NSControl.StateValue,
        isExpanded: Bool?,
        action: @escaping () -> Void
    ) {
        label.stringValue = node.title
        label.font = node.projectName == nil
            ? .systemFont(ofSize: 13.5, weight: .semibold)
            : .systemFont(ofSize: 13.5)
        checkbox.allowsMixedState = !node.children.isEmpty
        checkbox.state = state
        checkbox.setAccessibilityLabel(node.title)
        let accessibilityValue: String = switch state {
        case .on: "checked"
        case .mixed: "mixed"
        default: "unchecked"
        }
        checkbox.setAccessibilityValue(accessibilityValue)
        checkbox.setAccessibilityHelp("Press Space to include or exclude this project group.")
        if let isExpanded {
            checkbox.setAccessibilityExpanded(isExpanded)
        }
        label.setAccessibilityElement(false)
        self.action = action
        setAccessibilityElement(false)
    }

    @objc private func toggle() {
        action?()
    }
}
