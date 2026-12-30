package desktopprotocol

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/howells/monogrove/internal/appcast"
	"github.com/howells/monogrove/internal/desktop"
)

func TestCheckedInRequestContractCorpus(t *testing.T) {
	requests := []wireRequest{
		{ID: "00000000-0000-0000-0000-000000000001", Method: MethodBootstrap, Params: mustRaw(t, EmptyParams{})},
		{ID: "00000000-0000-0000-0000-000000000002", Method: MethodSetRoot, Params: mustRaw(t, SetRootParams{RootDir: "/Users/example/Sites"})},
		{ID: "00000000-0000-0000-0000-000000000003", Method: MethodLoad, Params: mustRaw(t, LoadParams{ProjectFilter: []string{"alpha", "mono/apps/web"}})},
		{ID: "00000000-0000-0000-0000-000000000004", Method: MethodDryRunUpdate, Params: mustRaw(t, UpdateParams{Package: "react", Projects: []string{"alpha"}, Strategy: "latest"})},
		{ID: "00000000-0000-0000-0000-000000000005", Method: MethodDryRunProjectAll, Params: mustRaw(t, ProjectUpdateParams{Projects: []string{"alpha"}, Strategy: "nextMajor"})},
		{ID: "00000000-0000-0000-0000-000000000006", Method: MethodRunUpdate, Params: mustRaw(t, UpdateParams{PlanID: "plan-123", Package: "react", Projects: []string{"alpha"}, Strategy: "latest"})},
		{ID: "00000000-0000-0000-0000-000000000007", Method: MethodRunProjectAll, Params: mustRaw(t, ProjectUpdateParams{PlanID: "plan-456", Projects: []string{"alpha"}, Strategy: "currentRange"})},
		{ID: "00000000-0000-0000-0000-000000000008", Method: MethodCheckForUpdate, Params: mustRaw(t, CheckForUpdateParams{CurrentVersion: "0.3.0", CurrentOS: "26.0"})},
		{ID: "00000000-0000-0000-0000-000000000009", Method: MethodInstallCLI, Params: mustRaw(t, EmptyParams{})},
		{ID: "00000000-0000-0000-0000-000000000010", Method: MethodCancel, Params: mustRaw(t, CancelParams{RequestID: "00000000-0000-0000-0000-000000000003"})},
		{ID: "00000000-0000-0000-0000-000000000011", Method: MethodDryRunUpdate, Params: mustRaw(t, UpdateParams{Package: "react", Version: "19.0.0", Projects: []string{"alpha"}, Strategy: "security"})},
		{ID: "00000000-0000-0000-0000-000000000012", Method: MethodWritePrompt, Params: mustRaw(t, WritePromptParams{Task: "update", Strategy: "latest", Packages: []string{"react"}, Projects: []string{"/Users/example/Sites/alpha", "/Users/example/Sites/beta"}, ExceptProjects: []string{"/Users/example/Sites/beta"}, Instructions: map[string]bool{"commit": true}, OwnInstructions: []string{"Keep the summary short."}})},
		{ID: "00000000-0000-0000-0000-000000000013", Method: MethodStarPackage, Params: mustRaw(t, StarPackageParams{Package: "react", Starred: true})},
		{ID: "00000000-0000-0000-0000-000000000014", Method: MethodMarkProject, Params: mustRaw(t, MarkProjectParams{Path: "/Users/example/Sites/alpha", Mark: "starred"})},
	}
	assertCorpus(t, "requests.ndjson", requests)
}

