package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ReviewPreferences holds user decisions, never project-provided configuration.
type ReviewPreferences struct {
	Version             int             `json:"version"`
	AdvisoryPermissions map[string]bool `json:"advisoryPermissions"`
	ReleaseDeferrals    map[string]bool `json:"releaseDeferrals"`
}

func LoadReviewPreferences() (*ReviewPreferences, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	result := &ReviewPreferences{Version: 1, AdvisoryPermissions: map[string]bool{}, ReleaseDeferrals: map[string]bool{}}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(path), "review.json"))
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(body, result); err != nil {
		return nil, err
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
	return result, nil
}

// UpdateReviewPreferences serializes writers across app and CLI processes.
func UpdateReviewPreferences(change func(*ReviewPreferences) error) error {
	path, err := Path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "review.lock"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("review preferences are busy: %w", err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("review preferences are busy: %w", err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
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
