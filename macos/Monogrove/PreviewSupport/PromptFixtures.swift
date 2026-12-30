import Foundation

extension PreviewFixtures {
    static let promptPackages: Set<String> = ["typescript", "commander", "@tailwindcss/postcss"]

    static let emptyPrompt = WrittenPrompt(
        packages: [
            .init(name: "typescript", severity: "major", projects: 7),
            .init(name: "express", severity: "minor", projects: 2),
            .init(name: "@tailwindcss/postcss", severity: "major", projects: 1),
            .init(name: "commander", severity: "major", projects: 1),
            .init(name: "dotenv", severity: "patch", projects: 1),
            .init(name: "eslint", severity: "minor", projects: 1),
            .init(name: "prettier", severity: "minor", projects: 1),
            .init(name: "tailwind-merge", severity: "patch", projects: 1),
            .init(name: "vitest", severity: "minor", projects: 1),
            .init(name: "zustand", severity: "minor", projects: 1)
        ],
        projects: ["bakery-orders", "bike-hire", "choir-rota", "market-stalls/apps/web", "market-stalls/packages/ui", "museum-map", "recipe-box", "ski-school", "tide-times"]
            .map { .init(name: $0, changes: 1) },
        title: "", scope: "", folders: [], instructions: [], ending: "", text: ""
    )

    /// What the helper writes for `promptPackages`.
    static let prompt: WrittenPrompt = {
        func typescript(_ from: String, in projects: [String], note: String? = nil) -> PromptChange {
            .init(package: "typescript", projects: projects, versions: "\(from) to 7.1.2", note: note)
        }
        let folders: [PromptFolder] = [
            .init(path: "~/Sites/bike-hire", changes: [typescript("6.0.3", in: ["bike-hire"])]),
            .init(path: "~/Sites/choir-rota", changes: [typescript("5.9.3", in: ["choir-rota"])]),
            .init(path: "~/Sites/market-stalls", changes: [
                typescript("6.0.3", in: ["market-stalls/apps/web", "market-stalls/packages/ui"], note: "in the pnpm catalog")
            ]),
            .init(path: "~/Sites/market-stalls/apps/web", changes: [
                .init(package: "@tailwindcss/postcss", projects: ["market-stalls/apps/web"], versions: "3.4.17 to 4.0.0", note: nil)
            ]),
            .init(path: "~/Sites/museum-map", changes: [typescript("6.0.2", in: ["museum-map"])]),
            .init(path: "~/Sites/tide-times", changes: [
                .init(package: "commander", projects: ["tide-times"], versions: "14.0.3 to 15.1.0", note: nil),
                typescript("6.0.3", in: ["tide-times"])
            ])
        ]
        return WrittenPrompt(
            packages: emptyPrompt.packages,
            projects: [
                .init(name: "bike-hire", changes: 1), .init(name: "choir-rota", changes: 1),
                .init(name: "market-stalls/apps/web", changes: 2), .init(name: "market-stalls/packages/ui", changes: 1),
                .init(name: "museum-map", changes: 1), .init(name: "tide-times", changes: 2)
            ],
            title: "Update 3 npm packages in 6 projects.",
            scope: "Change only these packages, to these versions, with each project's own package manager.",
            folders: folders,
            instructions: [
                .init(id: "clean", text: "Skip any project with uncommitted changes to package.json or the lockfile.", included: true),
                .init(id: "breaking", text: "Read the release notes for each major version and fix the code it breaks.", included: true),
                .init(id: "verify", text: "Run each project's type check, tests and build.", included: true),
                .init(id: "commit", text: "Commit each project separately.", included: false),
                .init(id: "push", text: "Don't push anything.", included: true),
                .init(id: "added:Use a new branch.", text: "Use a new branch.", included: true)
            ],
            ending: "Finish with a list of what changed, what failed and what you skipped.",
            text: "Update 3 npm packages in 6 projects."
        )
    }()
}
