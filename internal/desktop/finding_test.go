package desktop

import (
	"testing"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/scanner"
)

func TestSecurityFindingsCarryOneShortestRoutePerProject(t *testing.T) {
	node := func(project, instance string, path ...string) scanner.ResolvedNode {
		return scanner.ResolvedNode{Project: project, ProjectPath: "/" + project, Lockfile: "/lock", Instance: instance, Path: path}
	}
	got := securityFindings([]groveapp.Finding{{Package: "lib", Instances: []scanner.ResolvedNode{
		node("web", "lib", "a@1", "b@1", "lib@1"),
		node("web", "lib", "c@1", "lib@1"),
		node("web", "c/lib", "a@1", "d@1", "lib@1"),
		node("api", "lib", "lib@1"),
	}}})[0]
	if got.Installs != 2 || len(got.Exposures) != 2 {
		t.Fatalf("finding = %+v", got)
	}
	if api, web := got.Exposures[0], got.Exposures[1]; api.Project != "api" || api.OtherRoutes != 0 || web.OtherRoutes != 2 || len(web.Path) != 2 {
		t.Fatalf("exposures = %+v", got.Exposures)
	}
}
