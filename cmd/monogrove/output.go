package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/howells/monogrove/internal/analyzer"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
)

type outputOptions struct {
	json   bool
	ndjson bool
	fields []string
	limit  int
}

func withNonTTYJSON(opts outputOptions) outputOptions {
	if opts.json || opts.ndjson {
		return opts
	}
	info, err := os.Stdout.Stat()
	if err != nil {
		return opts
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		opts.json = true
	}
	return opts
}

type cliErrorResponse struct {
	Error cliErrorBody `json:"error"`
}

type cliErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type scanResponse struct {
	RootDir       string            `json:"rootDir"`
	TotalProjects int               `json:"totalProjects"`
	TotalDeps     int               `json:"totalDependencies"`
	UniqueDeps    int               `json:"uniqueDependencies"`
	ScanTimeMs    int64             `json:"scanTimeMs"`
	Projects      []projectResponse `json:"projects"`
}

type projectResponse struct {
	Name            string `json:"name"`
	Path            string `json:"path,omitempty"`
	PackageManager  string `json:"packageManager"`
	DependencyCount int    `json:"dependencyCount"`
	OutdatedCount   int    `json:"outdatedCount,omitempty"`
}

type checkResponse struct {
	Project      projectResponse      `json:"project"`
	Health       map[string]int       `json:"health"`
	Dependencies []dependencyResponse `json:"dependencies"`
}

type dependencyResponse struct {
	RegistryCheck    scanner.Check `json:"registryCheck"`
	AdvisoryCheck    scanner.Check `json:"advisoryCheck"`
	Drift            string        `json:"drift"`
	SecuritySeverity string        `json:"securitySeverity,omitempty"`
	Advisories       []string      `json:"advisories,omitempty"`

	Name       string `json:"name"`
	Range      string `json:"range"`
	Current    string `json:"current"`
	Source     string `json:"source"`
	Latest     string `json:"latest,omitempty"`
	Kind       string `json:"kind"`
	Severity   string `json:"severity"`
	IsInternal bool   `json:"isInternal"`
}

type packageSpreadResponse struct {
	Checks        []analyzer.DependencyCheck `json:"checks,omitempty"`
	Name          string                     `json:"name"`
	LatestVersion string                     `json:"latestVersion,omitempty"`
	ProjectCount  int                        `json:"projectCount"`
	IsInternal    bool                       `json:"isInternal"`
	WorstSeverity string                     `json:"worstSeverity"`
	VersionSpread []versionUsageResponse     `json:"versionSpread,omitempty"`
}

type versionUsageResponse struct {
	Version  string   `json:"version"`
	Source   string   `json:"source"`
	Projects []string `json:"projects"`
	Severity string   `json:"severity"`
}

type updatePlanResponse struct {
	Package  string                  `json:"package"`
	DryRun   bool                    `json:"dryRun"`
	Count    int                     `json:"count"`
	Projects []updateProjectResponse `json:"projects"`
}

type updateProjectResponse struct {
	Project        string `json:"project"`
	Path           string `json:"path,omitempty"`
	PackageManager string `json:"packageManager"`
	OldVersion     string `json:"oldVersion"`
	NewVersion     string `json:"newVersion"`
	Severity       string `json:"severity"`
	Command        string `json:"command"`
	Success        bool   `json:"success,omitempty"`
	Error          string `json:"error,omitempty"`
}

type commandSchemaResponse struct {
	Name        string                 `json:"name"`
	Version     string                 `json:"version"`
	Description string                 `json:"description"`
	GlobalFlags []commandFlag          `json:"globalFlags,omitempty"`
	Commands    []commandSchemaCommand `json:"commands"`
	Safety      commandSchemaSafety    `json:"safety"`
	Output      commandSchemaOutput    `json:"output"`
}

type commandSchemaCommand struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Arguments   []commandArgument `json:"arguments,omitempty"`
	Flags       []commandFlag     `json:"flags,omitempty"`
	Mutates     bool              `json:"mutates"`
}

type commandArgument struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

type commandFlag struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

type commandSchemaSafety struct {
	MutationsRequireYes bool   `json:"mutationsRequireYes"`
	DryRunSupported     bool   `json:"dryRunSupported"`
	InputValidation     string `json:"inputValidation"`
}

