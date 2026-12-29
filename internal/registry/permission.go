package registry

import (
	"fmt"
	"net/url"

	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/updater"
)

func (c *Client) permissionKey(name string) string {
	return CacheKey(c.registryFor(name), name)
}

// SetAdvisoryPermission changes only the selected package and registry scope.
func (c *Client) SetAdvisoryPermission(name string, allowed bool) error {
	if err := updater.ValidatePackageName(name); err != nil {
		return err
	}
	source := c.sourceOf(name)
	if source.err != nil {
		return source.err
	}
	parsed, err := url.Parse(source.registry)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("registry identity must not contain credentials or query data")
	}
	err = config.UpdateReviewPreferences(func(p *config.ReviewPreferences) error {
		key := c.permissionKey(name)
		if allowed {
			p.AdvisoryPermissions[key] = true
		} else {
			delete(p.AdvisoryPermissions, key)
		}
		return nil
	})
	if err != nil {
		return err
	}
	prefs, err := config.LoadReviewPreferences()
	if err != nil {
		return err
	}
	c.permissionMu.Lock()
	defer c.permissionMu.Unlock()
	c.permissions = prefs.AdvisoryPermissions
	c.permissionError = nil
	return nil
}

func (c *Client) permissionLoadError() error {
	if c.permissionError != nil {
		return fmt.Errorf("advisory permissions could not be read: %w", c.permissionError)
	}
	return nil
}
