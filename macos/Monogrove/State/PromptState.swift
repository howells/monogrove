import Foundation
import Observation

enum PromptTask: String, Codable, CaseIterable, Sendable {
    case update, investigate
}

/// What the Prompt tab has chosen. The helper turns it into the text, so the
/// versions in a prompt are the ones a dry run would install.
@MainActor
@Observable
final class PromptState {
    var task = PromptTask.update
    var strategy = UpdateStrategy.suggested {
        didSet { severityFilter = nil }
    }
    var packages: Set<String> = []
    /// Projects start chosen, so adding a package brings all of its own.
    var exceptProjects: Set<String> = []
    var packageSearch = ""
    var projectSearch = ""
    var severityFilter: String?

    /// Kept between launches, because they are how this person works.
    private(set) var exceptInstructions: Set<String>
    private(set) var addedInstructions: [String: [String]]

    private(set) var written: WrittenPrompt?
    private(set) var writtenFor: PromptRequest?
    var errorMessage: String?

    @ObservationIgnored private let defaults: UserDefaults

    init(defaults: UserDefaults) {
        self.defaults = defaults
        exceptInstructions = Set(defaults.stringArray(forKey: Self.exceptKey) ?? [])
        addedInstructions = defaults.dictionary(forKey: Self.addedKey) as? [String: [String]] ?? [:]
    }

    var request: PromptRequest {
        PromptRequest(
            task: task,
            strategy: strategy,
            packages: packages.sorted(),
            exceptProjects: exceptProjects.sorted(),
            exceptInstructions: exceptInstructions.sorted(),
            addedInstructions: addedInstructions[task.rawValue] ?? []
        )
    }

    var visiblePackages: [PromptPackage] {
        let query = packageSearch.trimmingCharacters(in: .whitespaces)
        return (written?.packages ?? []).filter {
            (severityFilter == nil || $0.severity == severityFilter)
                && (query.isEmpty || $0.name.localizedStandardContains(query))
        }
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
        written = nil
        writtenFor = nil
    }

    func toggle(package: String) { packages.formSymmetricDifference([package]) }
    func toggle(project: String) { exceptProjects.formSymmetricDifference([project]) }

    func toggle(instruction id: String) {
        exceptInstructions.formSymmetricDifference([id])
        defaults.set(exceptInstructions.sorted(), forKey: Self.exceptKey)
    }

    func addInstruction(_ text: String) {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        var added = addedInstructions[task.rawValue] ?? []
        guard !text.isEmpty, !added.contains(text) else { return }
        added.append(text)
        save(added)
    }

    func removeInstruction(_ text: String) {
        save((addedInstructions[task.rawValue] ?? []).filter { $0 != text })
    }

    private func save(_ added: [String]) {
        addedInstructions[task.rawValue] = added
        defaults.set(addedInstructions, forKey: Self.addedKey)
    }

    private static let exceptKey = "monogrove.prompt.except-instructions"
    private static let addedKey = "monogrove.prompt.added-instructions"
}
