// Package service contains the application orchestration for the patrol
// system. Each service wraps the store with business rules and state-machine
// transitions, keeping HTTP handlers and background jobs thin.
package service

import (
	"errors"
	"fmt"

	"github.com/hualong/patrol-server/internal/domain"
	"github.com/hualong/patrol-server/internal/store"
)

// PatrolService orchestrates patrol task lifecycle and attendance validation.
type PatrolService struct {
	store store.Store
	clock domain.Clock
}

// NewPatrolService creates a PatrolService.
func NewPatrolService(s store.Store, clock domain.Clock) *PatrolService {
	return &PatrolService{store: s, clock: clock}
}

// CreateTaskRequest captures the parameters for issuing a patrol task order.
type CreateTaskRequest struct {
	CaptainID  string
	GridID     string
	FireSeason domain.FireSeasonLevel
	RangerIDs  []string
	Slot       domain.TimeSlot
}

// CreateTask issues a new patrol task in the Assigned state after validating
// the grid exclusivity rule.
func (s *PatrolService) CreateTask(req CreateTaskRequest) (*domain.PatrolTask, error) {
	if req.CaptainID == "" {
		return nil, errors.New("captain id is required")
	}
	if req.GridID == "" {
		return nil, errors.New("grid id is required")
	}
	if err := req.Slot.Validate(); err != nil {
		return nil, fmt.Errorf("invalid time slot: %w", err)
	}
	if req.FireSeason < domain.FireSeasonLevel1 || req.FireSeason > domain.FireSeasonLevel3 {
		return nil, errors.New("invalid fire season level")
	}
	if len(req.RangerIDs) == 0 {
		return nil, errors.New("at least one ranger must be assigned")
	}

	task := &domain.PatrolTask{
		ID:         s.store.NextID("task"),
		GridID:     req.GridID,
		FireSeason: req.FireSeason,
		CaptainID:  req.CaptainID,
		RangerIDs:  req.RangerIDs,
		Slot:       req.Slot,
		Status:     domain.PatrolTaskDraft,
		CreatedAt:  s.clock.Now(),
	}
	if err := task.Assign(); err != nil {
		return nil, err
	}
	if err := s.store.SaveTask(task); err != nil {
		return nil, err
	}
	return task, nil
}

// ActivateTask transitions a task to Active and opens attendance records for
// every assigned ranger.
func (s *PatrolService) ActivateTask(taskID string) (*domain.PatrolTask, error) {
	task, err := s.store.GetTask(taskID)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	if err := task.Activate(now); err != nil {
		return nil, err
	}
	for _, rangerID := range task.RangerIDs {
		att := &domain.Attendance{
			TaskID:     taskID,
			RangerID:   rangerID,
			CheckedOut: now,
		}
		if err := s.store.SaveAttendance(att); err != nil {
			return nil, err
		}
	}
	if err := s.store.UpdateTask(task); err != nil {
		return nil, err
	}
	return task, nil
}

// CompleteTaskResult summarises the outcome of completing a task.
type CompleteTaskResult struct {
	Task         *domain.PatrolTask
	Attendance   []*domain.Attendance
	InvalidCount int
}

// CompleteTask transitions a task to Completed, finalises attendance and
// enforces that all issued equipment has been returned.
func (s *PatrolService) CompleteTask(taskID string) (*CompleteTaskResult, error) {
	task, err := s.store.GetTask(taskID)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()

	if err := s.ensureAllEquipmentReturned(taskID); err != nil {
		return nil, err
	}

	result := &CompleteTaskResult{Task: task}
	for _, rangerID := range task.RangerIDs {
		att, err := s.store.GetAttendance(taskID, rangerID)
		if err != nil {
			return nil, fmt.Errorf("attendance missing for ranger %s: %w", rangerID, err)
		}
		att.CheckedIn = now
		att.Finalize()
		if err := s.store.SaveAttendance(att); err != nil {
			return nil, err
		}
		result.Attendance = append(result.Attendance, att)
		if !att.Valid {
			result.InvalidCount++
		}
	}

	if err := task.Complete(now); err != nil {
		return nil, err
	}
	if err := s.store.UpdateTask(task); err != nil {
		return nil, err
	}
	return result, nil
}

// CancelTask cancels a draft or assigned task.
func (s *PatrolService) CancelTask(taskID string) (*domain.PatrolTask, error) {
	task, err := s.store.GetTask(taskID)
	if err != nil {
		return nil, err
	}
	if err := task.Cancel(); err != nil {
		return nil, err
	}
	if err := s.store.UpdateTask(task); err != nil {
		return nil, err
	}
	return task, nil
}

// GetTask loads a task with its attendance records.
func (s *PatrolService) GetTask(taskID string) (*domain.PatrolTask, []*domain.Attendance, error) {
	task, err := s.store.GetTask(taskID)
	if err != nil {
		return nil, nil, err
	}
	att := s.store.ListAttendanceByTask(taskID)
	return task, att, nil
}

// ListTasks returns all tasks.
func (s *PatrolService) ListTasks() []*domain.PatrolTask {
	return s.store.ListTasks()
}

// ensureAllEquipmentReturned verifies that every confirmed issue for the task
// has had its gear returned.
func (s *PatrolService) ensureAllEquipmentReturned(taskID string) error {
	for _, issue := range s.store.ListIssues() {
		if issue.TaskID != taskID {
			continue
		}
		if issue.Status == domain.IssueConfirmed && !issue.IsReturned() {
			return fmt.Errorf("issue %s has unreturned equipment", issue.ID)
		}
	}
	return nil
}