type commandSchemaOutput struct {
	Formats []string `json:"formats"`
	Fields  bool     `json:"fields"`
	Limit   bool     `json:"limit"`
}

func parseOutputOptions(args []string) (outputOptions, []string, error) {
	var opts outputOptions
	var rest []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--json":
			opts.json = true
		case arg == "--ndjson":
			opts.ndjson = true
		case arg == "--fields":
			if i+1 >= len(args) {
				return opts, rest, fmt.Errorf("--fields requires a comma-separated value")
			}
			i++
			opts.fields = splitCSV(args[i])
		case strings.HasPrefix(arg, "--fields="):
			opts.fields = splitCSV(strings.TrimPrefix(arg, "--fields="))
		case arg == "--limit":
			if i+1 >= len(args) {
				return opts, rest, fmt.Errorf("--limit requires a number")
			}
			i++
			limit, err := strconv.Atoi(args[i])
			if err != nil || limit < 0 {
				return opts, rest, fmt.Errorf("--limit must be a non-negative integer")
			}
			opts.limit = limit
		case strings.HasPrefix(arg, "--limit="):
			limit, err := strconv.Atoi(strings.TrimPrefix(arg, "--limit="))
			if err != nil || limit < 0 {
				return opts, rest, fmt.Errorf("--limit must be a non-negative integer")
			}
			opts.limit = limit
		default:
			rest = append(rest, arg)
		}
	}

	if opts.ndjson {
		opts.json = true
	}

	return opts, rest, nil
}

func splitCSV(value string) []string {
	var fields []string
	for _, field := range strings.Split(value, ",") {
		field = strings.TrimSpace(field)
		if field != "" {
			fields = append(fields, field)
		}
	}
	return fields
}

func writeJSON(w io.Writer, value any, opts outputOptions) error {
	value = applyLimit(value, opts.limit)
	value = applyFields(value, opts.fields)

	if opts.ndjson {
		items, ok := asSlice(value)
		if !ok {
			items = []any{value}
		}
		enc := json.NewEncoder(w)
		for _, item := range items {
			if err := enc.Encode(item); err != nil {
				return err
			}
		}
		return nil
	}

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func writeErrorJSON(w io.Writer, code, message string) {
	_ = writeJSON(w, cliErrorResponse{
		Error: cliErrorBody{Code: code, Message: message},
	}, outputOptions{json: true})
}

func applyLimit(value any, limit int) any {
	if limit == 0 {
		return value
	}
	data := toJSONValue(value)
	return limitJSONValue(data, limit)
}

func limitJSONValue(value any, limit int) any {
	switch typed := value.(type) {
	case []any:
		if len(typed) > limit {
			return typed[:limit]
		}
	case map[string]any:
		for _, key := range []string{"projects", "packages", "dependencies", "versionSpread", "findings", "releases", "advisoryChecks", "nodes", "coverage"} {
			if items, ok := typed[key].([]any); ok && len(items) > limit {
				typed[key] = items[:limit]
			}
		}
		if graph, ok := typed["graph"].(map[string]any); ok {
			typed["graph"] = limitJSONValue(graph, limit)
		}
	}
	return value
}

func applyFields(value any, fields []string) any {
	if len(fields) == 0 {
		return value
	}
	allowed := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		allowed[field] = struct{}{}
	}
	data := toJSONValue(value)
	return filterJSONFields(data, allowed)
}

func filterJSONFields(value any, allowed map[string]struct{}) any {
	switch typed := value.(type) {
	case []any:
		for i, item := range typed {
			typed[i] = filterJSONFields(item, allowed)
		}
		return typed
	case map[string]any:
		filtered := make(map[string]any)
		for key, item := range typed {
			if _, ok := allowed[key]; ok {
				filtered[key] = item
			}
		}
		return filtered
	default:
		return typed
	}
}

func toJSONValue(value any) any {
	data, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return value
	}
	return out
}

