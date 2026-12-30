package desktop

import (
	"context"
	"fmt"

	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/updater"
)

func (s *Service) DeferRelease(ctx context.Context, name, version string, projects []string, deferred bool) (err error) {
	defer func() { err = explained(err) }()
	if err := updater.ValidatePackageName(name); err != nil {
		return err
	}
	if version == "" || len(projects) == 0 {
		return fmt.Errorf("package version and selected projects are required")
	}
	result, err := s.ensureLoaded(ctx)
	if err != nil {
		return err
	}
	paths := []string{}
	for _, wanted := range projects {
		found := false
		for _, p := range result.Scan.Projects {
			if p.Name == wanted {
				paths = append(paths, p.Path)
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unknown project %q", wanted)
		}
	}
	return config.UpdateReviewPreferences(func(p *config.ReviewPreferences) error {
		for _, path := range paths {
			key := config.ReleaseKey(name, version, path)
			if deferred {
				p.ReleaseDeferrals[key] = true
			} else {
				delete(p.ReleaseDeferrals, key)
			}
		}
		return nil
	})
}
