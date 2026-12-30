package desktop

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/analyzer"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/guidance"
	"github.com/howells/monogrove/internal/registry"
	"github.com/howells/monogrove/internal/scanner"
	"github.com/howells/monogrove/internal/updater"
	"golang.org/x/mod/semver"
)

// PromptTask is what the prompt asks an agent to do.
type PromptTask string

const (
	PromptUpdate      PromptTask = "update"
	PromptInvestigate PromptTask = "investigate"
)

// PromptRequest chooses what a prompt covers. Projects and instructions are
// chosen by leaving some out, so that adding a package brings all of its own.
type PromptRequest struct {
	Task               PromptTask     `json:"task"`
	Strategy           UpdateStrategy `json:"strategy"`
	Packages           []string       `json:"packages"`
	ExceptProjects     []string       `json:"exceptProjects"`
	ExceptInstructions []string       `json:"exceptInstructions"`
	AddedInstructions  []string       `json:"addedInstructions"`
}

// Prompt is a prompt to paste into a coding agent, and the choices behind it.
//
// Its text has only names, folders, versions and Monogrove's own words. Nothing a
// package's publisher wrote goes in, because an agent could take it as an order.
type Prompt struct {
	// Packages lists every package the task could cover, most used first.
	Packages []PromptPackage `json:"packages"`
	// Projects lists the ones that use the chosen packages, or any of them when
	// none is chosen.
	Projects     []PromptProject     `json:"projects"`
	Title        string              `json:"title"`
	Scope        string              `json:"scope"`
	Folders      []PromptFolder      `json:"folders"`
	Instructions []PromptInstruction `json:"instructions"`
	Ending       string              `json:"ending"`
	// Text is the whole prompt, or empty when nothing is chosen.
	Text string `json:"text"`
}

type PromptPackage struct {
	Name string `json:"name"`
	// Severity is the size of the largest change, or the rating of the worst
	// advisory in a security fix.
	Severity string `json:"severity"`
	Projects int    `json:"projects"`
}

type PromptProject struct {
	Name    string `json:"name"`
	Changes int    `json:"changes"`
}

type PromptFolder struct {
	Path    string         `json:"path"`
	Changes []PromptChange `json:"changes"`
}

type PromptChange struct {
	Package  string   `json:"package"`
	Projects []string `json:"projects"`
	Versions string   `json:"versions"`
	Note     string   `json:"note,omitempty"`

	folder   string
	to       string
	severity string
	major    bool
	indirect bool
}

type PromptInstruction struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Included bool   `json:"included"`
}

// WritePrompt writes a prompt for the packages and projects chosen from the last
// scan. The versions are the ones a dry run with the same strategy would install.
func (s *Service) WritePrompt(ctx context.Context, req PromptRequest) (_ *Prompt, err error) {
	defer func() { err = explained(err) }()
	if req.Task != PromptUpdate && req.Task != PromptInvestigate {
		return nil, fmt.Errorf("unknown prompt task %q", req.Task)
	}
	if req.Strategy != StrategySuggested {
		req.Strategy = normalizeUpdateStrategy(req.Strategy)
	}
	result, err := s.ensureLoaded(ctx)
	if err != nil {
		return nil, err
	}
	return newPrompt(req, promptChanges(result, req.Task, req.Strategy), guidedPackages(result)), nil
}

// newPrompt selects from the changes and writes the text.
func newPrompt(req PromptRequest, changes []PromptChange, notes map[string][]guidance.Note) *Prompt {
	chosen, except := setOf(req.Packages), setOf(req.ExceptProjects)
	prompt := &Prompt{
		Packages: promptPackages(changes),
		Folders:  []PromptFolder{}, Instructions: []PromptInstruction{},
	}

	projects := map[string]int{}
	selected := []PromptChange{}
	for _, change := range changes {
		if len(chosen) > 0 && !chosen[change.Package] {
			continue
		}
		var leftOut []string
		for _, project := range change.Projects {
			projects[project]++
			if except[project] {
				leftOut = append(leftOut, project)
			}
		}
		if len(leftOut) < len(change.Projects) && chosen[change.Package] {
			if len(leftOut) > 0 { // only a catalog entry has more than one project
				change.Note += ", also used by " + nameSome(leftOut)
			}
			selected = append(selected, change)
		}
	}
	prompt.Projects = make([]PromptProject, 0, len(projects))
	covered := 0
	for name, count := range projects {
		prompt.Projects = append(prompt.Projects, PromptProject{Name: name, Changes: count})
		if !except[name] {
			covered++
		}
	}
	slices.SortFunc(prompt.Projects, func(a, b PromptProject) int { return cmp.Compare(a.Name, b.Name) })
	if len(selected) == 0 {
		return prompt
	}

	slices.SortStableFunc(selected, func(a, b PromptChange) int {
		return cmp.Or(cmp.Compare(a.folder, b.folder), cmp.Compare(a.Package, b.Package), cmp.Compare(a.Versions, b.Versions))
	})
	for _, change := range selected {
		if last := len(prompt.Folders) - 1; last >= 0 && prompt.Folders[last].Path == change.folder {
			prompt.Folders[last].Changes = append(prompt.Folders[last].Changes, change)
			continue
		}
		prompt.Folders = append(prompt.Folders, PromptFolder{Path: change.folder, Changes: []PromptChange{change}})
	}

	prompt.Title = promptTitle(req, selected, covered)
	prompt.Instructions = promptInstructions(req, selected, notes)
	if req.Task == PromptUpdate {
		prompt.Scope = "Change only these packages, to these versions, with each project's own package manager."
		prompt.Ending = "Finish with a list of what changed, what failed and what you skipped."
	} else {
		prompt.Scope = "Don't change any files."
		prompt.Ending = "Finish with a recommendation for each project: change now, wait or skip."
	}
	prompt.Text = promptText(prompt)
	return prompt
}

