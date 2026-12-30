import Darwin
import Foundation

let mode = ProcessInfo.processInfo.environment["ADVERSARIAL_MODE"] ?? "basic"
let expectedRequests = Int(ProcessInfo.processInfo.environment["EXPECTED_REQUESTS"] ?? "1") ?? 1
let stdout = FileHandle.standardOutput
let stderr = FileHandle.standardError
var buffered: [[String: Any]] = []
let gracefulMarker = ProcessInfo.processInfo.environment["GRACEFUL_EXIT_MARKER"]

func frame(for request: [String: Any]) -> [String: Any]? {
    guard let id = request["id"] as? String,
          let method = request["method"] as? String else { return nil }
    if method == "cancel" {
        return ["id": id, "result": [:]]
    }
    return ["id": id, "result": ["value": method]]
}

func encoded(_ frame: [String: Any]) -> Data {
    var data = try! JSONSerialization.data(withJSONObject: frame)
    data.append(0x0A)
    return data
}

func write(_ data: Data) {
    try? stdout.write(contentsOf: data)
}

func writeStderr(_ data: Data) {
    try? stderr.write(contentsOf: data)
}

func makeLargeSnapshotResult() -> Data {
    let summary = String(repeating: "x", count: 10_100_000)
    let snapshot: [String: Any] = [
        "rootDir": "/tmp/performance-fixture",
        "stats": [
            "totalProjects": 827,
            "totalDependencies": 12_500,
            "uniqueDependencies": 2_500,
            "currentCount": 0,
            "patchCount": 0,
            "minorCount": 0,
            "majorCount": 1,
            "criticalCount": 0,
            "scanTimeMs": 100
        ],
        "packages": [[
            "name": "large-package",
            "latestVersion": "2.0.0",
            "projectCount": 827,
            "isInternal": false,
            "worstSeverity": "major",
            "versionSpread": [[
                "version": "1.0.0",
                "source": "lockfile",
                "projects": ["fixture"],
                "severity": "major"
            ]],
            "advisories": [[
                "id": "GHSA-PERFORMANCE",
                "summary": summary,
                "severity": "HIGH",
                "url": "https://example.com/GHSA-PERFORMANCE"
            ]]
        ]],
        "projects": [],
        "availableProjects": [],
        "repositories": [],
        "starredPackages": [],
        "projectFilter": [],
        "registryErrors": 0,
        "advisoryErrors": 0
    ]
    return try! JSONSerialization.data(withJSONObject: snapshot)
}

let largeSnapshotResult = mode == "large-snapshot" ? makeLargeSnapshotResult() : Data()

func largeSnapshotResponse(for request: [String: Any]) -> Data {
    let id = request["id"] as! String
    var data = Data("{\"id\":\"\(id)\",\"result\":".utf8)
    data.reserveCapacity(largeSnapshotResult.count + 64)
    data.append(largeSnapshotResult)
    data.append(Data("}\n".utf8))
    return data
}

func progressBurstResponse(for request: [String: Any]) -> Data {
    let id = request["id"] as! String
    var data = Data()
    data.reserveCapacity(2_500_000)
    for done in 1...20_000 {
        data.append(encoded([
            "event": "loadProgress",
            "requestId": id,
            "payload": ["done": done, "total": 20_000]
        ]))
    }
    data.append(encoded(["id": id, "result": ["value": "complete"]]))
    return data
}

func uiTarget(project: String, success: Bool? = nil) -> [String: Any] {
    var target: [String: Any] = [
        "package": "react",
        "project": project,
        "path": "/tmp/ui-workflow/\(project)",
        "packageManager": "pnpm",
        "kind": "dependency",
        "oldVersion": "18.3.1",
        "newVersion": "19.1.0",
        "severity": "major",
        "command": "pnpm add react@19.1.0"
    ]
    if let success {
        target["success"] = success
        target["mutationApplied"] = success
        target["output"] = "synthetic package manager completed"
    }
    return target
}

func uiRepositories(skipped: Bool = false) -> [[String: Any]] {
    ["alpha", "beta"].map { project in
        let update: [String: Any] = [
            "package": "react",
            "severity": "major",
            "versions": [["from": "18.3.1", "to": "19.1.0"]],
            "projects": [project]
        ]
        return [
            "name": project,
            "path": "/tmp/ui-workflow/\(project)",
            "inGit": true,
            "projects": [project],
            "updates": skipped ? [] : [update],
            "skipped": skipped ? [update] : []
        ]
    }
}

func uiSnapshot() -> [String: Any] {
    let projects: [[String: Any]] = ["alpha", "beta"].map { project in
        [
            "name": project,
            "path": "/tmp/ui-workflow/\(project)",
            "packageManager": "pnpm",
            "dependencyCount": 1,
            "outdatedCount": 1
        ]
    }
    let listings: [[String: Any]] = ["alpha", "beta"].map { project in
        [
            "name": project,
            "path": "/tmp/ui-workflow/\(project)",
            "packageManager": "pnpm",
            "isMonorepoRoot": false,
            "group": "Fixture"
        ]
    }
    return [
        "rootDir": "/tmp/ui-workflow",
        "stats": [
            "totalProjects": 2,
            "totalDependencies": 2,
            "uniqueDependencies": 1,
            "currentCount": 0,
            "patchCount": 0,
            "minorCount": 0,
            "majorCount": 1,
            "criticalCount": 0,
            "scanTimeMs": 1
        ],
        "packages": [[
            "name": "react",
            "latestVersion": "19.1.0",
            "projectCount": 2,
            "isInternal": false,
            "isCatalog": false,
            "worstSeverity": "major",
            "versionSpread": [[
                "version": "18.3.1",
                "source": "manifest",
                "projects": ["alpha", "beta"],
                "severity": "major"
            ]]
        ]],
        "projects": projects,
        "availableProjects": listings,
        "repositories": uiRepositories(),
        "starredPackages": [],
        "projectFilter": [],
        "registryErrors": 0,
        "advisoryErrors": 0
    ]
}