func TestCheckedInResponseContractCorpus(t *testing.T) {
	target := desktop.UpdateTarget{
		Package: "react", Project: "alpha", Path: "/Users/example/Sites/alpha",
		PackageManager: "npm", Kind: "production", OldVersion: "18.3.1",
		NewVersion: "19.1.0", Severity: "major", Command: "npm install react@19.1.0",
	}
	plan := desktop.UpdatePlan{
		PlanID: "plan-123", Package: "react", Strategy: desktop.StrategyLatest,
		Count: 1, Projects: []desktop.UpdateTarget{target},
	}
	snapshot := desktop.Snapshot{
		RootDir: "/Users/example/Sites",
		Stats: desktop.Stats{
			TotalProjects: 1, TotalDeps: 1, UniqueDeps: 1, MajorCount: 1, ScanTimeMs: 12,
		},
		Packages: []desktop.PackageSpread{}, Projects: []desktop.Project{{
			Name: "alpha", Path: "/Users/example/Sites/alpha", PackageManager: "npm",
			DependencyCount: 1, OutdatedCount: 1,
		}},
		AvailableProjects: []desktop.ProjectListing{{
			Name: "alpha", Path: "/Users/example/Sites/alpha", PackageManager: "npm",
		}},
		Repositories: []desktop.Repository{{
			Name: "alpha", Path: "/Users/example/Sites/alpha", Mark: "starred", InGit: true, LastCommit: 1785412800,
			Projects: []string{"alpha"},
			Updates: []desktop.RepositoryUpdate{{
				Package: "minimist", Severity: "CRITICAL", Versions: []desktop.VersionChange{{From: "1.2.5", To: "1.2.6"}},
				Projects: []string{"alpha"}, Summary: "Prototype pollution", InstalledBy: "mkdirp",
			}},
			LatestUnknown: 1, SecurityGaps: []string{"No lockfile"},
		}},
		StarredPackages: []string{"react"},
		ProjectFilter:   []string{}, RegistryErrorList: []desktop.RegistryError{},
		AdvisoryErrorList: []desktop.RegistryError{},
	}
	responses := []Envelope{
		{
			ID: "00000000-0000-0000-0000-000000000001",
			Result: mustRaw(t, BootstrapResult{
				ProtocolVersion: 1, RootDir: "/Users/example/Sites", NeedsSetup: false,
				SuggestedRoots: []string{"/Users/example/Sites"}, HelperVersion: "0.3.0",
				InstalledViaHomebrew: false,
			}),
		},
		{ID: "00000000-0000-0000-0000-000000000002", Result: mustRaw(t, SetRootResult{RootDir: "/Users/example/Sites"})},
		{ID: "00000000-0000-0000-0000-000000000003", Result: mustRaw(t, snapshot)},
		{ID: "00000000-0000-0000-0000-000000000004", Result: mustRaw(t, plan)},
		{ID: "00000000-0000-0000-0000-000000000005", Result: mustRaw(t, plan)},
		{ID: "00000000-0000-0000-0000-000000000006", Result: mustRaw(t, desktop.UpdateRun{
			Package: "react", Count: 1, Updated: 1,
			Projects: []desktop.UpdateTarget{target},
		})},
		{ID: "00000000-0000-0000-0000-000000000007", Result: mustRaw(t, desktop.UpdateRun{
			Package: "react", Count: 1, Updated: 1,
			Projects: []desktop.UpdateTarget{target},
		})},
		{ID: "00000000-0000-0000-0000-000000000008", Result: mustRaw(t, appcast.UpdateInfo{
			Version: "0.3.1", ReleaseNotesHTML: "<p>Native update</p>",
			DownloadURL:       "https://monogrove.com/releases/Monogrove-0.3.1.dmg",
			DownloadSizeBytes: 1234,
			PublishedAt:       time.Date(2026, time.July, 30, 12, 0, 0, 0, time.UTC),
			MinimumOSVersion:  "26.0",
		})},
		{ID: "00000000-0000-0000-0000-000000000009", Result: mustRaw(t, InstallCLIResult{Destination: "/opt/homebrew/bin/monogrove"})},
		{ID: "00000000-0000-0000-0000-000000000010", Result: mustRaw(t, CancelResult{Cancelled: true})},
		{ID: "00000000-0000-0000-0000-000000000011", Error: &RPCError{Code: CodeStalePlan, Message: "The update plan must be reviewed again."}},
		{ID: "00000000-0000-0000-0000-000000000012", Result: mustRaw(t, desktop.Prompt{
			Packages: []desktop.PromptPackage{{Name: "react", Severity: "major", Projects: 1}},
			Projects: []desktop.PromptProject{{Name: "alpha", Path: "/Users/example/Sites/alpha"}},
			Title:    "Update react to 19.1.0 in alpha",
			Folders: []desktop.PromptFolder{{
				Name: "alpha", Path: "/Users/example/Sites/alpha", Folder: "~/Sites/alpha",
				Changes: []desktop.PromptChange{{Package: "react", From: "18.3.1", To: "19.1.0", Note: "in apps/web"}},
			}},
			Heading:       "What to do",
			Instructions:  []desktop.PromptInstruction{{ID: "leave", Text: "Leave the changes uncommitted."}, {ID: "own:Be brief.", Text: "Be brief.", IsOwn: true}},
			Suggestions:   []desktop.PromptInstruction{{ID: "commit", Text: "Commit each update. Don't push.", Replaces: "leave"}},
			EndingHeading: "When you finish",
			Ending:        "List what changed, what failed and what you skipped, with the reason.",
			Text:          "# Update react to 19.1.0 in alpha\n",
		})},
		{ID: "00000000-0000-0000-0000-000000000013", Result: mustRaw(t, EmptyParams{})},
		{ID: "00000000-0000-0000-0000-000000000014", Result: mustRaw(t, EmptyParams{})},
	}
	assertCorpus(t, "responses.ndjson", responses)
}

func TestCheckedInEventContractCorpus(t *testing.T) {
	target := desktop.UpdateTarget{
		Package: "react", Project: "alpha", Path: "/Users/example/Sites/alpha",
		PackageManager: "npm", Kind: "production", OldVersion: "18.3.1",
		NewVersion: "19.1.0", Severity: "major", Command: "npm install react@19.1.0",
	}
	events := []Envelope{
		{Event: EventLoadProgress, RequestID: "00000000-0000-0000-0000-000000000003", Payload: mustRaw(t, desktop.LoadProgress{Done: 10, Total: 100})},
		{Event: EventUpdateProgress, RequestID: "00000000-0000-0000-0000-000000000006", Payload: mustRaw(t, desktop.UpdateProgress{
			Package: "react", Done: 1, Total: 2, Finished: &target,
		})},
	}
	assertCorpus(t, "events.ndjson", events)
}

func mustRaw(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertCorpus(t *testing.T, name string, values any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "contracts", "desktop-v1", name))
	if err != nil {
		t.Fatal(err)
	}
	var generated bytes.Buffer
	encoder := json.NewEncoder(&generated)
	slice := reflectValues(values)
	for _, value := range slice {
		if err := encoder.Encode(value); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(data, generated.Bytes()) {
		t.Fatalf("%s differs from Go structs\nwant:\n%s\ngot:\n%s", name, generated.Bytes(), data)
	}
}

func reflectValues(values any) []any {
	switch typed := values.(type) {
	case []wireRequest:
		out := make([]any, len(typed))
		for i := range typed {
			out[i] = typed[i]
		}
		return out
	case []Envelope:
		out := make([]any, len(typed))
		for i := range typed {
			out[i] = typed[i]
		}
		return out
	default:
		panic("unsupported contract corpus type")
	}
}