func asSlice(value any) ([]any, bool) {
	if items, ok := value.([]any); ok {
		return items, true
	}
	reflected := reflect.ValueOf(value)
	if reflected.Kind() != reflect.Slice {
		return nil, false
	}
	items := make([]any, reflected.Len())
	for i := 0; i < reflected.Len(); i++ {
		items[i] = reflected.Index(i).Interface()
	}
	return items, true
}

func newScanResponse(result *scanner.ScanResult) scanResponse {
	projects := make([]projectResponse, 0, len(result.Projects))
	for _, project := range result.Projects {
		projects = append(projects, projectSummary(project))
	}
	sort.Slice(projects, func(i, j int) bool {
		return projects[i].Name < projects[j].Name
	})

	return scanResponse{
		RootDir:       result.RootDir,
		TotalProjects: len(result.Projects),
		TotalDeps:     result.TotalDeps,
		UniqueDeps:    result.UniqueDeps,
		ScanTimeMs:    result.ScanTimeMs,
		Projects:      projects,
	}
}

func projectSummary(project scanner.Project) projectResponse {
	return projectResponse{
		Name:            project.Name,
		Path:            project.Path,
		PackageManager:  project.PackageManager.String(),
		DependencyCount: len(project.Dependencies),
		OutdatedCount:   project.TotalOutdated(),
	}
}

func newCheckResponse(project scanner.Project) checkResponse {
	health := make(map[string]int)
	for severity, count := range project.HealthSummary() {
		health[severity.String()] = count
	}

	deps := make([]dependencyResponse, 0, len(project.Dependencies))
	for _, dep := range project.Dependencies {
		deps = append(deps, dependencyResponse{
			Name:          dep.Name,
			RegistryCheck: dep.RegistryCheck, AdvisoryCheck: dep.AdvisoryCheck, Drift: dep.Drift.String(), SecuritySeverity: dep.SecuritySeverity, Advisories: dep.Advisories,
			Range:      dep.Range,
			Current:    dep.Current,
			Source:     string(dep.Source),
			Latest:     dep.Latest,
			Kind:       dep.Kind.String(),
			Severity:   dep.Severity.String(),
			IsInternal: dep.IsInternal,
		})
	}
	sort.Slice(deps, func(i, j int) bool {
		if deps[i].Severity != deps[j].Severity {
			return deps[i].Severity > deps[j].Severity
		}
		return deps[i].Name < deps[j].Name
	})

	return checkResponse{
		Project:      projectSummary(project),
		Health:       health,
		Dependencies: deps,
	}
}

func newPackageSpreadResponses(spreads []analyzer.PackageSpread) []packageSpreadResponse {
	out := make([]packageSpreadResponse, 0, len(spreads))
	for _, spread := range spreads {
		versionSpread := make([]versionUsageResponse, 0, len(spread.VersionSpread))
		for _, usage := range spread.VersionSpread {
			versionSpread = append(versionSpread, versionUsageResponse{
				Version:  usage.Version,
				Source:   string(usage.Source),
				Projects: append([]string(nil), usage.Projects...),
				Severity: usage.Severity.String(),
			})
		}
		out = append(out, packageSpreadResponse{
			Name:          spread.Name,
			Checks:        spread.Checks,
			LatestVersion: spread.LatestVersion,
			ProjectCount:  spread.ProjectCount,
			IsInternal:    spread.IsInternal,
			WorstSeverity: spread.WorstSeverity.String(),
			VersionSpread: versionSpread,
		})
	}
	return out
}

func newUpdateProjectResponse(project scanner.Project, dep scanner.Dependency, command updater.Command) updateProjectResponse {
	return updateProjectResponse{
		Project:        project.Name,
		Path:           project.Path,
		PackageManager: project.PackageManager.String(),
		OldVersion:     dep.Current,
		NewVersion:     dep.Latest,
		Severity:       dep.Severity.String(),
		Command:        command.String(),
	}
}

