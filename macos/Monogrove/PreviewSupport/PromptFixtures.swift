import Foundation

extension PreviewFixtures {
    /// What the helper writes for a request, from the sample projects.
    static func prompt(for request: PromptRequest, in snapshot: Snapshot) -> WrittenPrompt {
        let repositories = snapshot.repositories.filter { request.projects.contains($0.path) }.sorted { $0.name < $1.name }
        var packages: [String: (level: String, projects: Int)] = [:]
        for update in repositories.flatMap(\.updates) {
            packages[update.package] = (update.severity, (packages[update.package]?.projects ?? 0) + 1)
        }
        let using = repositories.filter { $0.updates.contains { request.packages.contains($0.package) } }
        let folders = using.filter { !request.exceptProjects.contains($0.path) }.map { repository in
            PromptFolder(
                name: repository.name, path: repository.path, folder: "~/Sites/\(repository.name)",
                changes: repository.updates.filter { request.packages.contains($0.package) }.map { update in
                    let folder = update.projects.first.flatMap(repository.folder).map { "in \($0)" }
                    return PromptChange(
                        package: update.package, from: update.versions.first?.from, to: update.versions.first?.to,
                        note: update.installedBy.map { "installed by \($0)" } ?? folder
                    )
                }
            )
        }
        let one = request.packages.count == 1 ? request.packages.first : nil
        let instructions = [
            ("clean", "\(folders.count == 1 ? "Stop" : "Skip it") if package.json or the lockfile has uncommitted changes."),
            ("only", one == nil ? "Update only these packages, one at a time, with the project's own package manager." : "Update only this package, with the project's own package manager."),
            ("indirect", request.packages.contains("form-data") ? "form-data comes with axios. Update axios, and override form-data if that isn't enough." : ""),
            ("breaking", one == nil ? "For each new major version, read the release notes and fix the code it breaks." : "If it's on 3.9.0, read the release notes for version 4 and fix the code it breaks."),
            ("verify", "Run the type check, tests and build. If one fails and you can't fix it, undo \(one == nil ? "that" : "the") update."),
            ("leave", "Leave the changes uncommitted.")
        ]
        return WrittenPrompt(
            packages: packages.map { .init(name: $0.key, severity: $0.value.level, projects: $0.value.projects) },
            projects: using.map { .init(name: $0.name, path: $0.path) },
            title: "Update \(one.map { "\($0) to 4.2.0" } ?? "\(request.packages.count) packages") in \(folders.count == 1 ? folders[0].name : "\(folders.count) projects")",
            folders: folders,
            heading: folders.count == 1 ? "What to do" : "In each project",
            instructions: folders.isEmpty ? [] : instructions.filter { !$0.1.isEmpty }.map { .init(id: $0.0, text: $0.1) },
            suggestions: [.init(id: "branch", text: "Use a new branch."), .init(id: "commit", text: "Commit each update. Don't push.", replaces: "leave")],
            endingHeading: "When you finish",
            ending: "List what changed, what failed and what you skipped, with the reason.",
            text: folders.isEmpty ? "" : "# Update"
        )
    }
}
