package main

import (
	"fmt"
	"os"
)

func runHelp(args []string) {
	opts, _, err := parseOutputOptions(args)
	if err != nil || !opts.json {
		fmt.Print(helpText())
		return
	}
	exitOnUsageError(checkFields(commandSchemaResponse{}, opts.fields), opts)
	exitOnError(writeJSON(os.Stdout, schemaResponse(), opts), opts)
}

func runSchema(args []string) {
	opts, _ := readArguments(args, 0, "monogrove schema [--json]", commandSchemaResponse{})
	opts.json = true
	exitOnError(writeJSON(os.Stdout, schemaResponse(), opts), opts)
}

func helpText() string {
	return fmt.Sprintf(`Monogrove %s: find and update outdated and vulnerable npm packages

Usage:
  monogrove                    Open the terminal app
  monogrove projects [--starred] [--json]  Show what each project has to update
  monogrove star package|project <name> --yes [--remove]
  monogrove ignore <project> --yes [--remove]
  monogrove scan [--json]      Scan projects and show summary
  monogrove outdated [--json]  Show all outdated dependencies
  monogrove check <project> [--json]  Check a single project
  monogrove update <pkg> --projects a,b --dry-run [--json]  Preview updates for selected projects
  monogrove update <pkg> --all --dry-run       Preview updates for all outdated projects
  monogrove update <pkg> --projects a,b --plan <id> --yes  Run a reviewed plan
  monogrove update ... --strategy security|currentRange|nextMajor|latest  Choose the version (latest unless you say)
  monogrove update --payload-stdin --dry-run   Read update JSON payload from stdin
  monogrove review [--projects a,b] [--refresh] [--json]  Review security findings and upgrades
  monogrove prompt [<pkg>...] [--projects a,b] [--investigate]  Write a prompt for a coding agent
  monogrove defer <pkg> <version> --projects a --yes [--restore]
  monogrove advisory-permission <pkg> allow|revoke --yes
  monogrove internal [--json]         Show packages your own projects publish
  monogrove config get-root|set-root <path>|path|show  Read or save the projects folder
  monogrove schema --json             Show machine-readable command schema
  monogrove help               Show this help
  monogrove version            Show version

Projects folder:
  --root <path>           Folder containing your projects (overrides saved setting)
  MONOGROVE_ROOT=<path>   Same via environment variable (--root wins)
  Examples:
    monogrove --root ~/work
    monogrove --root=/srv/monorepo outdated --json
    MONOGROVE_ROOT=~/oss monogrove

Read/JSON flags:
  --json                  Output JSON
  --ndjson                Output newline-delimited JSON for lists
  --fields name,count     Keep only listed top-level fields
  --limit 20              Limit list output

Update payload:
  {"package":"typescript","projects":["web","docs"],"dryRun":true}

`, version)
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
	RequiresYes bool              `json:"requiresYes"`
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
	DryRunSupported bool   `json:"dryRunSupported"`
	InputValidation string `json:"inputValidation"`
}

type commandSchemaOutput struct {
	Formats []string `json:"formats"`
	Fields  bool     `json:"fields"`
	Limit   bool     `json:"limit"`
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
			{Name: "projects", Description: "What each Git checkout has to update, with its last commit and whether it's starred or ignored.", Flags: append(outputFlags, commandFlag{Name: "--starred", Type: "boolean", Description: "Only starred projects."})},
			{Name: "star", Description: "Star a package to keep up to date everywhere, or a project to look after.", Mutates: true, RequiresYes: true, Arguments: []commandArgument{{Name: "package|project", Required: true}, {Name: "name", Required: true}}, Flags: append(outputFlags, commandFlag{Name: "--remove", Type: "boolean", Description: "Remove the star."}, commandFlag{Name: "--yes", Type: "boolean", Description: "Confirm saving this change."})},
			{Name: "ignore", Description: "Ignore a project. It is still scanned.", Mutates: true, RequiresYes: true, Arguments: []commandArgument{{Name: "project", Required: true}}, Flags: append(outputFlags, commandFlag{Name: "--remove", Type: "boolean", Description: "Stop ignoring it."}, commandFlag{Name: "--yes", Type: "boolean", Description: "Confirm saving this change."})},
			{Name: "review", Description: "Security findings, release notes and lockfile coverage.", Flags: append(outputFlags, commandFlag{Name: "--projects", Type: "csv", Description: "Selected projects."}, commandFlag{Name: "--refresh", Type: "boolean", Description: "Ignore cached registry and security results."})},
			{Name: "prompt", Description: "Write a prompt that asks a coding agent to make these updates; runs nothing. Text even when piped, unless --json.", Arguments: []commandArgument{{Name: "packages (every outdated one when left out)", Required: false}}, Flags: append(outputFlags, commandFlag{Name: "--projects", Type: "csv", Description: "Selected projects."}, commandFlag{Name: "--strategy", Type: "string", Description: "suggested (a vulnerable package's fixed version, or the latest), security, currentRange, nextMajor or latest."}, commandFlag{Name: "--investigate", Type: "boolean", Description: "Ask for a report, with no files changed."})},
			{Name: "defer", Description: "Defer or restore one release for selected projects.", Mutates: true, RequiresYes: true, Arguments: []commandArgument{{Name: "package", Required: true}, {Name: "version", Required: true}}, Flags: append(outputFlags, commandFlag{Name: "--projects", Type: "csv", Description: "Selected projects."}, commandFlag{Name: "--restore", Type: "boolean", Description: "Restore deferred release."}, commandFlag{Name: "--yes", Type: "boolean", Description: "Confirm saving this change."})},
			{Name: "advisory-permission", Description: "Allow or revoke public OSV.dev security lookups for one package on its registry.", Mutates: true, RequiresYes: true, Arguments: []commandArgument{{Name: "package", Required: true}, {Name: "allow|revoke", Required: true}}, Flags: append(outputFlags, commandFlag{Name: "--yes", Type: "boolean", Description: "Confirm saving this security lookup permission."})},
			{Name: "scan", Description: "Scan projects under the configured folder.", Flags: outputFlags},
			{Name: "outdated", Description: "List outdated packages across projects.", Flags: outputFlags},
			{Name: "check", Description: "Show dependency status for one project.", Arguments: []commandArgument{{Name: "project", Required: true}}, Flags: outputFlags},
			{Name: "internal", Description: "Show packages your own projects publish.", Flags: outputFlags},
			{Name: "update", Description: "Update or dry-run one package across selected projects.", Arguments: []commandArgument{{Name: "package", Required: false}}, Mutates: true, RequiresYes: true, Flags: []commandFlag{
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
				{Name: "--fields", Type: "csv", Description: "Return only the listed top-level fields. A dry run's planId also needs projects."},
			}},
			{Name: "config", Description: "Read or save the projects folder.", Mutates: true, Arguments: []commandArgument{{Name: "get-root|set-root|path|show", Required: true}, {Name: "folder (set-root only)", Required: false}}},
			{Name: "schema", Description: "Describe commands, arguments, and flags as JSON."},
		},
		Safety: commandSchemaSafety{
			DryRunSupported: true,
			InputValidation: "npm package names reject control characters, path traversal, query fragments, and shell-style arguments",
		},
		Output: commandSchemaOutput{
			Formats: []string{"human", "json", "ndjson"},
			Fields:  true,
			Limit:   true,
		},
	}
}
