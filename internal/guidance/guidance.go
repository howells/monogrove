// Package guidance contains Monogrove's curated editorial notes for dependencies.
//
// These are intentionally not security advisories. They are lightweight
// "worth knowing" notes for packages that are deprecated, effectively retired,
// replaced by a stable platform API, or commonly swapped for a modern peer.
//
// Curation is hand-maintained and dated. CurationCreated records when the
// table first shipped; CurationReviewed records the last fact-check pass.
// Update CurationReviewed whenever a rule is added, changed, or re-verified.
package guidance

import (
	"sort"
	"strings"
)

const (
	CurationCreated  = "2026-05-02"
	CurationReviewed = "2026-09-19"
)

// Note is the public, UI-facing shape for one dependency guidance item.
type Note struct {
	ID             string `json:"id"`
	Category       string `json:"category"`
	Title          string `json:"title"`
	Package        string `json:"package"`
	Suggested      string `json:"suggested"`
	Reason         string `json:"reason"`
	Confidence     string `json:"confidence"`
	Effort         string `json:"effort"`
	WhenToIgnore   string `json:"whenToIgnore"`
	Recommendation string `json:"recommendation"`
	Prompt         string `json:"prompt"`
	ReviewedAt     string `json:"reviewedAt"`
}

type rule struct {
	names   []string
	note    Note
	applies func(versions []string) bool
}

// Lookup returns curated guidance notes for packageName. versions are optional,
// but let rules stay precise for packages like core-js where v2 is the concern.
func Lookup(packageName string, versions []string) []Note {
	var notes []Note
	name := strings.ToLower(strings.TrimSpace(packageName))
	for _, r := range rules {
		if !matchesName(name, r.names) {
			continue
		}
		if r.applies != nil && !r.applies(versions) {
			continue
		}
		note := r.note
		if note.Package == "" {
			note.Package = packageName
		}
		note.ReviewedAt = CurationReviewed
		notes = append(notes, note)
	}
	sort.SliceStable(notes, func(i, j int) bool {
		return notes[i].ID < notes[j].ID
	})
	return notes
}

func matchesName(packageName string, names []string) bool {
	for _, candidate := range names {
		if packageName == strings.ToLower(candidate) {
			return true
		}
	}
	return false
}

func anyVersionMajor(major string) func([]string) bool {
	prefix := major + "."
	return func(versions []string) bool {
		for _, version := range versions {
			v := strings.TrimSpace(version)
			v = strings.TrimLeft(v, "^~>=<")
			if strings.HasPrefix(v, prefix) || v == major {
				return true
			}
		}
		return false
	}
}

