import Foundation
import Observation

enum PromptTask: String, Codable, CaseIterable, Sendable {
    case update, investigate
}

/// Which packages the Prompt tab lists.
enum PromptFilter: CaseIterable {
    case all, security, starred
}

/// What the Prompt tab has chosen. The helper turns it into the text, so the
/// versions in a prompt are the ones a preview would install.
@MainActor
@Observable
final class PromptState {
    var task = PromptTask.update
    var strategy = UpdateStrategy.suggested
    var packages: Set<String> = []
    /// Projects are given by folder. They start chosen, so adding a package brings
    /// all of its own.
    var exceptProjects: Set<String> = []
    /// Projects a prompt was opened for, which can be outside the ones on show.
    var namedProjects: Set<String> = []
    var packageFilter = PromptFilter.all
    var packageSearch = ""
    var projectSearch = ""
    /// The titles of the package groups that are closed.
    var collapsed: Set<String> = []

    /// Kept between launches, because they are how this person works.
    private(set) var instructions: [String: Bool]
    private(set) var ownInstructions: [String: [String]]

    private(set) var written: WrittenPrompt?
    private(set) var writtenFor: PromptRequest?
    var errorMessage: String?

    @ObservationIgnored private let defaults: UserDefaults

    init(defaults: UserDefaults) {
        self.defaults = defaults
        instructions = defaults.dictionary(forKey: Self.instructionsKey) as? [String: Bool] ?? [:]
        ownInstructions = defaults.dictionary(forKey: Self.ownKey) as? [String: [String]] ?? [:]
    }

    func request(in projects: Set<String>) -> PromptRequest {
        PromptRequest(
            task: task,
            strategy: strategy,
            packages: packages.sorted(),
            projects: projects.sorted(),
            exceptProjects: exceptProjects.sorted(),
            instructions: instructions,
            ownInstructions: ownInstructions[task.rawValue] ?? []
        )
    }

    /// The packages on show, in groups. Up-to-date ones, which only an investigation
    /// lists, come last.
    func groups(starred: Set<String>) -> [PackageGroup<PromptPackage>] {
        let query = packageSearch.trimmingCharacters(in: .whitespaces)
        let shown = (written?.packages ?? []).filter { package in
            let isShown = switch packageFilter {
            case .all: true
            case .security: UpdateLevel(severity: package.severity).isVulnerability
            case .starred: starred.contains(package.name)
            }
            return isShown && (query.isEmpty || package.name.localizedStandardContains(query))
        }
        let current = shown.filter { $0.severity == "current" }
        return PackageGroup.groups(shown.filter { $0.severity != "current" }, starred: starred, name: \.name) { UpdateLevel(severity: $0.severity) }
            + (current.isEmpty ? [] : [PackageGroup(title: "Up to date", tone: nil, items: current)])
    }

    var visibleProjects: [PromptProject] {
        let query = projectSearch.trimmingCharacters(in: .whitespaces)
        return (written?.projects ?? []).filter { query.isEmpty || $0.name.localizedStandardContains(query) }
    }

    func receive(_ prompt: WrittenPrompt, for request: PromptRequest) {
        written = prompt
        writtenFor = request
        errorMessage = nil
    }

    /// A scan can change every version, so nothing written before it is copied.
    func invalidate() { writtenFor = nil }

    func forgetSelection() {
        packages = []
        exceptProjects = []
        namedProjects = []
        written = nil
        writtenFor = nil
    }

    func toggle(package: String) { packages.formSymmetricDifference([package]) }
    /// Ticks a whole group, or clears one that is already ticked.
    func toggle(group: [String]) {
        if packages.isSuperset(of: group) { packages.subtract(group) } else { packages.formUnion(group) }
    }

    /// Whether a group shows its packages. A search opens every group.
    func isOpen(_ group: String) -> Bool { isSearchingPackages || !collapsed.contains(group) }

    var isSearchingPackages: Bool { !packageSearch.trimmingCharacters(in: .whitespaces).isEmpty }

    func toggle(project folder: String) { exceptProjects.formSymmetricDifference([folder]) }

    /// Adds a standard instruction, or takes one out.
    func include(_ instruction: PromptInstruction, _ isIncluded: Bool) {
        if instruction.isOwn == true {
            save((ownInstructions[task.rawValue] ?? []).filter { $0 != instruction.text })
        } else {
            instructions[instruction.id] = isIncluded
            defaults.set(instructions, forKey: Self.instructionsKey)
        }
    }

    func addOwnInstruction(_ text: String) {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        var own = ownInstructions[task.rawValue] ?? []
        guard !text.isEmpty, !own.contains(text) else { return }
        own.append(text)
        save(own)
    }

    private func save(_ own: [String]) {
        ownInstructions[task.rawValue] = own
        defaults.set(ownInstructions, forKey: Self.ownKey)
    }

    private static let instructionsKey = "monogrove.prompt.instructions"
    private static let ownKey = "monogrove.prompt.own-instructions"
}
