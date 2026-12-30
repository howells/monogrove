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

    func open(_ repository: Repository, starredPackages: [String]) {
        selectedPath = repository.path
        ticked = RepositoryGroups(repository, starredPackages: starredPackages).suggested
    }

    func close() {
        selectedPath = nil
        ticked = []
    }

    func toggle(_ packages: [String]) {
        if ticked.isSuperset(of: packages) { ticked.subtract(packages) } else { ticked.formUnion(packages) }
    }
}
