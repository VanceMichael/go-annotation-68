// Package domain defines the core business entities, value objects, and
// state machines for the Hualong Protection Station patrol system.
//
// The domain is deliberately free of I/O and infrastructure concerns. It
// exposes pure types and transition methods that the service layer orchestrates.
package domain

import (
	"errors"
	"fmt"
	"time"
)

// FireSeasonLevel models the fire-prevention season severity. Level 1 is the
// most critical and carries the strictest reporting deadlines.
type FireSeasonLevel int

const (
	FireSeasonLevel1 FireSeasonLevel = 1 // peak season, highest risk
	FireSeasonLevel2 FireSeasonLevel = 2
	FireSeasonLevel3 FireSeasonLevel = 3
)

// String returns a human-readable label for the fire-season level.
func (l FireSeasonLevel) String() string {
	switch l {
	case FireSeasonLevel1:
		return "level-1"
	case FireSeasonLevel2:
		return "level-2"
	case FireSeasonLevel3:
		return "level-3"
	default:
		return fmt.Sprintf("level-%d", int(l))
	}
}

// PatrolTaskStatus enumerates the lifecycle of a patrol task order.
type PatrolTaskStatus int

const (
	// PatrolTaskDraft is the initial state after the captain creates the order.
	PatrolTaskDraft PatrolTaskStatus = iota
	// PatrolTaskAssigned means rangers have been assigned and the task is ready.
	PatrolTaskAssigned
	// PatrolTaskActive means the patrol group has departed with equipment.
	PatrolTaskActive
	// PatrolTaskCompleted means the group returned and attendance was validated.
	PatrolTaskCompleted
	// PatrolTaskCancelled means the task was withdrawn before completion.
	PatrolTaskCancelled
)

// String returns a human-readable label for the patrol task status.
func (s PatrolTaskStatus) String() string {
	switch s {
	case PatrolTaskDraft:
		return "draft"
	case PatrolTaskAssigned:
		return "assigned"
	case PatrolTaskActive:
		return "active"
	case PatrolTaskCompleted:
		return "completed"
	case PatrolTaskCancelled:
		return "cancelled"
	default:
		return "unknown"
	}
}

// TimeSlot represents a half-open time window [Start, End) on a fire grid.
type TimeSlot struct {
	Start time.Time
	End   time.Time
}

// Overlaps reports whether two time windows share any moment in time.
func (s TimeSlot) Overlaps(other TimeSlot) bool {
	return s.Start.Before(other.End) && other.Start.Before(s.End)
}

// Contains reports whether the given moment falls inside the slot.
func (s TimeSlot) Contains(t time.Time) bool {
	return !t.Before(s.Start) && t.Before(s.End)
}

// Validate ensures the slot is well-formed.
func (s TimeSlot) Validate() error {
	if s.Start.IsZero() || s.End.IsZero() {
		return errors.New("time slot start and end must be set")
	}
	if !s.End.After(s.Start) {
		return errors.New("time slot end must be after start")
	}
	return nil
}

// PatrolTask is the task order a captain issues for a grid and time window.
type PatrolTask struct {
	ID          string
	GridID      string
	FireSeason  FireSeasonLevel
	CaptainID   string
	RangerIDs   []string
	Slot        TimeSlot
	Status      PatrolTaskStatus
	CreatedAt   time.Time
	ActivatedAt time.Time
	CompletedAt time.Time
}

// CanActivate reports whether the task is in a state that allows departure.
func (t *PatrolTask) CanActivate() bool {
	return t.Status == PatrolTaskAssigned
}

// CanComplete reports whether the task is in a state that allows return.
func (t *PatrolTask) CanComplete() bool {
	return t.Status == PatrolTaskActive
}

// CanCancel reports whether the task can still be cancelled.
func (t *PatrolTask) CanCancel() bool {
	return t.Status == PatrolTaskDraft || t.Status == PatrolTaskAssigned
}

// Activate transitions the task to the active state.
func (t *PatrolTask) Activate(now time.Time) error {
	if !t.CanActivate() {
		return fmt.Errorf("cannot activate task in %s state", t.Status)
	}
	t.Status = PatrolTaskActive
	t.ActivatedAt = now
	return nil
}

// Assign transitions the task from draft to assigned.
func (t *PatrolTask) Assign() error {
	if t.Status != PatrolTaskDraft {
		return fmt.Errorf("cannot assign task in %s state", t.Status)
	}
	if len(t.RangerIDs) == 0 {
		return errors.New("at least one ranger must be assigned")
	}
	t.Status = PatrolTaskAssigned
	return nil
}

// Complete transitions the task to completed.
func (t *PatrolTask) Complete(now time.Time) error {
	if !t.CanComplete() {
		return fmt.Errorf("cannot complete task in %s state", t.Status)
	}
	t.Status = PatrolTaskCompleted
	t.CompletedAt = now
	return nil
}

