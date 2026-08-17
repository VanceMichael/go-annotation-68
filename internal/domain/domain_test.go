package domain

import (
	"testing"
	"time"
)

func baseTime() time.Time {
	return time.Date(2026, 3, 15, 8, 0, 0, 0, time.UTC)
}

func TestPatrolTaskStateTransitions(t *testing.T) {
	now := baseTime()
	task := &PatrolTask{
		ID:         "task-1",
		GridID:     "grid-A",
		FireSeason: FireSeasonLevel1,
		CaptainID:  "captain-1",
		RangerIDs:  []string{"ranger-1"},
		Slot:       TimeSlot{Start: now, End: now.Add(8 * time.Hour)},
		Status:     PatrolTaskDraft,
	}

	if err := task.Assign(); err != nil {
		t.Fatalf("assign: %v", err)
	}
	if task.Status != PatrolTaskAssigned {
		t.Fatalf("expected assigned, got %s", task.Status)
	}

	if err := task.Activate(now.Add(time.Hour)); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if task.Status != PatrolTaskActive {
		t.Fatalf("expected active, got %s", task.Status)
	}

	if err := task.Complete(now.Add(6 * time.Hour)); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if task.Status != PatrolTaskCompleted {
		t.Fatalf("expected completed, got %s", task.Status)
	}
}

func TestPatrolTaskCancelRules(t *testing.T) {
	now := baseTime()
	draft := &PatrolTask{
		ID: "task-1", GridID: "g", RangerIDs: []string{"r"},
		Slot:   TimeSlot{Start: now, End: now.Add(time.Hour)},
		Status: PatrolTaskDraft,
	}
	if err := draft.Cancel(); err != nil {
		t.Fatalf("cancel draft: %v", err)
	}

	assigned := &PatrolTask{
		ID: "task-2", GridID: "g", RangerIDs: []string{"r"},
		Slot:   TimeSlot{Start: now, End: now.Add(time.Hour)},
		Status: PatrolTaskAssigned,
	}
	if err := assigned.Cancel(); err != nil {
		t.Fatalf("cancel assigned: %v", err)
	}

	active := &PatrolTask{
		ID: "task-3", GridID: "g", RangerIDs: []string{"r"},
		Slot:   TimeSlot{Start: now, End: now.Add(time.Hour)},
		Status: PatrolTaskActive,
	}
	if err := active.Cancel(); err == nil {
		t.Fatal("expected error cancelling active task")
	}
}

func TestAttendanceValidation(t *testing.T) {
	start := baseTime()

	short := &Attendance{TaskID: "t", RangerID: "r", CheckedOut: start, CheckedIn: start.Add(3 * time.Hour)}
	short.Finalize()
	if short.Valid {
		t.Fatal("3h patrol should be invalid")
	}

	valid := &Attendance{TaskID: "t", RangerID: "r", CheckedOut: start, CheckedIn: start.Add(4 * time.Hour)}
	valid.Finalize()
	if !valid.Valid {
		t.Fatal("4h patrol should be valid")
	}

	long := &Attendance{TaskID: "t", RangerID: "r", CheckedOut: start, CheckedIn: start.Add(8 * time.Hour)}
	long.Finalize()
	if !long.Valid {
		t.Fatal("8h patrol should be valid")
	}
}

func TestAnomalyEscalationLogic(t *testing.T) {
	reported := baseTime()
	a := &Anomaly{
		ID: "a-1", Level: AnomalyLevel1, Status: AnomalyReported,
		ReportedAt: reported,
	}

	// Just under 15 minutes: no escalation.
	if a.ShouldEscalate(reported.Add(14 * time.Minute)) {
		t.Fatal("should not escalate before 15 minutes")
	}

	// Exactly 15 minutes: escalate.
	if !a.ShouldEscalate(reported.Add(15 * time.Minute)) {
		t.Fatal("should escalate at 15 minutes")
	}

	// After escalation, should not re-escalate.
	if err := a.Escalate(reported.Add(16 * time.Minute)); err != nil {
		t.Fatalf("escalate: %v", err)
	}
	if a.ShouldEscalate(reported.Add(20 * time.Minute)) {
		t.Fatal("already escalated anomaly should not re-escalate")
	}
}

func TestAnomalyAcknowledgePreventsEscalation(t *testing.T) {
	reported := baseTime()
	a := &Anomaly{
		ID: "a-1", Level: AnomalyLevel1, Status: AnomalyReported,
		ReportedAt: reported,
	}
	if err := a.Acknowledge(reported.Add(5 * time.Minute)); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if a.ShouldEscalate(reported.Add(20 * time.Minute)) {
		t.Fatal("acknowledged anomaly should not auto-escalate")
	}
}

func TestTimeSlotOverlap(t *testing.T) {
	base := baseTime()
	a := TimeSlot{Start: base, End: base.Add(8 * time.Hour)}

	// Overlapping.
	b := TimeSlot{Start: base.Add(4 * time.Hour), End: base.Add(12 * time.Hour)}
	if !a.Overlaps(b) {
		t.Fatal("expected overlap")
	}

	// Adjacent (no overlap).
	c := TimeSlot{Start: base.Add(8 * time.Hour), End: base.Add(16 * time.Hour)}
	if a.Overlaps(c) {
		t.Fatal("adjacent slots should not overlap")
	}

	// Contained.
	d := TimeSlot{Start: base.Add(1 * time.Hour), End: base.Add(2 * time.Hour)}
	if !a.Overlaps(d) {
		t.Fatal("contained slot should overlap")
	}
}
