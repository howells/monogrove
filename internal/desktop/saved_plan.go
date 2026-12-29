package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/howells/monogrove/internal/config"
)

// savedPlanVersion changes whenever a plan records more to check, so that a plan
// saved without it isn't run.
const savedPlanVersion = 2

type savedPlan struct {
	Version   int         `json:"version"`
	Root      string      `json:"root"`
	CreatedAt time.Time   `json:"createdAt"`
	Plan      *UpdatePlan `json:"plan"`
}

var planIDPattern = regexp.MustCompile(`^[a-f0-9]{24}$`)

func (s *Service) planPath(id string) (string, error) {
	if !planIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid reviewed plan ID")
	}
	root, err := canonicalWorkspaceRoot(s.RootDir())
	if err != nil {
		return "", err
	}
	path, err := config.Path()
	if err != nil {
		return "", err
	}
	key := sha256.Sum256([]byte(root))
	return filepath.Join(filepath.Dir(path), "plans", hex.EncodeToString(key[:]), id+".json"), nil
}

// SaveReviewedPlan persists only a plan created and reviewed in this session.
func (s *Service) SaveReviewedPlan(id string) error {
	s.mu.Lock()
	plan := cloneUpdatePlan(s.lastPlan)
	s.mu.Unlock()
	if plan == nil || plan.PlanID != id {
		return newServiceError(ErrorCodeStalePlan, "review the update before saving its plan")
	}
	path, err := s.planPath(id)
	if err != nil {
		return err
	}
	root, err := canonicalWorkspaceRoot(s.RootDir())
	if err != nil {
		return err
	}
	body, err := json.Marshal(savedPlan{Version: savedPlanVersion, Root: root, CreatedAt: time.Now(), Plan: plan})
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".plan-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(body); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// RunSavedPlan consumes the reviewed artifact atomically across CLI processes.
// A failed or interrupted execution never makes that plan executable again.
func (s *Service) RunSavedPlan(ctx context.Context, req UpdateRequest, progress func(UpdateProgress)) (*UpdateRun, error) {
	path, err := s.planPath(req.PlanID)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, newServiceError(ErrorCodeStalePlan, "reviewed plan not found; run a new dry run")
	}
	var saved savedPlan
	if err = json.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("invalid reviewed plan: %w", err)
	}
	root, err := canonicalWorkspaceRoot(s.RootDir())
	if err != nil {
		return nil, err
	}
	if saved.Version != savedPlanVersion || saved.Root != root || saved.Plan == nil || saved.Plan.PlanID != req.PlanID || updatePlanID(saved.Plan) != req.PlanID || time.Since(saved.CreatedAt) > 24*time.Hour {
		return nil, newServiceError(ErrorCodeStalePlan, "reviewed plan is invalid or expired; run a new dry run")
	}
	s.mu.Lock()
	s.lastPlan = cloneUpdatePlan(saved.Plan)
	s.mu.Unlock()
	plan, err := s.reviewedPlan(req)
	if err != nil {
		return nil, err
	}
	// Exclusive hard-link creation claims this artifact without a check-then-write race.
	claim := path + ".consumed"
	if err = os.Link(path, claim); err != nil {
		return nil, newServiceError(ErrorCodeStalePlan, "reviewed plan has already been used; run a new dry run")
	}
	if err = os.Remove(path); err != nil {
		return nil, err
	}
	// Keep the claim as a replay guard, including after failed execution.
	run, err := s.runPlan(ctx, plan, progress)
	return run, explained(err)
}
