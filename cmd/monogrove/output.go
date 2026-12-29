package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/howells/monogrove/internal/analyzer"
	"github.com/howells/monogrove/internal/scanner"
)

type outputOptions struct {
	json   bool
	ndjson bool
	fields []string
	limit  int
}

// withNonTTYJSON turns on JSON when stdout isn't a terminal.
func withNonTTYJSON(opts outputOptions) outputOptions {
	opts.json = opts.json || !isTerminal(os.Stdout)
	return opts
}

// errorOptions says how to report an error in arguments that couldn't be parsed.
func errorOptions(args []string) outputOptions {
	return withNonTTYJSON(outputOptions{json: slices.Contains(args, "--json") || slices.Contains(args, "--ndjson")})
}

// exitWithUsage reports a command that was called wrongly.
func exitWithUsage(message string, opts outputOptions) {
	exitWithCode("invalid_request", message, opts)
}

func exitOnUsageError(err error, opts outputOptions) {
	if err != nil {
		exitWithUsage(err.Error(), opts)
	}
}

// exitOnError reports a command that was called correctly but failed.
func exitOnError(err error, opts outputOptions) {
	if err != nil {
		exitWithCode("failed", err.Error(), opts)
	}
}

func exitWithCode(code, message string, opts outputOptions) {
	if opts.json {
		response := map[string]any{"error": map[string]string{"code": code, "message": message}}
		_ = writeJSON(os.Stderr, response, outputOptions{json: true}) // nowhere left to report a failure
	} else {
		fmt.Fprintf(os.Stderr, "Error: %s\n", message)
	}
	os.Exit(1)
}

// valueFlags are the flags that take a value.
var valueFlags = []string{"--fields", "--limit", "--projects", "--plan", "--strategy", "--payload-json"}

// splitFlags turns `--flag=value` into `--flag value`, so each flag is read in
// one way. Other flags are left as they are, to be refused: `--yes=false` must
// not count as `--yes`.
func splitFlags(args []string) []string {
	var split []string
	for _, arg := range args {
		if name, value, ok := strings.Cut(arg, "="); ok && slices.Contains(valueFlags, name) {
			split = append(split, name, value)
		} else {
			split = append(split, arg)
		}
	}
	return split
}

// flagValue returns the value that follows the flag at the front of args. None of
// the values can start with two dashes, so that means the value was left out.
func flagValue(args []string) (string, error) {
	if len(args) < 2 || strings.HasPrefix(args[1], "--") {
		return "", fmt.Errorf("%s requires a value", args[0])
	}
	return args[1], nil
}

// takeFlag reads an output flag from the front of args and returns how many
// arguments it used: none when args starts with something else.
func (o *outputOptions) takeFlag(args []string) (int, error) {
	switch args[0] {
	case "--json":
		o.json = true
		return 1, nil
	case "--ndjson":
		o.json, o.ndjson = true, true
		return 1, nil
	case "--fields":
		value, err := flagValue(args)
		o.fields = splitCSV(value)
		return 2, err
	case "--limit":
		value, err := flagValue(args)
		if err != nil {
			return 0, err
		}
		o.limit, err = strconv.Atoi(value)
		if err != nil || o.limit < 0 {
			return 0, fmt.Errorf("--limit must be a non-negative integer")
		}
		return 2, nil
	}
	return 0, nil
}

// parseOutputOptions reads the output flags and returns the other arguments.
func parseOutputOptions(args []string) (outputOptions, []string, error) {
	var opts outputOptions
	var rest []string
	args = splitFlags(args)
	for len(args) > 0 {
		used, err := opts.takeFlag(args)
		if err != nil {
			return opts, rest, err
		}
		if used == 0 {
			rest = append(rest, args[0])
			used = 1
		}
		args = args[used:]
	}
	return opts, rest, nil
}

// readArguments parses a command that takes only output flags, and exits unless
// it got the right number of arguments. result is the type the command writes.
func readArguments(args []string, count int, usage string, result any) (outputOptions, []string) {
	opts, rest, err := parseOutputOptions(args)
	exitOnUsageError(err, errorOptions(args))
	opts = withNonTTYJSON(opts)
	exitOnUsageError(checkArguments(rest, count, usage), opts)
	exitOnUsageError(checkFields(result, opts.fields), opts)
	return opts, rest
}

func checkArguments(args []string, count int, usage string) error {
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			return fmt.Errorf("unknown option %q; usage: %s", arg, usage)
		}
	}
	if len(args) != count {
		return fmt.Errorf("usage: %s", usage)
	}
	return nil
}

// checkFields returns an error if a --fields name isn't in the JSON for result.
// It looks at the type, so a mistake is caught before any work is done.
func checkFields(result any, fields []string) error {
	if len(fields) == 0 {
		return nil
	}
	var known []string
	for t, i := reflect.TypeOf(result), 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		known = append(known, name)
	}
	for _, field := range fields {
		if !slices.Contains(known, field) {
			return fmt.Errorf("unknown field %q; choose from %s", field, strings.Join(known, ", "))
		}
	}
	return nil
}

type scanResponse struct {
	RootDir       string            `json:"rootDir"`
	TotalProjects int               `json:"totalProjects"`
	TotalDeps     int               `json:"totalDependencies"`
	UniqueDeps    int               `json:"uniqueDependencies"`
	ScanTimeMs    int64             `json:"scanTimeMs"`
	Projects      []projectResponse `json:"projects"`

	Skipped []scanner.SkippedManifest `json:"skipped,omitempty"`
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

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if opts.ndjson {
		items, ok := asSlice(value)
		if !ok {
			items = []any{value}
		}
		for _, item := range items {
			if err := enc.Encode(item); err != nil {
				return err
			}
		}
		return nil
	}

	enc.SetIndent("", "  ")
	return enc.Encode(value)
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
		Skipped:       result.Skipped,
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
	for _, dep := range bySeverity(project.Dependencies) {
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
