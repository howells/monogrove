# Monogrove

Monogrove finds outdated and vulnerable npm packages across all the JavaScript projects on your Mac. Pick what to update, check every command, then run it.

There's a Mac app, a terminal app and a command line tool. They work with npm, pnpm, Yarn and Bun, in single projects and monorepos.

[monogrove.com](https://monogrove.com)

![Monogrove showing typescript's versions across projects and the update plan](site/public/hero/app-light.png)

## Install

```sh
brew tap howells/tap
brew trust howells/tap
brew install --cask monogrove
```

This installs the Mac app and the `monogrove` command. You can also [download the app](https://monogrove.com). It requires macOS 26 or later.

## Command line

```sh
monogrove                                  # open the terminal app
monogrove projects                         # what each project has to update
monogrove outdated                         # list outdated packages
monogrove review                           # security findings and upgrades
monogrove update zod --all --dry-run       # preview the commands
monogrove prompt zod                       # write a prompt for your coding agent
```

Updating needs the plan from a dry run, so nothing runs that you haven't seen. Run `monogrove help` for the rest.

The command line and terminal app also build on Linux: `go install github.com/howells/monogrove/cmd/monogrove@latest`. Windows isn't supported.

## Privacy

Monogrove has no account and no analytics in the app. It sends package names to the registries your projects use and, for public packages, to OSV.dev for security checks. Private package names aren't sent to OSV.dev unless you allow it. The [privacy page](https://monogrove.com/privacy) lists every request.

## Develop

You need Go, Node 24 with pnpm and, for the Mac app, Xcode 26 with [XcodeGen](https://github.com/yonaskolb/XcodeGen).

```sh
go build ./cmd/monogrove
go test ./cmd/... ./internal/...

xcodegen generate --spec macos/project.yml
open macos/Monogrove.xcodeproj

pnpm --dir site install
pnpm --dir site dev
```

- `cmd/`, `internal/`: the command line tool, terminal app and the helper the Mac app talks to
- `macos/`: the Mac app
- `site/`: monogrove.com

## Licence

[MIT](LICENSE)
