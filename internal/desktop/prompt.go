package desktop

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/howells/monogrove/internal/advisory"
	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/guidance"
	"golang.org/x/mod/semver"
)

// PromptTask is what the prompt asks an agent to do.
type PromptTask string

const (
	PromptUpdate      PromptTask = "update"
	PromptInvestigate PromptTask = "investigate"
)

// PromptRequest chooses what a prompt covers. A project is a Git checkout, given
// by its folder. Projects are chosen by leaving some out, so that adding a package
// brings all of its own.
type PromptRequest struct {
	Task     PromptTask     `json:"task"`
	Strategy UpdateStrategy `json:"strategy"`
	Packages []string       `json:"packages"`
	// Projects are the only ones to choose from. Nil is every project.
	Projects       []string `json:"projects,omitempty"`
	ExceptProjects []string `json:"exceptProjects"`
	// Instructions says which of the standard ones were added or taken out, by ID.
	Instructions    map[string]bool `json:"instructions"`
	OwnInstructions []string        `json:"ownInstructions"`
}

// Prompt is a prompt to paste into a coding agent, and the choices behind it.
//
// Its text has only names, folders, versions and Monogrove's own words. Nothing a
// package's publisher wrote goes in, because an agent could take it as an order.
type Prompt struct {
	// Packages lists every package the task could cover, by name.
	Packages []PromptPackage `json:"packages"`
	// Projects lists the ones that use the chosen packages.
	Projects []PromptProject `json:"projects"`
	Title    string          `json:"title"`
	Folders  []PromptFolder  `json:"folders"`
	// Heading goes above the instructions, and EndingHeading above the ending.
	Heading      string              `json:"heading"`
	Instructions []PromptInstruction `json:"instructions"`
	// Suggestions are the standard instructions that could be added.
	Suggestions   []PromptInstruction `json:"suggestions"`
	EndingHeading string              `json:"endingHeading"`
	Ending        string              `json:"ending"`
	// Text is the whole prompt in Markdown, or empty when nothing is chosen.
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
	Name string `json:"name"`
	Path string `json:"path"`
}

// PromptFolder is one project's changes, worst first.
type PromptFolder struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Folder is the path as the prompt writes it, with ~ for the home folder.
	Folder  string         `json:"folder"`
	Changes []PromptChange `json:"changes"`
}