func promptTitle(req PromptRequest, selected []PromptChange, projects int) string {
	names, versions := map[string]bool{}, map[string]bool{}
	for _, change := range selected {
		names[change.Package] = true
		versions[change.to] = true
	}
	verb, subject := "Update", fmt.Sprintf("%d npm packages", len(names))
	switch {
	case req.Task == PromptInvestigate:
		verb = "Investigate"
	case req.Strategy == StrategySecurity:
		verb = "Fix the known vulnerabilities in"
	}
	if len(names) == 1 {
		subject = selected[0].Package
		if len(versions) == 1 && selected[0].to != "" {
			if req.Task == PromptUpdate && req.Strategy != StrategySecurity {
				subject += " to"
			}
			if req.Task == PromptInvestigate || req.Strategy != StrategySecurity {
				subject += " " + selected[0].to
			}
		}
	}
	noun := "projects"
	if projects == 1 {
		noun = "project"
	}
	return fmt.Sprintf("%s %s in %d %s.", verb, subject, projects, noun)
}

// promptInstructions lists the standard instructions that apply to what is
// selected, then the user's own.
func promptInstructions(req PromptRequest, selected []PromptChange, notes map[string][]guidance.Note) []PromptInstruction {
	upgrades := slices.ContainsFunc(selected, func(c PromptChange) bool { return c.to != "" })
	majors := slices.ContainsFunc(selected, func(c PromptChange) bool { return c.major })
	indirect := slices.ContainsFunc(selected, func(c PromptChange) bool { return c.indirect })

	except := setOf(req.ExceptInstructions)
	list := []PromptInstruction{}
	add := func(applies bool, id, text string) {
		if applies {
			list = append(list, PromptInstruction{ID: id, Text: text, Included: !except[id]})
		}
	}
	if req.Task == PromptUpdate {
		add(true, "clean", "Skip any project with uncommitted changes to package.json or the lockfile.")
		add(indirect, "indirect", "Where another package installs it, update that package first, and only add an override if that isn't enough.")
		add(majors, "breaking", "Read the release notes for each major version and fix the code it breaks.")
		add(true, "verify", "Run each project's type check, tests and build.")
		add(true, "commit", "Commit each project separately.")
		add(true, "push", "Don't push anything.")
	} else {
		add(slices.ContainsFunc(selected, func(c PromptChange) bool { return isRating(c.severity) }), "reach", "Check whether each project's code reaches the vulnerable part.")
		add(upgrades, "changes", "List the breaking changes that affect each project's code.")
		add(upgrades, "tests", "Say which breakages the tests would catch.")
		add(upgrades, "together", "Name any other packages that have to move at the same time.")
		seen := map[string]bool{}
		for _, change := range selected {
			for _, note := range notes[change.Package] {
				id := "replace:" + note.ID + ":" + change.Package
				add(!seen[id], id, "For "+change.Package+", "+strings.ToLower(note.Prompt[:1])+note.Prompt[1:])
				seen[id] = true
			}
		}
		add(true, "effort", "Estimate how long each project would take.")
	}
	for _, text := range req.AddedInstructions {
		if text = oneLine(text); text != "" {
			add(true, "added:"+text, text)
		}
	}
	return list
}