var rules = []rule{
	{
		names: []string{"node-fetch"},
		note: Note{
			ID:             "node-fetch-native-fetch",
			Category:       "Built-in available",
			Title:          "Native fetch is available",
			Suggested:      "global fetch",
			Reason:         "Node 18+ includes fetch without an extra package.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "Keep this if the project targets legacy Node (pre-18) or relies on node-fetch-specific types.",
			Recommendation: "Node ships fetch natively now; this dependency is often removable.",
			Prompt:         "Assess whether node-fetch can be replaced by the built-in global fetch in this repository: list every usage, flag any that rely on legacy Node or node-fetch-specific types and error semantics, and recommend removal or retention with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"cross-fetch", "isomorphic-fetch", "whatwg-fetch"},
		note: Note{
			ID:             "fetch-polyfill-native-fetch",
			Category:       "Built-in available",
			Title:          "Fetch is native in modern runtimes",
			Suggested:      "global fetch",
			Reason:         "Modern Node and evergreen browsers include fetch.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "Keep this for genuinely old browser targets without a framework polyfill layer.",
			Recommendation: "Modern runtimes already include fetch; check whether this polyfill is still needed.",
			Prompt:         "Assess whether this fetch polyfill is still needed in this repository: find every usage, note the minimum browser and runtime targets in play, and recommend removal or retention with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"uuid"},
		note: Note{
			ID:             "uuid-randomuuid",
			Category:       "Built-in available",
			Title:          "Random UUIDs are built in",
			Suggested:      "crypto.randomUUID()",
			Reason:         "The common v4 UUID case no longer needs a dependency.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "Keep uuid if the code uses v1, v3, v5, parsing, validation, or deterministic namespace UUIDs.",
			Recommendation: "For random UUIDs, the platform now has a built-in one-liner.",
			Prompt:         "Assess whether the uuid package can be reduced to crypto.randomUUID() in this repository: list every call, classify which use v1/v3/v5, parsing, validation, or namespace UUIDs, and recommend the exact removal steps if all usages are plain v4. Do not modify files; report first.",
		},
	},
	{
		names: []string{"mkdirp", "make-dir"},
		note: Note{
			ID:             "mkdirp-fs-mkdir",
			Category:       "Built-in available",
			Title:          "Recursive mkdir is built in",
			Suggested:      "fs.mkdir(path, { recursive: true })",
			Reason:         "Node has supported recursive mkdir since 10.12.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "CLI scripts may keep mkdirp for ergonomics, but app code rarely needs it now.",
			Recommendation: "Recursive mkdir is built into Node now.",
			Prompt:         "Assess whether this recursive-mkdir helper can be replaced by fs.mkdir with recursive: true: list every call site, note any mode or promise/callback ergonomics the code relies on, and recommend removal or retention with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"rimraf", "del"},
		note: Note{
			ID:             "rimraf-fs-rm",
			Category:       "Built-in available",
			Title:          "Recursive removal is built in",
			Suggested:      "fs.rm(path, { recursive: true, force: true })",
			Reason:         "Node's fs.rm covers the common recursive delete case.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "Keep rimraf if the project depends on its glob or Windows edge-case behaviour.",
			Recommendation: "For simple recursive deletes, Node's fs.rm covers the same job.",
			Prompt:         "Assess whether this delete helper can be replaced by fs.rm with recursive and force: list every call site, flag any glob patterns or Windows-specific behaviour the code relies on, and recommend removal or retention with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"ncp", "cpx", "copyfiles"},
		note: Note{
			ID:             "copy-helpers-fs-cp",
			Category:       "Built-in available",
			Title:          "Recursive copy is built in",
			Suggested:      "fs.cp(src, dest, { recursive: true })",
			Reason:         "Modern Node has a recursive copy API.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Keep the tool if it provides transforms, filters, or shell expansion the project uses.",
			Recommendation: "Node now has recursive copy built in; this may be simpler as stdlib code.",
			Prompt:         "Assess whether this copy helper can be replaced by fs.cp: list every call site, note any transforms, filters or watch behaviour the build relies on, and recommend removal or retention with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"minimist"},
		note: Note{
			ID:             "minimist-parseargs",
			Category:       "Built-in available",
			Title:          "Node has an argument parser",
			Suggested:      "util.parseArgs",
			Reason:         "Node includes a typed CLI argument parser.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Keep minimist if the CLI relies on its exact loose parsing shape.",
			Recommendation: "Node includes a typed argument parser now; small CLIs may not need minimist.",
			Prompt:         "Assess whether minimist can be replaced by util.parseArgs: enumerate the flags and parsing shapes this CLI depends on, flag any loose-parsing behaviour that parseArgs would change, and recommend a path with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"dotenv"},
		note: Note{
			ID:             "dotenv-node-env-file",
			Category:       "Built-in available",
			Title:          "Node can load .env files",
			Suggested:      "node --env-file or process.loadEnvFile",
			Reason:         "Recent Node versions can load env files directly.",
			Confidence:     "medium",
			Effort:         "trivial",
			WhenToIgnore:   "Keep dotenv for dotenv-expand, layered env files, or framework-specific loading.",
			Recommendation: "Node can load .env files directly now; keep dotenv if you rely on its ecosystem.",
			Prompt:         "Assess whether dotenv can be replaced by node --env-file or process.loadEnvFile: list every usage, note whether the project uses dotenv-expand, layered files, or framework-specific loading, and recommend removal or retention with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"query-string"},
		note: Note{
			ID:             "query-string-urlsearchparams",
			Category:       "Built-in available",
			Title:          "URLSearchParams may be enough",
			Suggested:      "URLSearchParams",
			Reason:         "The platform covers many query parsing and stringifying cases.",
			Confidence:     "medium",
			Effort:         "small",
			WhenToIgnore:   "Keep query-string for nested objects, special array formats, or exact stringify semantics.",
			Recommendation: "URLSearchParams covers many query-string cases without a dependency.",
			Prompt:         "Assess whether the query-string package can be replaced by URLSearchParams: list every usage, flag nested objects or array formats that URLSearchParams cannot express, and recommend removal or retention with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"object-assign", "left-pad", "es6-promise", "es6-shim", "url-polyfill", "whatwg-url"},
		note: Note{
			ID:             "historical-polyfill-native",
			Category:       "Historical polyfill",
			Title:          "This may be a historical polyfill",
			Suggested:      "Native JavaScript or URL APIs",
			Reason:         "Modern browser and Node targets include these primitives.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "Keep it only when legacy browser support is explicit and still tested.",
			Recommendation: "This looks like a historical polyfill; modern targets may not need it.",
			Prompt:         "Assess whether this dependency is a historical polyfill that modern targets no longer need: find every import, check whether the project declares legacy browser support that is still tested, and recommend removal or retention with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"request", "request-promise", "request-promise-native"},
		note: Note{
			ID:             "request-deprecated",
			Category:       "Deprecated",
			Title:          "request is deprecated",
			Suggested:      "fetch, undici, got, or ky",
			Reason:         "The request family is officially deprecated.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Frozen legacy services with complex streaming, proxy or auth behaviour can wait.",
			Recommendation: "request is deprecated; plan a migration when this HTTP code is next touched.",
			Prompt:         "Plan the retirement of the deprecated request family in this repository: inventory every call site with its streaming, proxy and auth behaviour, recommend the closest replacement (fetch, undici, got or ky) per site, and estimate the migration effort. Do not modify files; report first.",
		},
	},
	{
		names: []string{"moment", "moment-timezone"},
		note: Note{
			ID:             "moment-maintenance-mode",
			Category:       "Maintenance mode",
			Title:          "Moment is in maintenance mode",
			Suggested:      "date-fns, dayjs, luxon, or Temporal when runtimes ship it",
			Reason:         "Moment is stable but no longer the best default for new date work.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Stable legacy date code with lots of locale formatting and mutation semantics can stay put.",
			Recommendation: "Moment is in maintenance mode; no need to churn stable code, but new date work has better options.",
			Prompt:         "Assess the moment usage in this repository: list every call site with its locale and timezone handling, note which are stable legacy code versus active development, and recommend where new date work should use a maintained library instead. Do not modify files; report first.",
		},
	},
	{
		names: []string{"node-sass"},
		note: Note{
			ID:             "node-sass-end-of-life",
			Category:       "End of life",
			Title:          "node-sass is end-of-life",
			Suggested:      "sass",
			Reason:         "Dart Sass is the maintained Sass implementation.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Almost never for direct dependencies.",
			Recommendation: "node-sass is end-of-life; Dart Sass is the maintained replacement.",
			Prompt:         "Plan the node-sass to Dart Sass (sass) migration in this repository: inventory Sass entry points and build configuration, flag syntax or output differences to expect, and recommend the exact migration steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"tslint"},
		note: Note{
			ID:             "tslint-deprecated",
			Category:       "Deprecated",
			Title:          "TSLint has been retired",
			Suggested:      "ESLint with @typescript-eslint",
			Reason:         "TypeScript linting moved to the ESLint ecosystem.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Frozen projects or migrations already scheduled elsewhere.",
			Recommendation: "TSLint has been retired; TypeScript linting lives in ESLint now.",
			Prompt:         "Plan the TSLint to ESLint migration in this repository: inventory the tslint.json rules in use, map them to ESLint and @typescript-eslint equivalents, and recommend a migration order that keeps CI green. Do not modify files; report first.",
		},
	},
	{
		names: []string{"karma"},
		note: Note{
			ID:             "karma-legacy-runner",
			Category:       "Deprecated",
			Title:          "Karma is deprecated",
			Suggested:      "Vitest browser mode, Playwright, or Cypress",
			Reason:         "The Karma project is officially deprecated and no longer accepts features or general fixes.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Angular projects may follow a framework-specific migration path.",
			Recommendation: "Karma is deprecated; modern browser testing has moved on.",
			Prompt:         "Plan the migration off the deprecated Karma runner in this repository: inventory karma.conf and the plugins and launchers in use, recommend Vitest browser mode, Playwright, or Cypress per suite, and estimate the effort. Do not modify files; report first.",
		},
	},
	{
		names: []string{"enzyme"},
		note: Note{
			ID:             "enzyme-react-testing-library",
			Category:       "React upgrade blocker",
			Title:          "Enzyme blocks modern React work",
			Suggested:      "@testing-library/react",
			Reason:         "Enzyme has no healthy React 18+ path.",
			Confidence:     "high",
			Effort:         "large",
			WhenToIgnore:   "React 16 codebases with no upgrade plans can leave stable tests alone.",
			Recommendation: "Enzyme tends to block modern React upgrades; Testing Library is the usual path forward.",
			Prompt:         "Assess how strongly Enzyme blocks a React upgrade in this repository: count the test files and mounts, classify shallow vs full rendering, and recommend a Testing Library migration order for the suites that matter most. Do not modify files; report first.",
		},
	},
	{
		names: []string{"faker"},
		note: Note{
			ID:             "faker-community-package",
			Category:       "Renamed package",
			Title:          "Use the maintained Faker package",
			Suggested:      "@faker-js/faker",
			Reason:         "The community-maintained fork is the active line.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Almost never for direct dependencies.",
			Recommendation: "The maintained Faker package is @faker-js/faker.",
			Prompt:         "Assess the switch from faker to @faker-js/faker: list every import and API used, note any API differences in the community fork, and recommend the exact migration steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"gulp-util"},
		note: Note{
			ID:             "gulp-util-split-packages",
			Category:       "Deprecated",
			Title:          "gulp-util was split up",
			Suggested:      "plugin-error, fancy-log, ansi-colors, vinyl",
			Reason:         "The old grab-bag package was deprecated in favour of focused packages.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Untouched legacy build scripts can wait.",
			Recommendation: "gulp-util was split into focused packages; replacing it usually reduces surprise.",
			Prompt:         "Assess replacing the deprecated gulp-util: list which of its helpers this build actually uses, map each to its focused replacement package, and recommend the exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"lodash"},
		note: Note{
			ID:             "lodash-esm-tree-shaking",
			Category:       "Bundle note",
			Title:          "Lodash can be hard to tree-shake",
			Suggested:      "lodash-es, es-toolkit, or native JavaScript",
			Reason:         "Browser ESM apps often bundle less with ESM-first utility packages.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "CJS-only Node tooling, deep lodash/fp usage, or negligible bundle impact.",
			Recommendation: "In browser ESM apps, lodash-es or es-toolkit can tree-shake better than lodash.",
			Prompt:         "Assess lodash's bundle cost in this repository: determine whether the build is browser ESM or CJS Node tooling, list the lodash functions actually used and how many have native equivalents, and recommend lodash-es, es-toolkit, or native replacement where it pays. Do not modify files; report first.",
		},
	},
	{
		names: []string{"underscore"},
		note: Note{
			ID:             "underscore-native-es",
			Category:       "Bundle note",
			Title:          "Many helpers are native now",
			Suggested:      "native JavaScript or es-toolkit",
			Reason:         "Modern JavaScript covers most underscore-era helpers.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Old code where a tiny dependency is less risky than rewrites.",
			Recommendation: "Many underscore helpers now map cleanly to native JavaScript.",
			Prompt:         "Assess whether underscore can be replaced by native JavaScript: list every function used, map each to its native equivalent or note where no clean mapping exists, and recommend removal or retention with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"ramda"},
		note: Note{
			ID:             "ramda-remeda",
			Category:       "Bundle note",
			Title:          "Ramda is a style choice",
			Suggested:      "remeda, es-toolkit, or native JavaScript",
			Reason:         "Ramda is powerful but heavy and often not tree-shaken well.",
			Confidence:     "medium",
			Effort:         "medium",
			WhenToIgnore:   "Keep it when the codebase intentionally uses point-free FP style.",
			Recommendation: "Ramda is a style choice; if bundle size matters, Remeda keeps a typed FP feel.",
			Prompt:         "Assess whether Ramda is still the right choice here: measure how much of the bundle it contributes, note whether the codebase is deliberately point-free, and recommend retention or a typed-FP alternative with the migration shape. Do not modify files; report first.",
		},
	},
	{
		names: []string{"classnames"},
		note: Note{
			ID:             "classnames-clsx",
			Category:       "Small swap",
			Title:          "clsx is a smaller drop-in",
			Suggested:      "clsx",
			Reason:         "clsx covers most classnames usage with a smaller footprint.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "No need to churn stable code unless already touching class helpers.",
			Recommendation: "clsx is a smaller drop-in for most classnames usage.",
			Prompt:         "Assess the classnames to clsx swap: list every import, confirm all call sites use features clsx covers, and recommend the exact steps if it is a drop-in. Do not modify files; report first.",
		},
	},
	{
		names: []string{"axios"},
		note: Note{
			ID:             "axios-fetch-ky",
			Category:       "Contextual alternative",
			Title:          "Axios may be more client than needed",
			Suggested:      "fetch, ky, ofetch, or undici",
			Reason:         "Simple HTTP usage may not need Axios' feature set.",
			Confidence:     "medium",
			Effort:         "medium",
			WhenToIgnore:   "Keep Axios when interceptors, upload progress, transforms, or established error handling matter.",
			Recommendation: "Axios is fine; if usage is simple, fetch or ky may be lighter.",
			Prompt:         "Assess whether Axios is worth keeping in this repository: inventory call sites and classify which rely on interceptors, upload progress, transforms or its error shape, and recommend keeping it or the lightest replacement with a per-site plan. Do not modify files; report first.",
		},
	},
	{
		names: []string{"crypto-js"},
		note: Note{
			ID:             "crypto-js-modern-crypto",
			Category:       "Security-sensitive code",
			Title:          "Prefer modern crypto APIs",
			Suggested:      "Web Crypto, node:crypto, or @noble/*",
			Reason:         "Focused modern crypto libraries are a safer default for new work.",
			Confidence:     "medium",
			Effort:         "medium",
			WhenToIgnore:   "Keep it when legacy cipher compatibility is required.",
			Recommendation: "For new crypto code, prefer Web Crypto, node:crypto, or audited focused libraries.",
			Prompt:         "Assess the crypto-js usage in this repository: list every cipher, hash, and encoding in play, classify which are legacy-compatibility versus new code, and recommend Web Crypto, node:crypto, or @noble replacements for the new-work cases. Do not modify files; report first.",
		},
	},
	{
		names: []string{"joi", "yup"},
		note: Note{
			ID:             "schema-ts-first",
			Category:       "TypeScript ergonomics",
			Title:          "TypeScript-first validators are common now",
			Suggested:      "zod or valibot",
			Reason:         "TS-first validators reduce glue between runtime checks and static types.",
			Confidence:     "medium",
			Effort:         "medium",
			WhenToIgnore:   "Server-only code with deep Joi/Yup feature usage and no TS inference need can stay put.",
			Recommendation: "For new TS validation, Zod or Valibot may give better types with less glue.",
			Prompt:         "Assess whether Zod or Valibot would reduce validation glue in this repository: count the schemas and their inferred-type usage, note deep feature reliance on the current validator, and recommend where TS-first validators pay off. Do not modify files; report first.",
		},
	},
	{
		names: []string{"prop-types"},
		note: Note{
			ID:             "prop-types-typescript",
			Category:       "Historical React pattern",
			Title:          "TypeScript may cover this now",
			Suggested:      "TypeScript props",
			Reason:         "React 19 no longer applies propTypes checks; static types replace them in TS apps.",
			Confidence:     "medium",
			Effort:         "medium",
			WhenToIgnore:   "Keep it for JS-only packages or public libraries that want runtime warnings.",
			Recommendation: "If this app is already TypeScript, prop-types may be historical.",
			Prompt:         "Assess whether prop-types is historical in this repository: check whether the app is TypeScript, list which components still declare propTypes, and recommend removal or retention for library-style runtime warnings. Do not modify files; report first.",
		},
	},
	{
		names: []string{"ts-node"},
		note: Note{
			ID:             "ts-node-tsx",
			Category:       "Dev loop",
			Title:          "tsx is usually smoother for TS scripts",
			Suggested:      "tsx or node --import tsx",
			Reason:         "tsx is fast, ESM-friendly, and simple for direct TypeScript execution.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Keep ts-node when tools explicitly require ts-node/register or custom loaders.",
			Recommendation: "tsx is usually faster and less fussy for running TypeScript directly.",
			Prompt:         "Assess replacing ts-node with tsx: list every script and tool that invokes ts-node or ts-node/register, flag any that require ts-node specifically, and recommend the exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"nodemon"},
		note: Note{
			ID:             "nodemon-watch-mode",
			Category:       "Dev loop",
			Title:          "Watch mode may already be built in",
			Suggested:      "node --watch or tsx watch",
			Reason:         "Modern Node and tsx both include watch modes.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "Keep nodemon when its config watches non-JS assets or runs custom restart hooks.",
			Recommendation: "Node and tsx both have watch modes now; nodemon may not be necessary.",
			Prompt:         "Assess whether nodemon can be replaced by node --watch or tsx watch: review the nodemon config for watched extensions and restart hooks, and recommend the exact replacement commands or retention. Do not modify files; report first.",
		},
	},
	{
		names: []string{"webpack"},
		note: Note{
			ID:             "webpack-modern-bundlers",
			Category:       "Build tooling",
			Title:          "Webpack may be framework-managed",
			Suggested:      "Vite, Rspack, Rsbuild, or framework defaults",
			Reason:         "Modern bundlers often improve dev startup and config complexity.",
			Confidence:     "medium",
			Effort:         "large",
			WhenToIgnore:   "Suppress this when a framework owns Webpack or the loader graph is complex.",
			Recommendation: "Webpack may be framework-managed; only consider a switch if build speed is a real pain.",
			Prompt:         "Assess whether migrating off webpack is worthwhile here: measure dev startup and build times, inventory custom loaders and plugins, and report whether a Vite or Rspack migration pays off or the loader graph is too entangled. Do not modify files; report first.",
		},
	},
	{
		names: []string{"browserify", "grunt"},
		note: Note{
			ID:             "retired-js-tooling",
			Category:       "Legacy tooling",
			Title:          "This is older build infrastructure",
			Suggested:      "Vite, esbuild, tsup, or npm scripts",
			Reason:         "These tools belong to an older generation of JS build pipelines.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Frozen legacy builds with no active development can wait.",
			Recommendation: "This is older build infrastructure; modern tools are usually simpler to maintain.",
			Prompt:         "Assess this legacy build tool's remaining role: inventory what the build pipeline does, note whether the project is under active development, and recommend a modern replacement or keeping it as is. Do not modify files; report first.",
		},
	},
	{
		names: []string{"gulp"},
		note: Note{
			ID:             "gulp-package-scripts",
			Category:       "Build tooling",
			Title:          "Gulp may be more pipeline than needed",
			Suggested:      "package scripts, tsup, Vite, Turbo, or Nx",
			Reason:         "Many gulpfiles are now a small set of package scripts.",
			Confidence:     "medium",
			Effort:         "medium",
			WhenToIgnore:   "Keep Gulp when it encodes real asset-processing logic that still works.",
			Recommendation: "Many gulp pipelines are now a few package scripts, but keep it if it is still useful.",
			Prompt:         "Assess whether the gulpfile can shrink to package scripts: summarise each task's real logic, flag genuine asset-processing streams worth keeping, and recommend the simplest replacement shape. Do not modify files; report first.",
		},
	},
	{
		names: []string{"babel-core", "babel-polyfill"},
		note: Note{
			ID:             "old-babel-packages",
			Category:       "Legacy tooling",
			Title:          "This looks like older Babel infrastructure",
			Suggested:      "@babel/core, core-js@3, or narrower targets",
			Reason:         "Babel 6 era packages often linger after migrations.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Ignore if this is transitive from old tooling rather than a direct dependency.",
			Recommendation: "This looks like older Babel infrastructure; check whether it is still direct.",
			Prompt:         "Assess whether this Babel 6-era package is still a direct dependency: trace how it enters the dependency tree, check whether active build config references it, and recommend removal or transitive-ignore with exact steps. Do not modify files; report first.",
		},
	},
	{
		names:   []string{"core-js"},
		applies: anyVersionMajor("2"),
		note: Note{
			ID:             "core-js-v2",
			Category:       "Old polyfill line",
			Title:          "core-js v2 is the old line",
			Suggested:      "core-js@3 or narrower runtime targets",
			Reason:         "core-js v3 is the maintained polyfill line.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Ignore if core-js is transitive or managed by an old framework build.",
			Recommendation: "core-js v2 is the old polyfill line; v3 is the maintained path.",
			Prompt:         "Assess the core-js v2 usage: determine whether it is a direct dependency or managed by an older framework build, and recommend the core-js@3 migration steps or transitive retention. Do not modify files; report first.",
		},
	},
	{
		names: []string{"formik"},
		note: Note{
			ID:             "formik-react-hook-form",
			Category:       "React forms",
			Title:          "Formik is rarely updated",
			Suggested:      "react-hook-form, TanStack Form or Conform",
			Reason:         "React form tooling has moved towards lower-render and TS-friendly APIs.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Large stable forms with no current issues can stay as they are.",
			Recommendation: "Formik is rarely updated; consider React Hook Form or TanStack Form for new forms.",
			Prompt:         "Assess the Formik usage in this repository: count forms and their validation complexity, classify stable versus actively developed forms, and recommend where react-hook-form or TanStack Form pays off for new work. Do not modify files; report first.",
		},
	},
	{
		names: []string{"recoil"},
		note: Note{
			ID:             "recoil-archived",
			Category:       "Unmaintained",
			Title:          "Recoil is no longer active",
			Suggested:      "jotai, zustand, or TanStack Store",
			Reason:         "The Recoil repository is archived.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Small stable features with no active state work planned can wait.",
			Recommendation: "Recoil is no longer active; choose a maintained state library for new work.",
			Prompt:         "Assess Recoil's remaining role here: map the state atoms and selectors in use, classify stable versus active feature areas, and recommend jotai, zustand, or TanStack Store for new state work with a migration shape. Do not modify files; report first.",
		},
	},
	{
		names: []string{"react-helmet"},
		note: Note{
			ID:             "react-helmet-async",
			Category:       "Modern React",
			Title:          "react-helmet has modern React rough edges",
			Suggested:      "React 19 metadata tags, react-helmet-async, or framework metadata APIs",
			Reason:         "The original package is unmaintained; React 19 now hoists title, meta, and link tags natively.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Ignore if framework metadata already wraps it or the app is frozen.",
			Recommendation: "react-helmet has rough edges in modern React; native or framework metadata is safer.",
			Prompt:         "Assess replacing react-helmet: list every title, meta, and link usage, check the React version and whether the framework provides metadata APIs, and recommend the native or async replacement with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"@reach/router"},
		note: Note{
			ID:             "reach-router-react-router",
			Category:       "Modern React",
			Title:          "Reach Router merged into React Router",
			Suggested:      "react-router v7 or TanStack Router",
			Reason:         "Reach Router's ideas moved into React Router.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Tiny stable apps with no routing changes planned can leave it alone.",
			Recommendation: "Reach Router's ideas moved into React Router; new route work should use the current line.",
			Prompt:         "Assess the @reach/router usage: inventory routes and navigation calls, note whether routing work is planned, and recommend the React Router v7 or TanStack Router migration shape when it pays. Do not modify files; report first.",
		},
	},
	{
		names: []string{"redux"},
		note: Note{
			ID:             "redux-toolkit",
			Category:       "React state",
			Title:          "Use Redux Toolkit instead of plain Redux",
			Suggested:      "@reduxjs/toolkit",
			Reason:         "Redux Toolkit is the maintained, recommended way to write Redux.",
			Confidence:     "medium",
			Effort:         "medium",
			WhenToIgnore:   "Mature middleware-heavy Redux apps do not need churn for its own sake.",
			Recommendation: "Redux is fine; for plain Redux, Redux Toolkit is the recommended API.",
			Prompt:         "Assess whether this Redux usage is raw or Toolkit-based: inventory actions, reducers, and middleware, and recommend where @reduxjs/toolkit would remove boilerplate without churning mature areas. Do not modify files; report first.",
		},
	},
	{
		names: []string{"redux-saga"},
		note: Note{
			ID:             "redux-saga-lighter-flows",
			Category:       "React state",
			Title:          "Sagas are powerful but heavy",
			Suggested:      "RTK listener middleware, xstate, or effect",
			Reason:         "New async flows often need less orchestration than sagas provide.",
			Confidence:     "medium",
			Effort:         "large",
			WhenToIgnore:   "Mature saga-driven apps with well-understood behaviour should keep working code.",
			Recommendation: "Sagas still work; for new async flows, lighter orchestration may be easier to reason about.",
			Prompt:         "Assess the saga usage in this repository: inventory the effects and flows, classify well-understood mature sagas versus new async work, and recommend lighter orchestration for new flows only. Do not modify files; report first.",
		},
	},
	{
		names: []string{"react-query"},
		note: Note{
			ID:             "react-query-tanstack",
			Category:       "Renamed package",
			Title:          "React Query moved to TanStack",
			Suggested:      "@tanstack/react-query",
			Reason:         "The modern package name is under the TanStack scope.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Ignore if this appears only as a transitive dependency.",
			Recommendation: "React Query now lives under the TanStack package name.",
			Prompt:         "Assess the react-query to @tanstack/react-query switch: list every import and API used, note any version differences to expect, and recommend the exact migration steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"styled-components", "@emotion/react", "@emotion/styled"},
		note: Note{
			ID:             "runtime-css-in-js-tradeoff",
			Category:       "CSS architecture",
			Title:          "Runtime CSS-in-JS is a trade-off",
			Suggested:      "CSS modules, Tailwind, vanilla-extract, Panda, or Linaria",
			Reason:         "Runtime styling can complicate SSR, RSC, and bundle performance.",
			Confidence:     "medium",
			Effort:         "large",
			WhenToIgnore:   "Keep it when the existing theme system depends on runtime styling and works well.",
			Recommendation: "Runtime CSS-in-JS is a trade-off; only revisit it if SSR or bundle cost hurts.",
			Prompt:         "Assess whether runtime CSS-in-JS is costing this app: check SSR or RSC usage and bundle size, inventory the theming reliance on runtime styling, and report whether moving to static CSS pays off. Do not modify files; report first.",
		},
	},
	{
		names: []string{"jsonwebtoken"},
		note: Note{
			ID:             "jsonwebtoken-jose",
			Category:       "Auth libraries",
			Title:          "jose is the modern JWT stack",
			Suggested:      "jose",
			Reason:         "jose supports modern JOSE/JWT/JWK/JWE workflows and edge runtimes.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Keep jsonwebtoken if the codebase depends on its synchronous APIs on Node.",
			Recommendation: "jose is the modern JWT/JWK/JWE library, especially for edge-compatible code.",
			Prompt:         "Assess the jsonwebtoken usage: list sign/verify call sites and their sync assumptions, note edge-runtime or Web Crypto goals, and recommend the jose migration steps where it fits. Do not modify files; report first.",
		},
	},
	{
		names: []string{"body-parser"},
		note: Note{
			ID:             "body-parser-express-built-in",
			Category:       "Built-in available",
			Title:          "Express includes body parsers",
			Suggested:      "express.json() and express.urlencoded()",
			Reason:         "Express has shipped common body parsers since 4.16.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "Keep it for old Express versions or custom parser behaviour.",
			Recommendation: "Express includes the common body parsers now.",
			Prompt:         "Assess removing body-parser: confirm the Express version, list the parser middlewares in use, and recommend the express.json/urlencoded swap with exact steps if drop-in. Do not modify files; report first.",
		},
	},
	{
		names: []string{"express"},
		note: Note{
			ID:             "express-modern-frameworks",
			Category:       "Contextual alternative",
			Title:          "Express is still fine",
			Suggested:      "Express 5, Hono, or Fastify",
			Reason:         "Modern frameworks matter most for edge support, types, or performance goals.",
			Confidence:     "low",
			Effort:         "large",
			WhenToIgnore:   "Almost always for existing apps; Express is still a reasonable choice.",
			Recommendation: "Express is fine; Hono or Fastify matter most for new services or edge/perf goals.",
			Prompt:         "Assess Express's remaining fit here: note the app's age, middleware reliance and any edge or type-safety goals, and report whether switching frameworks is justified. Do not modify files; report first.",
		},
	},
	{
		names: []string{"sequelize", "typeorm"},
		note: Note{
			ID:             "orm-ts-first",
			Category:       "Data layer",
			Title:          "Modern ORMs are more TypeScript-first",
			Suggested:      "Drizzle, Prisma, or Kysely",
			Reason:         "Newer data layers often provide stronger static types.",
			Confidence:     "medium",
			Effort:         "large",
			WhenToIgnore:   "Mature data models with stable migrations and no typing pain can stay put.",
			Recommendation: "Modern ORMs/query builders may improve TS safety, but this is a real migration.",
			Prompt:         "Assess the data-layer migration cost: count models, migrations and raw-query usage on the current ORM, note the typing issues, and report whether Drizzle, Prisma or Kysely pays off or the migration is too large. Do not modify files; report first.",
		},
	},
	{
		names: []string{"chalk"},
		note: Note{
			ID:             "chalk-picocolors",
			Category:       "CLI bundle note",
			Title:          "Smaller colour helpers exist",
			Suggested:      "picocolors, yoctocolors or kleur",
			Reason:         "Tiny CLI colour libraries cover the common case with less package weight.",
			Confidence:     "medium",
			Effort:         "trivial",
			WhenToIgnore:   "Keep chalk when its fluent styling API is used heavily and size is irrelevant.",
			Recommendation: "For small CLIs, picocolors gives colour output with much less package weight.",
			Prompt:         "Assess whether chalk is worth keeping: count the styling APIs used and the bundle context (CLI vs library), and recommend picocolors, yoctocolors, kleur or keeping it. Do not modify files; report first.",
		},
	},
	{
		names: []string{"colors"},
		note: Note{
			ID:             "colors-protestware-history",
			Category:       "Supply-chain caution",
			Title:          "colors has avoidable surprises",
			Suggested:      "picocolors or chalk",
			Reason:         "colors has a protestware history and mutates String prototypes.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Almost never for direct app dependencies.",
			Recommendation: "colors has a history of avoidable surprises; a focused colour helper is safer.",
			Prompt:         "Assess removing colors: find which version is pinned, list every import including String prototype mutations it relies on, and recommend the picocolors or chalk replacement with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"inquirer"},
		note: Note{
			ID:             "inquirer-modern-prompts",
			Category:       "CLI UX",
			Title:          "Modern CLI prompt packages are available",
			Suggested:      "@inquirer/prompts or @clack/prompts",
			Reason:         "The prompt ecosystem has split into focused modern packages.",
			Confidence:     "medium",
			Effort:         "small",
			WhenToIgnore:   "Classic Inquirer prompts that work and are not user-facing enough can stay.",
			Recommendation: "For new CLI prompts, Clack or @inquirer/prompts are newer options.",
			Prompt:         "Assess the inquirer usage: list the prompt types and flows in use, note whether the CLI UX is user-facing enough to matter, and recommend @inquirer/prompts or @clack/prompts for new work. Do not modify files; report first.",
		},
	},
	{
		names: []string{"shelljs"},
		note: Note{
			ID:             "shelljs-execa-zx",
			Category:       "CLI tooling",
			Title:          "Subprocess helpers have improved",
			Suggested:      "execa, zx, or node:child_process",
			Reason:         "Modern subprocess helpers are easier to type and test.",
			Confidence:     "medium",
			Effort:         "medium",
			WhenToIgnore:   "Private synchronous shell scripts that are stable can wait.",
			Recommendation: "execa or zx usually make subprocess code easier to type and test.",
			Prompt:         "Assess the shelljs usage: list every shell command invoked, classify stable private scripts versus typed/tested code paths, and recommend execa, zx, or node:child_process where it pays. Do not modify files; report first.",
		},
	},
	{
		names: []string{"react-scripts", "create-react-app"},
		note: Note{
			ID:             "react-scripts-sunset",
			Category:       "Deprecated",
			Title:          "Create React App is deprecated",
			Suggested:      "Vite, Next.js, Parcel, or RSbuild",
			Reason:         "The React team deprecated Create React App in February 2025 and recommends a framework or build tool.",
			Confidence:     "high",
			Effort:         "large",
			WhenToIgnore:   "Frozen apps with no planned feature work can wait for the next migration window.",
			Recommendation: "Create React App is deprecated; plan the move to a framework or Vite when the app is next touched.",
			Prompt:         "Plan the Create React App exit: inventory the react-scripts features in use (env handling, proxy, tests), recommend Next.js, Vite, Parcel, or RSbuild per the app's shape, and outline the migration order. Do not modify files; report first.",
		},
	},
	{
		names: []string{"react-test-renderer"},
		note: Note{
			ID:             "react-test-renderer-deprecated",
			Category:       "Deprecated",
			Title:          "react-test-renderer is deprecated",
			Suggested:      "@testing-library/react or @testing-library/react-native",
			Reason:         "React 19 deprecates the test renderer and recommends modern testing libraries.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Legacy suites scheduled for rewrite elsewhere can wait; React 16-18 apps are unaffected.",
			Recommendation: "react-test-renderer is deprecated; Testing Library is the supported path.",
			Prompt:         "Assess the react-test-renderer usage: count test files and which use shallow rendering, and recommend the @testing-library/react migration order for the suites that matter most. Do not modify files; report first.",
		},
	},
	{
		names: []string{"protractor"},
		note: Note{
			ID:             "protractor-retired",
			Category:       "Legacy tooling",
			Title:          "Protractor is retired",
			Suggested:      "Playwright or Cypress",
			Reason:         "The Angular team ended Protractor development and recommends modern e2e tools.",
			Confidence:     "high",
			Effort:         "large",
			WhenToIgnore:   "Frozen e2e suites pending a planned migration can wait.",
			Recommendation: "Protractor is retired; Playwright or Cypress are the maintained e2e choices.",
			Prompt:         "Plan the Protractor exit: inventory the specs, waits, and browser configuration, recommend Playwright or Cypress per suite, and outline the migration order with the riskiest flows first. Do not modify files; report first.",
		},
	},
	{
		names: []string{"angular"},
		note: Note{
			ID:             "angularjs-end-of-life",
			Category:       "End of life",
			Title:          "AngularJS is end-of-life",
			Suggested:      "modern Angular or another framework",
			Reason:         "Google ended AngularJS (v1) long-term support in January 2022.",
			Confidence:     "high",
			Effort:         "large",
			WhenToIgnore:   "Only legacy archives that will not receive changes can stay as they are.",
			Recommendation: "AngularJS is end-of-life; budget a real migration for anything still receiving changes.",
			Prompt:         "Assess the AngularJS exposure: confirm the version and how much of the app depends on it, note any AngularJS-to-Angular hybrid setup, and recommend a modernisation plan or archiving it. Do not modify files; report first.",
		},
	},
	{
		names: []string{"jquery"},
		note: Note{
			ID:             "jquery-modern-dom",
			Category:       "Legacy tooling",
			Title:          "jQuery may be legacy weight",
			Suggested:      "native DOM APIs, fetch, or the framework's own tooling",
			Reason:         "Modern platforms cover most of what jQuery was added for.",
			Confidence:     "high",
			Effort:         "large",
			WhenToIgnore:   "Plugins and admin pages that depend on jQuery can wait; removal is a migration.",
			Recommendation: "jQuery is legacy weight in most modern stacks; removal is a real migration.",
			Prompt:         "Assess the jQuery footprint: count usages, separate plugin reliance from plain DOM helpers with native equivalents, and recommend whether removal is worth a migration or should wait. Do not modify files; report first.",
		},
	},
	{
		names: []string{"react-router-dom"},
		note: Note{
			ID:             "react-router-dom-v7",
			Category:       "Renamed package",
			Title:          "v7 folds routing into react-router",
			Suggested:      "react-router",
			Reason:         "React Router v7 consolidated the packages; the dom package remains a compatibility re-export.",
			Confidence:     "medium",
			Effort:         "small",
			WhenToIgnore:   "v6 installs and re-exports keep working; migrate imports at your own pace.",
			Recommendation: "New route work should import from react-router; the dom name is a compatibility shim.",
			Prompt:         "Assess the react-router-dom usage: check the installed React Router version, list imports that could move to the single react-router package, and recommend the import migration steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"@material-ui/core", "@material-ui/icons", "@material-ui/styles"},
		note: Note{
			ID:             "material-ui-mui-rename",
			Category:       "Renamed package",
			Title:          "Material UI moved to the @mui scope",
			Suggested:      "@mui/material and friends",
			Reason:         "The v5 release renamed the packages; @material-ui is the v4 line.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "v4 apps mid-migration should plan the @mui move as part of the v5 upgrade.",
			Recommendation: "Material UI lives under @mui now; @material-ui is the older v4 line.",
			Prompt:         "Assess the @material-ui usage: confirm the v4 vs v5 state, list the components and theme APIs in play, and recommend the @mui migration steps as part of the v5 upgrade. Do not modify files; report first.",
		},
	},
	{
		names: []string{"react-apollo"},
		note: Note{
			ID:             "react-apollo-client-rename",
			Category:       "Renamed package",
			Title:          "react-apollo became @apollo/client",
			Suggested:      "@apollo/client",
			Reason:         "Apollo renamed the package for the 3.0 release.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Almost never for direct dependencies.",
			Recommendation: "The Apollo Client 3 package is @apollo/client.",
			Prompt:         "Assess the react-apollo to @apollo/client switch: list every import and hook used, note Apollo Client 3 API differences to expect, and recommend the exact migration steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"apollo-server", "apollo-server-express", "apollo-boost"},
		note: Note{
			ID:             "apollo-server-v4",
			Category:       "Deprecated",
			Title:          "apollo-server is the old line",
			Suggested:      "@apollo/server",
			Reason:         "Apollo Server 4 moved to the @apollo/server package; the old names are deprecated.",
			Confidence:     "high",
			Effort:         "medium",
			WhenToIgnore:   "Frozen GraphQL services can wait for the next planned server change.",
			Recommendation: "apollo-server is the old package name; @apollo/server is the maintained v4 line.",
			Prompt:         "Assess the apollo-server usage: note the installed major, list the plugins and middleware wiring, and recommend the @apollo/server v4 migration steps when the service is next touched. Do not modify files; report first.",
		},
	},
	{
		names: []string{"node-uuid"},
		note: Note{
			ID:             "node-uuid-renamed",
			Category:       "Renamed package",
			Title:          "node-uuid is the retired uuid name",
			Suggested:      "uuid or crypto.randomUUID()",
			Reason:         "The package was renamed to uuid years ago and node-uuid is long deprecated.",
			Confidence:     "high",
			Effort:         "trivial",
			WhenToIgnore:   "Almost never.",
			Recommendation: "node-uuid is the retired name; use uuid or the built-in randomUUID.",
			Prompt:         "Assess replacing the retired node-uuid package: list every import, confirm the uuid or crypto.randomUUID replacement covers each call, and recommend the exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"querystring"},
		note: Note{
			ID:             "legacy-querystring-urlsearchparams",
			Category:       "Built-in available",
			Title:          "The legacy querystring module is retired",
			Suggested:      "URLSearchParams or the WHATWG URL API",
			Reason:         "node:querystring is legacy status and the npm shim adds nothing new.",
			Confidence:     "medium",
			Effort:         "small",
			WhenToIgnore:   "Legacy code that depends on its exact escape semantics can wait.",
			Recommendation: "URLSearchParams covers parsing and stringifying without the legacy module.",
			Prompt:         "Assess the querystring usage: list parse and stringify call sites, flag any that rely on its exact escaping semantics, and recommend the URLSearchParams or WHATWG URL replacement. Do not modify files; report first.",
		},
	},
	{
		names: []string{"md5", "sha1", "node-forge"},
		note: Note{
			ID:             "weak-hash-libs",
			Category:       "Security-sensitive code",
			Title:          "Use the platform crypto for hashing",
			Suggested:      "node:crypto, Web Crypto, or @noble/hashes",
			Reason:         "The small hash packages are unmaintained or weaker around modern practice; node-forge has a CVE history.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Checksums for non-adversarial use like cache keys are fine; keep it away from passwords or signatures.",
			Recommendation: "Hashing belongs on node:crypto or Web Crypto; the tiny hash packages are for legacy compatibility.",
			Prompt:         "Assess this hash library's usage: classify every call as adversarial security work versus non-adversarial checksums, and recommend node:crypto or Web Crypto replacements for anything security-sensitive. Do not modify files; report first.",
		},
	},
	{
		names: []string{"uglify-js", "uglify-es", "uglifyjs-webpack-plugin"},
		note: Note{
			ID:             "uglify-retired",
			Category:       "Legacy tooling",
			Title:          "UglifyJS is retired tooling",
			Suggested:      "terser or esbuild",
			Reason:         "UglifyJS never fully supported modern ES and the ecosystem moved to terser.",
			Confidence:     "high",
			Effort:         "small",
			WhenToIgnore:   "Ancient locked builds; check the minifier setting before touching anything.",
			Recommendation: "UglifyJS is retired; terser or esbuild minify modern JavaScript.",
			Prompt:         "Assess the UglifyJS usage: find where it is configured as the minifier, note any modern syntax it would mishandle, and recommend the terser or esbuild swap with exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"nanoid"},
		note: Note{
			ID:             "nanoid-randomuuid",
			Category:       "Contextual alternative",
			Title:          "Random UUIDs may be enough",
			Suggested:      "crypto.randomUUID() where UUIDs fit",
			Reason:         "Node and browsers generate random UUIDs natively; keep nanoid if you need shorter IDs.",
			Confidence:     "medium",
			Effort:         "trivial",
			WhenToIgnore:   "Keep nanoid for short, URL-friendly IDs or non-crypto identifiers where UUIDs are too long.",
			Recommendation: "If every ID is a UUID, crypto.randomUUID() removes the dependency.",
			Prompt:         "Assess the nanoid usage: classify each call as UUID-appropriate versus short/friendly-id-appropriate, and recommend crypto.randomUUID() where UUIDs fit with the exact steps. Do not modify files; report first.",
		},
	},
	{
		names: []string{"nyc"},
		note: Note{
			ID:             "nyc-runner-coverage",
			Category:       "Dev loop",
			Title:          "Coverage may be built into your test runner",
			Suggested:      "vitest --coverage or jest --coverage",
			Reason:         "Modern test runners produce V8 or Istanbul coverage natively.",
			Confidence:     "medium",
			Effort:         "trivial",
			WhenToIgnore:   "Standalone coverage pipelines or tools that require nyc instrumentation can keep it.",
			Recommendation: "If the test runner supports coverage natively, nyc may be redundant.",
			Prompt:         "Assess whether nyc is redundant: check which test runner and coverage provider the project uses, and recommend the built-in coverage flags or retention with exact steps. Do not modify files; report first.",
		},
	},
}