func uiWorkflowResponse(for request: [String: Any]) -> Data {
    let id = request["id"] as! String
    let method = request["method"] as! String
    let params = request["params"] as? [String: Any] ?? [:]
    let requested = params["projects"] as? [String] ?? []
    let result: Any
    switch method {
    case "bootstrap":
        result = [
            "protocolVersion": 1,
            "rootDir": "/tmp/ui-workflow",
            "needsSetup": false,
            "suggestedRoots": [],
            "helperVersion": "ui-workflow",
            "installedViaHomebrew": false
        ]
    case "load":
        return encoded([
            "event": "loadProgress",
            "requestId": id,
            "payload": ["done": 2, "total": 2]
        ]) + encoded(["id": id, "result": uiSnapshot()])
    case "deferRelease":
        result = ["repositories": uiRepositories(skipped: params["deferred"] as? Bool == true)]
    case "dryRunUpdate":
        let missing = ProcessInfo.processInfo.environment["UI_MISSING_MANAGER"]
        let targets = requested.map { project in
            uiTarget(project: project).merging(project == missing ? ["missingPackageManager": "yarn"] : [:]) { $1 }
        }
        result = [
            "planId": "ui-reviewed-plan",
            "package": "react",
            "strategy": "latest",
            "selection": requested,
            "count": targets.count,
            "projects": targets
        ]
    case "runUpdate":
        let completed = [uiTarget(project: "alpha", success: true), uiTarget(project: "beta", success: true)]
        if let marker = ProcessInfo.processInfo.environment["UI_MUTATION_MARKER"] {
            try? Data("executed\n".utf8).write(
                to: URL(fileURLWithPath: marker),
                options: .atomic
            )
        }
        return encoded([
            "event": "updateProgress",
            "requestId": id,
            "payload": [
                "package": "react",
                "done": 2,
                "total": 2,
                "finished": completed[1]
            ]
        ]) + encoded([
            "id": id,
            "result": [
                "package": "react",
                "count": 2,
                "updated": 2,
                "projects": completed
            ]
        ])
    case "checkForUpdate":
        result = NSNull()
    case "installCLI":
        result = ["destination": "/opt/homebrew/bin/monogrove"]
    case "setRoot":
        result = ["rootDir": "/tmp/ui-workflow"]
    case "cancel":
        result = ["cancelled": true]
    default:
        result = [:]
    }
    return encoded(["id": id, "result": result])
}

/// Writes the chosen packages back as the prompt, and fails for one called "broken".
func promptResponse(for request: [String: Any]) -> Data {
    let id = request["id"] as! String
    let params = request["params"] as? [String: Any]
    let packages = params?["packages"] as? [String] ?? []
    if packages.contains("broken") {
        return encoded(["id": id, "error": ["code": "desktop/failed", "message": "Couldn't read the last scan."]])
    }
    usleep(20_000)
    return encoded(["id": id, "result": [
        "packages": [], "projects": [], "title": "", "folders": [], "heading": "", "instructions": [], "suggestions": [], "endingHeading": "", "ending": "",
        "text": packages.joined(separator: " ")
    ]])
}

while let line = readLine() {
    guard let data = line.data(using: .utf8),
          let request = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let response = frame(for: request) else {
        continue
    }

    switch mode {
    case "fragmented":
        let data = encoded(response)
        let split = max(1, data.count / 2)
        write(data.prefix(split))
        usleep(5_000)
        write(data.suffix(from: split))
    case "coalesced":
        var data = encoded(response)
        let event: [String: Any] = [
            "event": "loadProgress",
            "requestId": request["id"] as! String,
            "payload": ["done": 1, "total": 1]
        ]
        data.append(encoded(event))
        write(data)
    case "reverse":
        buffered.append(response)
        if buffered.count == expectedRequests {
            write(buffered.reversed().reduce(into: Data()) { $0.append(encoded($1)) })
            buffered.removeAll()
        }
    case "malformed":
        write(Data("{not-json}\n".utf8))
    case "large-snapshot":
        write(largeSnapshotResponse(for: request))
    case "progress-burst":
        write(progressBurstResponse(for: request))
    case "prompt":
        write(promptResponse(for: request))
    case "failing":
        write(encoded(["id": request["id"] as! String, "error": ["code": "desktop/failed", "message": "Couldn't save that."]]))
    case "ui-workflow":
        write(uiWorkflowResponse(for: request))
    case "oversized":
        let id = request["id"] as! String
        var data = Data("{\"id\":\"\(id)\",\"result\":{\"value\":\"".utf8)
        data.append(Data(repeating: 0x61, count: 2_048))
        data.append(Data("\"}}\n".utf8))
        write(data)
    case "midframe":
        write(Data("{\"id\":\"partial".utf8))
        exit(0)
    case "exit-without-frame":
        exit(7)
    case "delayed":
        usleep(250_000)
        write(encoded(response))
    case "heavy-stderr-delayed":
        let chunk = Data(repeating: 0x78, count: 16 * 1_024)
        for _ in 0..<256 {
            writeStderr(chunk)
        }
        usleep(100_000)
        write(encoded(response))
    default:
        write(encoded(response))
    }
}

if let gracefulMarker {
    usleep(200_000)
    try? Data("graceful\n".utf8).write(to: URL(fileURLWithPath: gracefulMarker), options: .atomic)
}