func promptText(prompt *Prompt) string {
	var text strings.Builder
	fmt.Fprintf(&text, "%s\n%s\n", prompt.Title, prompt.Scope)
	for _, folder := range prompt.Folders {
		fmt.Fprintf(&text, "\n%s\n", folder.Path)
		for _, change := range folder.Changes {
			fmt.Fprintf(&text, "- %s %s", change.Package, change.Versions)
			if change.Note != "" {
				fmt.Fprintf(&text, " (%s)", change.Note)
			}
			text.WriteString("\n")
		}
	}
	heading := "\nInstructions:\n"
	for _, instruction := range prompt.Instructions {
		if instruction.Included {
			fmt.Fprintf(&text, "%s- %s\n", heading, instruction.Text)
			heading = ""
		}
	}
	fmt.Fprintf(&text, "\n%s\n", prompt.Ending)
	return text.String()
}

func promptPackages(changes []PromptChange) []PromptPackage {
	index := map[string]int{}
	users := map[string]map[string]bool{}
	packages := []PromptPackage{}
	for _, change := range changes {
		i, seen := index[change.Package]
		if !seen {
			i = len(packages)
			index[change.Package] = i
			users[change.Package] = map[string]bool{}
			packages = append(packages, PromptPackage{Name: change.Package, Severity: change.severity})
		}
		if urgency(change.severity) > urgency(packages[i].Severity) {
			packages[i].Severity = change.severity
		}
		for _, project := range change.Projects {
			users[change.Package][project] = true
		}
	}
	for i := range packages {
		packages[i].Projects = len(users[packages[i].Name])
	}
	slices.SortFunc(packages, func(a, b PromptPackage) int {
		return cmp.Or(cmp.Compare(b.Projects, a.Projects), cmp.Compare(a.Name, b.Name))
	})
	return packages
}

// isRating reports whether a severity is an advisory's rating, which is in
// capitals, and not the size of a version change.
func isRating(severity string) bool { return severity != "" && severity == strings.ToUpper(severity) }

// urgency orders severities, with every security problem above every other update.
func urgency(severity string) int {
	if isRating(severity) {
		return 10 + advisory.Severity(severity).Rank()
	}
	return severityRank(severity)
}

// promptChanges lists what the task could cover. An investigation also covers
// vulnerable packages with no fix, and up-to-date ones there is guidance on.
func promptChanges(result *groveapp.LoadResult, task PromptTask, strategy UpdateStrategy) []PromptChange {
	switch strategy {
	case StrategySecurity:
		return securityChanges(result.Findings, task)
	case StrategySuggested:
		return suggestedChanges(result, task)
	}
	guided := map[string][]guidance.Note{}
	if task == PromptInvestigate {
		guided = guidedPackages(result)
	}
	changes := []PromptChange{}
	index := map[string]int{}
	for _, project := range result.Scan.Projects {
		for _, dep := range project.Dependencies {
			outdated := dep.Severity > scanner.Current
			if (!outdated && guided[dep.Name] == nil) || dep.Unpublished || updater.ValidatePackageName(dep.Name) != nil {
				continue
			}
			to := ""
			if outdated {
				to = promptVersion(dep, result.RegistryData[dep.RegistryPackageName()], strategy)
			}
			if to == "" && guided[dep.Name] == nil {
				continue
			}
			change := PromptChange{Package: dep.Name, to: to, folder: promptPath(project.Path), severity: scanner.Current.String()}
			from := dep.Current // a manifest range when there is no lockfile
			var notes []string
			if dep.RegistryName != "" && dep.RegistryName != dep.Name && updater.ValidatePackageName(dep.RegistryName) == nil {
				notes = append(notes, "an alias of "+dep.RegistryName)
			}
			if dep.IsCatalog {
				change.folder = promptPath(catalogRootFor(project))
				notes = append(notes, "in the pnpm catalog")
				if dep.CatalogName != "" {
					notes[len(notes)-1] = fmt.Sprintf("in the pnpm catalog %q", dep.CatalogName)
				}
			}
			if to != "" {
				drift := analyzer.ClassifySeverity(from, to)
				change.severity, change.major = drift.String(), drift == scanner.Major
			}
			change.Versions = versionChange(from, to)
			change.Note = oneLine(strings.Join(notes, ", "))
			key := strings.Join([]string{change.folder, change.Package, change.Versions, change.Note}, "\x00")
			if i, seen := index[key]; seen {
				if !slices.Contains(changes[i].Projects, project.Name) {
					changes[i].Projects = append(changes[i].Projects, project.Name)
				}
				continue
			}
			index[key] = len(changes)
			change.Projects = []string{project.Name}
			changes = append(changes, change)
		}
	}
	return changes
}

