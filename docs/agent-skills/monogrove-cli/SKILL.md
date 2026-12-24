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

## Do not

- Do not parse human TUI output.
- Do not use `--yes` before `--dry-run`.
- Do not use `--all` unless the user asked for every outdated project.
- Do not omit `--json` in automation.
- Do not invent flags. Call `monogrove schema --json` when uncertain.

## Output controls

- `--fields a,b,c` keeps top-level fields.
- `--limit N` bounds list outputs and large list fields.
- `--ndjson` streams list outputs one object per line.
- Piped read commands default to JSON even when `--json` is omitted.
