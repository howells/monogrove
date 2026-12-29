package registry

import (
	"fmt"
	"maps"
	"net/url"
	"strings"

	"github.com/howells/monogrove/internal/config"
	"github.com/howells/monogrove/internal/updater"
)

func (c *Client) permissionKey(name string) string {
	return CacheKey(c.registryFor(name), name)
}

// SetAdvisoryPermission allows a package to be looked up while it comes from its
// present registry, or revokes that for every registry.
func (c *Client) SetAdvisoryPermission(name string, allowed bool) error {
	if err := updater.ValidatePackageName(name); err != nil {
		return err
	}
	if allowed {
		source := c.sourceOf(name)
		if source.err != nil {
			return source.err
		}
		parsed, err := url.Parse(source.registry)
		if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return fmt.Errorf("registry identity must not contain credentials or query data")
		}
	}
	err := config.UpdateReviewPreferences(func(p *config.ReviewPreferences) error {
		if allowed {
			p.AdvisoryPermissions[c.permissionKey(name)] = true
			return nil
		}
		maps.DeleteFunc(p.AdvisoryPermissions, func(key string, _ bool) bool { return strings.HasSuffix(key, "\n"+name) })
		return nil
	})
	if err != nil {
		return err
	}
	c.loadPermissions()
	c.permissionMu.RLock()
	defer c.permissionMu.RUnlock()
	return c.permissionLoadError()
}

// loadPermissions reads what the user has allowed, which another Monogrove
// process may have changed. If it can't be read, nothing is allowed.
func (c *Client) loadPermissions() {
	prefs, err := config.LoadReviewPreferences()
	c.permissionMu.Lock()
	defer c.permissionMu.Unlock()
	c.permissions, c.permissionError = nil, err
	if err == nil {
		c.permissions = prefs.AdvisoryPermissions
	}
}

func (c *Client) permissionLoadError() error {
	if c.permissionError != nil {
		return fmt.Errorf("advisory permissions could not be read: %w", c.permissionError)
	}
	return nil
}
