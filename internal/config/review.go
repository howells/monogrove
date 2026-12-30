package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// ReviewPreferences holds user decisions, never project-provided configuration.
type ReviewPreferences struct {
	Version             int             `json:"version"`
	AdvisoryPermissions map[string]bool `json:"advisoryPermissions"`
	ReleaseDeferrals    map[string]bool `json:"releaseDeferrals"`
	StarredPackages     map[string]bool `json:"starredPackages"`
	// ProjectMarks has the folders that are starred or ignored.
	ProjectMarks map[string]ProjectMark `json:"projectMarks"`
}

// ProjectMark says how much the user cares about a project. It is empty for most.
type ProjectMark string

const (
	ProjectStarred ProjectMark = "starred"
	ProjectIgnored ProjectMark = "ignored"
)

func LoadReviewPreferences() (*ReviewPreferences, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	result := &ReviewPreferences{Version: 1}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(path), "review.json"))
	if err == nil {
		err = json.Unmarshal(body, result)
	} else if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading saved choices: %w", err)
	}
	if result.Version != 1 {
		return nil, fmt.Errorf("unsupported review preferences version %d", result.Version)
	}
	if result.AdvisoryPermissions == nil {
		result.AdvisoryPermissions = map[string]bool{}
	}
	if result.ReleaseDeferrals == nil {
		result.ReleaseDeferrals = map[string]bool{}
	}
	if result.StarredPackages == nil {
		result.StarredPackages = map[string]bool{}
	}
	if result.ProjectMarks == nil {
		result.ProjectMarks = map[string]ProjectMark{}
	}
	return result, nil
}

// UpdateReviewPreferences serializes writers across app and CLI processes.
func UpdateReviewPreferences(change func(*ReviewPreferences) error) error {
	path, err := Path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	release, err := Lock("review")
	if err != nil {
		return fmt.Errorf("saving review preferences: %w", err)
	}
	defer release()
	prefs, err := LoadReviewPreferences()
	if err != nil {
		return err
	}
	if err = change(prefs); err != nil {
		return err
	}
	body, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".review-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, "review.json"))
}

func ReleaseKey(name, version, path string) string {
	b, _ := json.Marshal([]string{name, version, path})
	return string(b)
}
