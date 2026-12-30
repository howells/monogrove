---
name: monogrove-cli
description: Use Monogrove to inspect outdated and vulnerable npm packages and run reviewed updates across projects.
version: 1
---

# Monogrove CLI

Use this skill when an agent needs to inspect outdated or vulnerable npm packages and update them across projects with Monogrove.

## Required safety pattern

1. Inspect the command contract:

```bash
monogrove schema --json
```

2. Read data with bounded JSON:

```bash
monogrove outdated --json --fields name,latestVersion,worstSeverity,projectCount --limit 20
```

3. Preview updates:

```bash
monogrove update <package> --projects <project-a>,<project-b> --dry-run --json
```

Raw payload form is preferred when the package/project set already exists as structured data:

```bash
printf '%s' '{"package":"<package>","projects":["<project-a>"],"dryRun":true}' \
  | monogrove update --payload-stdin --json
```

4. Run the reviewed plan only after checking the dry run:

```bash
monogrove update <package> --projects <project-a>,<project-b> --plan <plan-id> --yes --json
```

## Review security problems and upgrades

```bash
monogrove review --projects <project-a> --json --fields findings,releases --limit 20
monogrove prompt <package> --projects <project-a> --investigate
monogrove update <package> --projects <project-a> --strategy security --dry-run --json
```

`prompt` writes a Markdown prompt for a coding agent and runs nothing. It asks for the update, or for a report with `--investigate`. `--strategy` is `suggested`, `security`, `currentRange`, `nextMajor` or `latest`. The default, `suggested`, fixes what is vulnerable and takes the rest to the latest version. `currentRange` installs the newest version that package.json allows, and the package manager may raise the start of the range to it.

`monogrove projects --json` lists what each Git checkout has to update, worst first. `--starred` keeps the projects the user starred. Change stars only when the user asks: `monogrove star package|project <name> --yes`, or `monogrove ignore <project> --yes`. `--remove` undoes either.

`monogrove defer <package> <version> --projects <project-a> --yes` stops suggesting a release, and `--restore` undoes it.

## Do not

- Do not run `monogrove advisory-permission <package> allow --yes` unless the user agreed to send that package's name to OSV.dev. It may be private.
- Do not parse human TUI output.
- Do not use `--yes` before `--dry-run`.
- Do not use `--all` unless the user asked for every outdated project.
- Do not omit `--json` in automation.
- Do not invent flags. Call `monogrove schema --json` when uncertain.

## Output controls

- `--fields a,b,c` keeps top-level fields. An unknown name is an error.
- `--limit N` bounds list outputs and large list fields.
- `--ndjson` streams list outputs one object per line.
- Piped commands write JSON even without `--json`, except `help`, `version`, `config` and `prompt`.
- Errors are JSON on stderr, and the exit code is 1. When only some updates fail, the full result is still on stdout.
