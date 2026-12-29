package desktop

import (
	"context"
	"strings"
	"testing"

	groveapp "github.com/howells/monogrove/internal/app"
	"github.com/howells/monogrove/internal/scanner"
)

func TestInvestigationContainsOnlySelectedProjectEvidence(t *testing.T) {
	root := t.TempDir()
	s := NewService(root)
	s.last = &groveapp.LoadResult{
		Scan:     &scanner.ScanResult{Projects: []scanner.Project{{Name: "a", Path: root + "/a"}, {Name: "b", Path: root + "/b"}, {Name: "c", Path: root + "/c"}, {Name: "secret", Path: root + "/secret"}}},
		Findings: []groveapp.Finding{{Package: "lib", Instances: []scanner.ResolvedNode{{Project: "a", ProjectPath: root + "/a"}, {Project: "secret", ProjectPath: root + "/secret"}}}},
	}
	prompt, err := s.Investigate(context.Background(), InvestigationRequest{Package: "lib", Projects: []string{"a", "b", "c"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt.Prompt, "secret") {
		t.Fatal("unselected project leaked into prompt")
	}
	if prompt.Directory != root || !strings.Contains(prompt.Prompt, "do not change files") {
		t.Fatalf("unsafe handoff: %+v", prompt)
	}
}