// PromptChange has no To when no newer version is known, and no From without a
// lockfile to say.
type PromptChange struct {
	Package string `json:"package"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	// Note says where it is, or what installed it.
	Note string `json:"note,omitempty"`

	severity  string
	major     bool
	installer string
}

type PromptInstruction struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// IsOwn marks one the user wrote.
	IsOwn bool `json:"isOwn,omitempty"`
	// Replaces is the instruction that goes when this one is added.
	Replaces string `json:"replaces,omitempty"`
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
	prefs, err := config.LoadReviewPreferences()
	if err != nil {
		return nil, err
	}
	return newPrompt(req, promptUses(result, prefs, req.Task, req.Strategy), guidedPackages(result)), nil
}

// newPrompt selects from the uses and writes the text.
func newPrompt(req PromptRequest, uses []promptUse, notes map[string][]guidance.Note) *Prompt {
	chosen, within, except := setOf(req.Packages), setOf(req.Projects), setOf(req.ExceptProjects)
	uses = slices.DeleteFunc(uses, func(use promptUse) bool {
		return req.Projects != nil && !within[use.checkout] || use.skipped && !chosen[use.pkg]
	})
	prompt := &Prompt{
		Packages: promptPackages(uses), Projects: []PromptProject{}, Folders: []PromptFolder{},
		Instructions: []PromptInstruction{}, Suggestions: []PromptInstruction{},
	}
	uses = slices.DeleteFunc(uses, func(use promptUse) bool { return !chosen[use.pkg] })
	folders := promptFolders(uses, req.Task)
	for _, folder := range folders {
		prompt.Projects = append(prompt.Projects, PromptProject{Name: folder.Name, Path: folder.Path})
	}
	folders = slices.DeleteFunc(folders, func(folder PromptFolder) bool { return except[folder.Path] })
	if len(folders) == 0 {
		return prompt
	}
	prompt.Folders = folders
	prompt.Title = promptTitle(req.Task, folders)
	prompt.Heading, prompt.EndingHeading = "In each project", "When you finish"
	if len(folders) == 1 {
		prompt.Heading = "What to do"
	}
	prompt.Instructions, prompt.Suggestions = promptInstructions(req, folders, notes)
	prompt.Ending = promptEnding(req.Task, len(folders))
	prompt.Text = promptText(prompt)
	return prompt
}

func changesIn(folders []PromptFolder) []PromptChange {
	changes := []PromptChange{}
	for _, folder := range folders {
		changes = append(changes, folder.Changes...)
	}
	return changes
}

// onePackage returns the only package there is, and the only version it goes to.
func onePackage(changes []PromptChange) (name, to string) {
	name, to = changes[0].Package, changes[0].To
	for _, change := range changes {
		if change.Package != name {
			return "", ""
		}
		if change.To != to {
			to = ""
		}
	}
	return name, to
}

func promptTitle(task PromptTask, folders []PromptFolder) string {
	changes := changesIn(folders)
	verb, where := "Update", oneLine(folders[0].Name)
	if task == PromptInvestigate {
		verb = "Look into"
	}
	if len(folders) > 1 {
		where = fmt.Sprintf("%d projects", len(folders))
	}
	name, to := onePackage(changes)
	if name == "" {
		names := map[string]bool{}
		for _, change := range changes {
			names[change.Package] = true
		}
		return fmt.Sprintf("%s %d packages in %s", verb, len(names), where)
	}
	if to != "" && task == PromptUpdate {
		return fmt.Sprintf("%s %s to %s in %s", verb, name, to, where)
	}
	return fmt.Sprintf("%s %s in %s", verb, name, where)
}

// promptInstructions lists the instructions that apply to what is selected, then
// the user's own, and the ones that could be added.
func promptInstructions(req PromptRequest, folders []PromptFolder, notes map[string][]guidance.Note) (list, suggestions []PromptInstruction) {
	changes := changesIn(folders)
	list, suggestions = []PromptInstruction{}, []PromptInstruction{}
	included := func(id string, usually bool) bool {
		if chosen, ok := req.Instructions[id]; ok {
			return chosen
		}
		return usually
	}
	add := func(usually bool, id, replaces, text string) {
		if text == "" {
			return
		}
		if included(id, usually) {
			list = append(list, PromptInstruction{ID: id, Text: text})
		} else {
			suggestions = append(suggestions, PromptInstruction{ID: id, Text: text, Replaces: replaces})
		}
	}
	single, _ := onePackage(changes)
	if req.Task == PromptUpdate {
		clean := "Skip it if package.json or the lockfile has uncommitted changes."
		if len(folders) == 1 {
			clean = "Stop if package.json or the lockfile has uncommitted changes."
		}
		only, undo := "Update only this package, with the project's own package manager.", "undo the update"
		if single == "" {
			only, undo = "Update only these packages, one at a time, with the project's own package manager.", "undo that update"
		}
		add(true, "clean", "", clean)
		add(false, "branch", "", "Use a new branch.")
		add(true, "only", "", only)
		add(true, "indirect", "", indirectInstruction(changes))
		add(true, "breaking", "", breakingInstruction(changes))
		add(true, "verify", "", "Run the type check, tests and build. If one fails and you can't fix it, "+undo+".")
		replaces := ""
		if included("leave", true) {
			replaces = "leave"
		}
		if !included("commit", false) {
			add(true, "leave", "", "Leave the changes uncommitted.")
		}
		add(false, "commit", replaces, "Commit each update. Don't push.")
	} else {
		upgrades := slices.ContainsFunc(changes, func(c PromptChange) bool { return c.To != "" })
		add(true, "read-only", "", "Don't change any files.")
		if slices.ContainsFunc(changes, func(c PromptChange) bool { return isRating(c.severity) }) {
			add(true, "reach", "", "Check whether the code reaches the vulnerable part.")
		}
		if upgrades {
			add(true, "changes", "", "List the breaking changes that affect the code.")
			add(true, "tests", "", "Say which of them the tests would catch.")
			add(true, "together", "", "Name any other packages that have to move at the same time.")
		}
		seen := map[string]bool{}
		for _, change := range changes {
			for _, note := range notes[change.Package] {
				if id := "replace:" + note.ID + ":" + change.Package; !seen[id] {
					seen[id] = true
					add(true, id, "", "For "+change.Package+", "+strings.ToLower(note.Prompt[:1])+note.Prompt[1:])
				}
			}
		}
		add(true, "effort", "", "Estimate how long the work would take.")
	}
	for _, text := range req.OwnInstructions {
		if text = oneLine(text); text != "" {
			list = append(list, PromptInstruction{ID: "own:" + text, Text: text, IsOwn: true})
		}
	}
	return list, suggestions
}

// indirectInstruction says how to update a package that another one installs.
func indirectInstruction(changes []PromptChange) string {
	type pair struct{ pkg, installer string }
	pairs := map[pair]bool{}
	var one pair
	for _, change := range changes {
		if change.installer != "" {
			one = pair{change.Package, change.installer}
			pairs[one] = true
		}
	}
	switch len(pairs) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("%s comes with %s. Update %s, and override %s if that isn't enough.", one.pkg, one.installer, one.installer, one.pkg)
	}
	if name, _ := onePackage(changes); name != "" {
		return "Where another package installs it, update that package, and add an override if that isn't enough."
	}
	return "Where another package installs one of these, update that package, and add an override if that isn't enough."
}

// breakingInstruction names the major versions to read about when one package goes
// to one version, and otherwise asks for each.
func breakingInstruction(changes []PromptChange) string {
	major := func(version string) int {
		var number int
		_, _ = fmt.Sscanf(semver.Major("v"+version), "v%d", &number) // 0 for anything else
		return number
	}
	const each = "For each new major version, read the release notes and fix the code it breaks."
	var from []string
	others := false
	for _, change := range changes {
		switch {
		case !change.major:
			others = true
		case change.From == "":
			return each
		case !slices.Contains(from, change.From):
			from = append(from, change.From)
		}
	}
	if len(from) == 0 {
		return ""
	}
	slices.SortFunc(from, func(a, b string) int { return semver.Compare("v"+a, "v"+b) })
	_, to := onePackage(changes)
	first, last := major(from[0])+1, major(to)
	if to == "" || first > last {
		return each
	}
	versions, breaks := fmt.Sprintf("version %d", last), "it breaks"
	if first < last {
		versions, breaks = fmt.Sprintf("versions %d to %d", first, last), "they break"
	}
	read := fmt.Sprintf("read the release notes for %s and fix the code %s.", versions, breaks)
	switch {
	case !others:
		return "R" + read[1:]
	case len(from) > 3:
		return fmt.Sprintf("If it's on a version before %d, %s", last, read)
	}
	return fmt.Sprintf("If it's on %s, %s", strings.Join(from, " or "), read)
}

func promptEnding(task PromptTask, projects int) string {
	switch {
	case task == PromptUpdate:
		return "List what changed, what failed and what you skipped, with the reason."
	case projects == 1:
		return "Recommend changing it now, waiting or skipping it, with the reason."
	}
	return "Recommend changing each project now, waiting or skipping it, with the reason."
}

// promptText writes Markdown. A list for one package names the projects, and a
// list for one project names the packages.
func promptText(prompt *Prompt) string {
	var text strings.Builder
	fmt.Fprintf(&text, "# %s\n", prompt.Title)
	line := func(name string, change PromptChange) {
		text.WriteString("- " + code(name))
		if versions := versionChange(change); versions != "" {
			text.WriteString(" " + versions)
		}
		if change.Note != "" {
			fmt.Fprintf(&text, " (%s)", change.Note)
		}
		text.WriteString("\n")
	}
	name, _ := onePackage(changesIn(prompt.Folders))
	switch {
	case len(prompt.Folders) == 1:
		fmt.Fprintf(&text, "\n%s\n\n", code(prompt.Folders[0].Folder))
		for _, change := range prompt.Folders[0].Changes {
			line(change.Package, change)
		}
	case name != "":
		text.WriteString("\n")
		for _, folder := range prompt.Folders {
			for _, change := range folder.Changes {
				line(folder.Folder, change)
			}
		}
	default:
		for _, folder := range prompt.Folders {
			fmt.Fprintf(&text, "\n%s\n\n", code(folder.Folder))
			for _, change := range folder.Changes {
				line(change.Package, change)
			}
		}
	}
	if len(prompt.Instructions) > 0 {
		fmt.Fprintf(&text, "\n## %s\n\n", prompt.Heading)
		for i, instruction := range prompt.Instructions {
			fmt.Fprintf(&text, "%d. %s\n", i+1, instruction.Text)
		}
	}
	fmt.Fprintf(&text, "\n## %s\n\n%s\n", prompt.EndingHeading, prompt.Ending)
	return text.String()
}

func versionChange(change PromptChange) string {
	switch {
	case change.To == "":
		return change.From
	case change.From == "":
		return "to " + change.To
	}
	return change.From + " to " + change.To
}

// code marks a name as literal text, which also stops an @ from naming a person
// where the prompt is pasted.
func code(name string) string { return "`" + strings.ReplaceAll(name, "`", "'") + "`" }

func promptPackages(uses []promptUse) []PromptPackage {
	index := map[string]int{}
	users := map[string]map[string]bool{}
	packages := []PromptPackage{}
	for _, use := range uses {
		i, seen := index[use.pkg]
		if !seen {
			i = len(packages)
			index[use.pkg] = i
			users[use.pkg] = map[string]bool{}
			packages = append(packages, PromptPackage{Name: use.pkg, Severity: use.severity})
		}
		if urgency(use.severity) > urgency(packages[i].Severity) {
			packages[i].Severity = use.severity
		}
		users[use.pkg][use.checkout] = true
	}
	for i := range packages {
		packages[i].Projects = len(users[packages[i].Name])
	}
	slices.SortFunc(packages, func(a, b PromptPackage) int { return cmp.Compare(a.Name, b.Name) })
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

func setOf(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}
