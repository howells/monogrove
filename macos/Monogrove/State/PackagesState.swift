import Foundation
import Observation

/// What the Packages tab has open.
@MainActor
@Observable
final class PackagesState {
    private(set) var selected: String?
    var filter = PackageFilter.behind
    var search = ""
    /// The titles of the groups that are closed.
    var collapsed: Set<String> = []
    /// Nil follows the package: the fix if it needs one, otherwise the latest.
    var chosenStrategy: UpdateStrategy?
    /// Every project that is behind starts ticked.
    var unticked: Set<String> = []

    func select(_ package: String?) {
        selected = package
        chosenStrategy = nil
        unticked = []
    }

    func toggle(_ projects: [String]) {
        if unticked.isDisjoint(with: projects) { unticked.formUnion(projects) } else { unticked.subtract(projects) }
    }
}