// suggestedChanges fixes what is vulnerable and takes everything else to its
// latest version.
func suggestedChanges(result *groveapp.LoadResult, task PromptTask) []PromptChange {
	type use struct{ pkg, project string }
	vulnerable := map[use]bool{}
	for _, finding := range result.Findings {
		for _, node := range finding.Instances {
			vulnerable[use{finding.Package, node.Project}] = true
		}
	}
	rest := slices.DeleteFunc(promptChanges(result, task, StrategyLatest), func(change PromptChange) bool {
		// A catalog entry can only go to one version.
		return slices.ContainsFunc(change.Projects, func(project string) bool { return vulnerable[use{change.Package, project}] })
	})
	return append(securityChanges(result.Findings, task), rest...)
}

func securityChanges(findings []groveapp.Finding, task PromptTask) []PromptChange {
	changes := []PromptChange{}
	for _, finding := range findings {
		to := nearestFix(finding)
		if (to == "" && task == PromptUpdate) || updater.ValidatePackageName(finding.Package) != nil {
			continue
		}
		var ids []string
		for _, known := range finding.Advisories {
			if id := oneLine(known.ID); id != "" && !strings.ContainsAny(id, " ,()") {
				ids = append(ids, id)
			}
		}
		// Each project's shortest route says which package to update.
		shortest := map[string]scanner.ResolvedNode{}
		order := []string{}
		for _, node := range finding.Instances {
			known, seen := shortest[node.ProjectPath]
			if !seen {
				order = append(order, node.ProjectPath)
			}
			if !seen || len(node.Path) < len(known.Path) {
				shortest[node.ProjectPath] = node
			}
		}
		for _, path := range order {
			node := shortest[path]
			var notes []string
			if len(node.Path) > 1 {
				notes = append(notes, "installed by "+packageInStep(node.Path[len(node.Path)-2]))
			}
			changes = append(changes, PromptChange{
				Package: finding.Package, Projects: []string{node.Project}, folder: promptPath(path),
				Versions: versionChange(finding.Version, to), Note: oneLine(strings.Join(append(notes, ids...), ", ")),
				to: to, severity: cmp.Or(finding.Severity, "UNRATED"), indirect: len(node.Path) > 1,
				major: analyzer.ClassifySeverity(finding.Version, to) == scanner.Major,
			})
		}
	}
	return changes
}

// nearestFix prefers a fix that shouldn't break anything.
func nearestFix(finding groveapp.Finding) string {
	for _, version := range finding.FixedIn {
		if compatibleLine(finding.Version, version) {
			return version
		}
	}
	for _, version := range finding.FixedIn {
		if isVersion(version) {
			return version
		}
	}
	return ""
}

// packageInStep returns the name in a step of a dependency path: "name@version",
// or "workspace:folder" for a package in the same monorepo.
func packageInStep(step string) string {
	step = strings.TrimPrefix(step, "workspace:")
	if at := strings.LastIndex(step, "@"); at > 0 {
		return step[:at]
	}
	return step
}

func guidedPackages(result *groveapp.LoadResult) map[string][]guidance.Note {
	notes := map[string][]guidance.Note{}
	for _, spread := range result.Spreads {
		if len(spread.Guidance) > 0 {
			notes[spread.Name] = spread.Guidance
		}
	}
	return notes
}

// promptVersion returns the version a dry run would lead to, or nothing.
func promptVersion(dep scanner.Dependency, info *registry.PackageInfo, strategy UpdateStrategy) string {
	version := ""
	if strategy == StrategyCurrentRange {
		wanted := dep.Range
		if dep.IsCatalog {
			wanted = dep.CatalogRange
		}
		version = newestInRange(wanted, dep.Current, info)
	} else {
		version = resolveTargetVersion(dep, info, strategy)
	}
	// Registries can name a version anything, so only a real one is repeated.
	if !isVersion(version) {
		return ""
	}
	return version
}

func versionChange(from, to string) string {
	switch {
	case to == "":
		return from
	case !isVersion(from):
		return "to " + to
	default:
		return from + " to " + to
	}
}

func isVersion(version string) bool { return semver.IsValid("v" + version) }

// promptPath writes ~ for the home folder, which also keeps the user's account
// name out of what they paste.
func promptPath(path string) string { return oneLine(HomePath(path)) }

// oneLine keeps a name from starting a new line, and so a new instruction.
func oneLine(text string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsGraphic(r) {
			return r
		}
		return ' '
	}, text))
}

// nameSome names up to three projects and counts the rest.
func nameSome(projects []string) string {
	names := make([]string, 0, 3)
	for _, project := range projects[:min(3, len(projects))] {
		names = append(names, oneLine(project))
	}
	list := strings.Join(names, ", ")
	if more := len(projects) - len(names); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}

func setOf(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}
