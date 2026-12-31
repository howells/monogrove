import Foundation
import Observation

/// What the Projects tab has open.
@MainActor
@Observable
final class ProjectsState {
    /// Nil follows the data: the starred projects once there are any.
    var chosenScope: ProjectScope?
    var search = ""
    private(set) var sort = ProjectSort.lastCommit
    private(set) var descending = true
    private(set) var selectedPath: String?
    /// The packages ticked in the open project.
    var ticked: Set<String> = []
    /// The groups closed in the list.
    private(set) var collapsed: Set<ProjectGroup> = []
    /// The groups projects were in before the latest scan, by folder. They stay there for
    /// a moment, so you see what changed in a row before it moves.
    private(set) var held: [String: ProjectGroup] = [:]
    @ObservationIgnored private var letGo: Task<Void, Never>?
    /// The row at the top of the list, so the tab keeps its place.
    var scrolledTo: String?

    func sort(by column: ProjectSort) {
        if sort == column {
            descending.toggle()
        } else {
            sort = column
            descending = true
        }
    }

    func hold(_ snapshot: Snapshot) {
        let starred = Set(snapshot.starredPackages)
        held = Dictionary(uniqueKeysWithValues: snapshot.repositories.map { ($0.path, ProjectRow($0, starredPackages: starred).group) })
        letGo?.cancel()
        letGo = Task {
            try? await Task.sleep(for: .seconds(0.4))
            if !Task.isCancelled { held = [:] }
        }
    }

    func open(_ repository: Repository, starredPackages: [String]) {
        selectedPath = repository.path
        ticked = RepositoryGroups(repository, starredPackages: starredPackages).suggested
    }

    var isSearching: Bool { !search.trimmingCharacters(in: .whitespaces).isEmpty }

    /// A search looks inside every group.
    func isOpen(_ group: ProjectGroup) -> Bool { isSearching || !collapsed.contains(group) }

    func toggle(_ group: ProjectGroup) {
        collapsed.formSymmetricDifference([group])
        // Otherwise closing a long group leaves the list somewhere further down.
        scrolledTo = group.title
    }

    func close() {
        selectedPath = nil
        ticked = []
    }

    func toggle(_ packages: [String]) {
        if ticked.isSuperset(of: packages) { ticked.subtract(packages) } else { ticked.formUnion(packages) }
    }
}
