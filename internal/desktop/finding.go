package desktop

import (
	"sort"

	"github.com/howells/monogrove/internal/advisory"
	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/scanner"
)

// SecurityFinding is a finding as the app shows it. Every route to a package
// can run to tens of thousands, so each project carries its shortest one.
type SecurityFinding struct {
	Package    string              `json:"package"`
	Version    string              `json:"version"`
	Severity   string              `json:"severity"`
	Advisories []advisory.Advisory `json:"advisories"`
	FixedIn    []string            `json:"fixedIn"`
	Installs   int                 `json:"installs"`
	Exposures  []Exposure          `json:"exposures"`
	Check      scanner.Check       `json:"check"`
}

// Exposure is how one project comes to have the package.
type Exposure struct {
	Project     string   `json:"project"`
	Path        []string `json:"path"`
	OtherRoutes int      `json:"otherRoutes"`
}

func securityFindings(findings []groveapp.Finding) []SecurityFinding {
	result := make([]SecurityFinding, 0, len(findings))
	for _, finding := range findings {
		installs := map[string]bool{}
		projects := map[string]int{}
		exposures := []Exposure{}
		for _, node := range finding.Instances {
			installs[node.Lockfile+"\x00"+node.Instance] = true
			i, seen := projects[node.ProjectPath]
			if !seen {
				projects[node.ProjectPath] = len(exposures)
				exposures = append(exposures, Exposure{Project: node.Project, Path: node.Path})
				continue
			}
			exposures[i].OtherRoutes++
			if len(node.Path) < len(exposures[i].Path) {
				exposures[i].Path = node.Path
			}
		}
		sort.Slice(exposures, func(i, j int) bool { return exposures[i].Project < exposures[j].Project })
		result = append(result, SecurityFinding{
			Package: finding.Package, Version: finding.Version, Severity: finding.Severity,
			Advisories: finding.Advisories, FixedIn: finding.FixedIn,
			Installs: len(installs), Exposures: exposures, Check: finding.Check,
		})
	}
	return result
}