func schemaResponse() commandSchemaResponse {
	outputFlags := []commandFlag{
		{Name: "--json", Type: "boolean", Description: "Output JSON."},
		{Name: "--ndjson", Type: "boolean", Description: "Output newline-delimited JSON for lists."},
		{Name: "--fields", Type: "csv", Description: "Return only the listed top-level fields."},
		{Name: "--limit", Type: "integer", Description: "Limit list fields or list outputs."},
	}
	return commandSchemaResponse{
		Name:        "monogrove",
		Version:     version,
		Description: "Find and update outdated and vulnerable npm packages across your projects.",
		GlobalFlags: []commandFlag{
			{Name: "--root", Type: "string", Description: "Projects folder to scan (overrides saved setting and MONOGROVE_ROOT)."},
		},
		Commands: []commandSchemaCommand{
			{Name: "review", Description: "Security findings, release notes and lockfile coverage.", Flags: append(outputFlags, commandFlag{Name: "--projects", Type: "csv", Description: "Selected projects."}, commandFlag{Name: "--refresh", Type: "boolean", Description: "Ignore cached registry and security results."})},
			{Name: "investigate", Description: "Print a read-only upgrade investigation prompt for selected projects; runs nothing.", Arguments: []commandArgument{{Name: "package", Required: true}}, Flags: append(outputFlags, commandFlag{Name: "--projects", Type: "csv", Description: "One to ten selected projects."})},
			{Name: "defer", Description: "Defer or restore one release for selected projects.", Mutates: true, Arguments: []commandArgument{{Name: "package", Required: true}, {Name: "version", Required: true}}, Flags: append(outputFlags, commandFlag{Name: "--projects", Type: "csv", Description: "Selected projects."}, commandFlag{Name: "--restore", Type: "boolean", Description: "Restore deferred release."}, commandFlag{Name: "--yes", Type: "boolean", Description: "Confirm saving this change."})},
			{Name: "advisory-permission", Description: "Allow or revoke public OSV.dev security lookups for one package on its registry.", Mutates: true, Arguments: []commandArgument{{Name: "package", Required: true}, {Name: "allow|revoke", Required: true}}, Flags: append(outputFlags, commandFlag{Name: "--yes", Type: "boolean", Description: "Confirm saving this security lookup permission."})},
			{Name: "scan", Description: "Scan projects under the configured folder.", Flags: outputFlags},
			{Name: "outdated", Description: "List outdated packages across projects.", Flags: outputFlags},
			{Name: "check", Description: "Show dependency status for one project.", Arguments: []commandArgument{{Name: "project", Required: true}}, Flags: outputFlags},
			{Name: "internal", Description: "Show packages your own projects publish.", Flags: outputFlags},
			{Name: "update", Description: "Update or dry-run one package across selected projects.", Arguments: []commandArgument{{Name: "package", Required: false}}, Mutates: true, Flags: []commandFlag{
				{Name: "--plan", Type: "string", Description: "Run the reviewed plan ID with --yes and the same projects and strategy."},
				{Name: "--strategy", Type: "string", Description: "security, currentRange, nextMajor or latest."},
				{Name: "--dry-run", Type: "boolean", Description: "Preview commands without changing projects."},
				{Name: "--yes", Type: "boolean", Description: "Required to run updates."},
				{Name: "--all", Type: "boolean", Description: "Include every outdated project for this package."},
				{Name: "--projects", Type: "csv", Description: "Include only these comma-separated projects."},
				{Name: "--payload-json", Type: "json", Description: "Raw update payload: {\"package\":\"typescript\",\"projects\":[\"motif\"],\"dryRun\":true}."},
				{Name: "--payload-stdin", Type: "boolean", Description: "Read the raw update payload JSON object from stdin."},
				{Name: "--json", Type: "boolean", Description: "Output JSON."},
				{Name: "--ndjson", Type: "boolean", Description: "Output newline-delimited JSON results."},
				{Name: "--fields", Type: "csv", Description: "Return only the listed top-level fields."},
				{Name: "--limit", Type: "integer", Description: "Limit planned/result projects."},
			}},
			{Name: "schema", Description: "Describe commands, arguments, and flags as JSON."},
		},
		Safety: commandSchemaSafety{
			MutationsRequireYes: true,
			DryRunSupported:     true,
			InputValidation:     "npm package names reject control characters, path traversal, query fragments, and shell-style arguments",
		},
		Output: commandSchemaOutput{
			Formats: []string{"human", "json", "ndjson"},
			Fields:  true,
			Limit:   true,
		},
	}
}