// Cancel transitions the task to cancelled.
func (t *PatrolTask) Cancel() error {
	if !t.CanCancel() {
		return fmt.Errorf("cannot cancel task in %s state", t.Status)
	}
	t.Status = PatrolTaskCancelled
	return nil
}

// MinPatrolDuration is the minimum continuous patrol time for valid attendance.
const MinPatrolDuration = 4 * time.Hour

// Attendance records a single ranger's check-out and check-in for a task.
type Attendance struct {
	TaskID     string
	RangerID   string
	CheckedOut time.Time
	CheckedIn  time.Time
	Duration   time.Duration
	Valid      bool
}

// Finalize computes the duration and validity of the attendance record.
func (a *Attendance) Finalize() {
	if a.CheckedIn.IsZero() || a.CheckedOut.IsZero() {
		a.Valid = false
		return
	}
	a.Duration = a.CheckedIn.Sub(a.CheckedOut)
	a.Valid = a.Duration >= MinPatrolDuration
}

// AnomalyType categorises what the ranger encountered in the field.
type AnomalyType int

const (
	AnomalyFire AnomalyType = iota
	AnomalyPoaching
	AnomalyWildlifeAbnormal
)

// String returns a human-readable label for the anomaly type.
func (t AnomalyType) String() string {
	switch t {
	case AnomalyFire:
		return "fire"
	case AnomalyPoaching:
		return "poaching"
	case AnomalyWildlifeAbnormal:
		return "wildlife-abnormal"
	default:
		return "unknown"
	}
}

// AnomalyLevel is the severity of an anomaly report.
type AnomalyLevel int

const (
	// AnomalyLevel1 is the most severe; must be reported to the station
	// master within 15 minutes or it auto-escalates.
	AnomalyLevel1 AnomalyLevel = iota + 1
	AnomalyLevel2
	AnomalyLevel3
)

// EscalationDeadline is the maximum time a Level-1 anomaly may remain
// unacknowledged before the system auto-escalates it to the station master.
const EscalationDeadline = 15 * time.Minute

// AnomalyStatus enumerates the lifecycle of an anomaly report.
type AnomalyStatus int

const (
	AnomalyReported AnomalyStatus = iota
	AnomalyAcknowledged
	AnomalyEscalated
	AnomalyResolved
)

// String returns a human-readable label for the anomaly status.
func (s AnomalyStatus) String() string {
	switch s {
	case AnomalyReported:
		return "reported"
	case AnomalyAcknowledged:
		return "acknowledged"
	case AnomalyEscalated:
		return "escalated"
	case AnomalyResolved:
		return "resolved"
	default:
		return "unknown"
	}
}

// Anomaly is a field report filed by a ranger during a patrol.
type Anomaly struct {
	ID          string
	TaskID      string
	RangerID    string
	Type        AnomalyType
	Level       AnomalyLevel
	Status      AnomalyStatus
	ReportedAt  time.Time
	AckedAt     time.Time
	EscalatedAt time.Time
	ResolvedAt  time.Time
	Description string
}

// ShouldEscalate reports whether the anomaly is a Level-1 report that has
// exceeded the escalation deadline without acknowledgement.
func (a *Anomaly) ShouldEscalate(now time.Time) bool {
	return a.Level == AnomalyLevel1 &&
		a.Status == AnomalyReported &&
		now.Sub(a.ReportedAt) >= EscalationDeadline
}

// Acknowledge marks the anomaly as seen by the station master.
func (a *Anomaly) Acknowledge(now time.Time) error {
	if a.Status != AnomalyReported {
		return fmt.Errorf("cannot acknowledge anomaly in %s state", a.Status)
	}
	a.Status = AnomalyAcknowledged
	a.AckedAt = now
	return nil
}

// Escalate forcibly promotes the anomaly to the station master.
func (a *Anomaly) Escalate(now time.Time) error {
	if a.Status != AnomalyReported && a.Status != AnomalyAcknowledged {
		return fmt.Errorf("cannot escalate anomaly in %s state", a.Status)
	}
	a.Status = AnomalyEscalated
	a.EscalatedAt = now
	return nil
}

// Resolve closes the anomaly.
func (a *Anomaly) Resolve(now time.Time) error {
	if a.Status == AnomalyResolved {
		return fmt.Errorf("anomaly already resolved")
	}
	a.Status = AnomalyResolved
	a.ResolvedAt = now
	return nil
}

// Clock abstracts time so services and tests can control it deterministically.
type Clock interface {
	Now() time.Time
}

// WallClock returns the real system time.
type WallClock struct{}

// Now returns the current wall-clock time.
func (WallClock) Now() time.Time { return time.Now() }
