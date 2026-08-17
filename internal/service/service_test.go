package service

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/hualong/patrol-server/internal/domain"
	"github.com/hualong/patrol-server/internal/store"
)

// fakeClock is a controllable clock for deterministic tests.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 3, 15, 8, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func newTestServices() (*store.MemoryStore, *fakeClock, *PatrolService, *EquipmentService, *TrackingService, *AlertService) {
	st := store.NewMemoryStore()
	clock := newFakeClock()
	for _, t := range []domain.EquipmentType{
		domain.EquipmentWalkieTalkie,
		domain.EquipmentGPSLocator,
		domain.EquipmentEmergencyPack,
	} {
		st.SetSafetyThreshold(t, 0)
	}
	return st, clock,
		NewPatrolService(st, clock),
		NewEquipmentService(st, clock),
		NewTrackingService(st, clock),
		NewAlertService(st, clock)
}

func seedEquipment(t *testing.T, eqSvc *EquipmentService, typ domain.EquipmentType, count int) {
	t.Helper()
	if _, err := eqSvc.RegisterEquipment(typ, count); err != nil {
		t.Fatalf("register %s: %v", typ, err)
	}
}

func TestPatrolServiceCompleteValidFlow(t *testing.T) {
	st, clock, patrolSvc, eqSvc, _, _ := newTestServices()
	seedEquipment(t, eqSvc, domain.EquipmentWalkieTalkie, 5)
	seedEquipment(t, eqSvc, domain.EquipmentGPSLocator, 5)
	seedEquipment(t, eqSvc, domain.EquipmentEmergencyPack, 5)

	task, err := patrolSvc.CreateTask(CreateTaskRequest{
		CaptainID:  "captain-1",
		GridID:     "grid-A",
		FireSeason: domain.FireSeasonLevel1,
		RangerIDs:  []string{"ranger-1"},
		Slot:       domain.TimeSlot{Start: clock.Now(), End: clock.Now().Add(8 * time.Hour)},
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	if _, err := patrolSvc.ActivateTask(task.ID); err != nil {
		t.Fatalf("activate: %v", err)
	}

	// Issue equipment.
	res, err := eqSvc.SubmitIssue(SubmitIssueRequest{
		TaskID:         task.ID,
		RangerID:       "ranger-1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie, domain.EquipmentGPSLocator, domain.EquipmentEmergencyPack},
		IdempotencyKey: "key-1",
	})
	if err != nil {
		t.Fatalf("submit issue: %v", err)
	}
	if res.Issue.Status != domain.IssueLocked {
		t.Fatalf("expected locked, got %s", res.Issue.Status)
	}
	if _, err := eqSvc.ConfirmIssue(res.Issue.ID); err != nil {
		t.Fatalf("confirm: %v", err)
	}

	// Patrol for 5 hours.
	clock.Advance(5 * time.Hour)

	// Return equipment.
	if err := eqSvc.ReturnEquipment(res.Issue.ID, res.Issue.ItemIDs); err != nil {
		t.Fatalf("return: %v", err)
	}

	// Complete.
	result, err := patrolSvc.CompleteTask(task.ID)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if result.Task.Status != domain.PatrolTaskCompleted {
		t.Fatalf("expected completed, got %s", result.Task.Status)
	}
	if result.InvalidCount != 0 {
		t.Fatalf("expected 0 invalid, got %d", result.InvalidCount)
	}
	for _, a := range result.Attendance {
		if !a.Valid {
			t.Fatal("5h attendance should be valid")
		}
	}
	_ = st
}

func TestPatrolServiceInvalidAttendanceShortDuration(t *testing.T) {
	_, clock, patrolSvc, eqSvc, _, _ := newTestServices()
	seedEquipment(t, eqSvc, domain.EquipmentWalkieTalkie, 5)
	seedEquipment(t, eqSvc, domain.EquipmentGPSLocator, 5)
	seedEquipment(t, eqSvc, domain.EquipmentEmergencyPack, 5)

	task, _ := patrolSvc.CreateTask(CreateTaskRequest{
		CaptainID: "cap", GridID: "g", FireSeason: domain.FireSeasonLevel2,
		RangerIDs: []string{"r1"},
		Slot:      domain.TimeSlot{Start: clock.Now(), End: clock.Now().Add(8 * time.Hour)},
	})
	patrolSvc.ActivateTask(task.ID)

	res, _ := eqSvc.SubmitIssue(SubmitIssueRequest{
		TaskID: task.ID, RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		IdempotencyKey: "k",
	})
	eqSvc.ConfirmIssue(res.Issue.ID)

	// Only 2 hours of patrol.
	clock.Advance(2 * time.Hour)
	eqSvc.ReturnEquipment(res.Issue.ID, res.Issue.ItemIDs)

	result, err := patrolSvc.CompleteTask(task.ID)
	if err != nil {
		t.Fatalf("complete should succeed even with invalid attendance: %v", err)
	}
	if result.InvalidCount != 1 {
		t.Fatalf("expected 1 invalid attendance, got %d", result.InvalidCount)
	}
	if result.Attendance[0].Valid {
		t.Fatal("2h attendance should be invalid")
	}
}

func TestCompleteTaskBlocksOnUnreturnedEquipment(t *testing.T) {
	_, clock, patrolSvc, eqSvc, _, _ := newTestServices()
	seedEquipment(t, eqSvc, domain.EquipmentWalkieTalkie, 5)

	task, _ := patrolSvc.CreateTask(CreateTaskRequest{
		CaptainID: "cap", GridID: "g", FireSeason: domain.FireSeasonLevel2,
		RangerIDs: []string{"r1"},
		Slot:      domain.TimeSlot{Start: clock.Now(), End: clock.Now().Add(8 * time.Hour)},
	})
	patrolSvc.ActivateTask(task.ID)

	res, _ := eqSvc.SubmitIssue(SubmitIssueRequest{
		TaskID: task.ID, RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		IdempotencyKey: "k",
	})
	eqSvc.ConfirmIssue(res.Issue.ID)
	clock.Advance(5 * time.Hour)

	// Do NOT return equipment.
	_, err := patrolSvc.CompleteTask(task.ID)
	if err == nil {
		t.Fatal("should fail when equipment not returned")
	}
}

func TestEquipmentServiceRollbackAndIdempotentRetry(t *testing.T) {
	_, clock, _, eqSvc, _, _ := newTestServices()
	seedEquipment(t, eqSvc, domain.EquipmentWalkieTalkie, 1)

	// First submission locks the item.
	res1, err := eqSvc.SubmitIssue(SubmitIssueRequest{
		TaskID: "task-1", RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if res1.Issue.Status != domain.IssueLocked {
		t.Fatalf("expected locked, got %s", res1.Issue.Status)
	}

	// Simulate disconnect: rollback the lock.
	promoted, err := eqSvc.RollbackIssue(res1.Issue.ID)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if len(promoted) != 0 {
		t.Fatalf("expected no promotions, got %d", len(promoted))
	}

	issue, _ := eqSvc.GetIssue(res1.Issue.ID)
	if issue.Status != domain.IssueRolledBack {
		t.Fatalf("expected rolled-back, got %s", issue.Status)
	}

	// Retry with same idempotency key → returns the original (rolled-back) issue.
	res2, err := eqSvc.SubmitIssue(SubmitIssueRequest{
		TaskID: "task-1", RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if res2.Issue.ID != res1.Issue.ID {
		t.Fatal("idempotent retry should return same issue")
	}

	// New submission with different key → locks the now-freed item.
	res3, err := eqSvc.SubmitIssue(SubmitIssueRequest{
		TaskID: "task-2", RangerID: "r2",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		IdempotencyKey: "idem-2",
	})
	if err != nil {
		t.Fatalf("new submit: %v", err)
	}
	if res3.Issue.Status != domain.IssueLocked {
		t.Fatalf("expected locked after rollback freed stock, got %s", res3.Issue.Status)
	}
	_ = clock
}

func TestEquipmentServicePreviousShiftNotReturned(t *testing.T) {
	_, clock, _, eqSvc, _, _ := newTestServices()
	seedEquipment(t, eqSvc, domain.EquipmentWalkieTalkie, 5)

	// First shift: issue and confirm (don't return).
	res1, _ := eqSvc.SubmitIssue(SubmitIssueRequest{
		TaskID: "task-1", RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		IdempotencyKey: "k1",
	})
	eqSvc.ConfirmIssue(res1.Issue.ID)

	// Second shift: try to issue walkie-talkie → should fail.
	_, err := eqSvc.SubmitIssue(SubmitIssueRequest{
		TaskID: "task-2", RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		IdempotencyKey: "k2",
	})
	if !errors.Is(err, domain.ErrPreviousShiftNotReturned) {
		t.Fatalf("expected previous-shift error, got %v", err)
	}

	// Return the first shift's walkie-talkie.
	eqSvc.ReturnEquipment(res1.Issue.ID, res1.Issue.ItemIDs)

	// Now the second shift should succeed.
	res2, err := eqSvc.SubmitIssue(SubmitIssueRequest{
		TaskID: "task-2", RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		IdempotencyKey: "k2",
	})
	if err != nil {
		t.Fatalf("second shift should succeed after return: %v", err)
	}
	if res2.Issue.Status != domain.IssueLocked {
		t.Fatalf("expected locked, got %s", res2.Issue.Status)
	}
	_ = clock
}

func TestTrackingServiceCacheReplay(t *testing.T) {
	_, clock, _, _, trackSvc, _ := newTestServices()

	// Signal lost: uploads are cached.
	trackSvc.SetSignalLost(true)
	for i := 0; i < 3; i++ {
		_, err := trackSvc.UploadTrack(TrackRequest{
			TaskID:     "task-1",
			RangerID:   "r1",
			Latitude:   30.0 + float64(i)*0.01,
			Longitude:  104.0 + float64(i)*0.01,
			RecordedAt: clock.Now().Add(time.Duration(i) * 30 * time.Minute),
		})
		if !errors.Is(err, domain.ErrSignalLost) {
			t.Fatalf("expected signal lost, got %v", err)
		}
	}
	if trackSvc.CachedCount() != 3 {
		t.Fatalf("expected 3 cached, got %d", trackSvc.CachedCount())
	}
	if len(trackSvc.GetTracks("task-1")) != 0 {
		t.Fatal("no tracks should be persisted while signal is lost")
	}

	// Signal recovered: replay cache.
	trackSvc.SetSignalLost(false)
	n, err := trackSvc.ReplayCache()
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if n != 3 {
		t.Fatalf("expected 3 replayed, got %d", n)
	}
	if trackSvc.CachedCount() != 0 {
		t.Fatal("cache should be empty after replay")
	}
	tracks := trackSvc.GetTracks("task-1")
	if len(tracks) != 3 {
		t.Fatalf("expected 3 persisted tracks, got %d", len(tracks))
	}
	// Verify ordering.
	for i := 1; i < len(tracks); i++ {
		if !tracks[i].RecordedAt.After(tracks[i-1].RecordedAt) {
			t.Fatal("tracks should be in chronological order")
		}
	}
}

func TestAlertServiceAutoEscalation(t *testing.T) {
	_, clock, _, _, _, alertSvc := newTestServices()

	a, err := alertSvc.ReportAnomaly(AnomalyRequest{
		TaskID: "task-1", RangerID: "r1",
		Type: domain.AnomalyFire, Level: domain.AnomalyLevel1,
		Description: "smoke visible near ridge",
	})
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if a.Status != domain.AnomalyReported {
		t.Fatalf("expected reported, got %s", a.Status)
	}

	// Before 15 minutes: no escalation.
	clock.Advance(14 * time.Minute)
	esc, err := alertSvc.EscalateOverdue(clock.Now())
	if err != nil {
		t.Fatalf("escalate: %v", err)
	}
	if len(esc) != 0 {
		t.Fatal("should not escalate before 15 minutes")
	}

	// After 15 minutes: auto-escalate.
	clock.Advance(2 * time.Minute)
	esc, err = alertSvc.EscalateOverdue(clock.Now())
	if err != nil {
		t.Fatalf("escalate: %v", err)
	}
	if len(esc) != 1 {
		t.Fatalf("expected 1 escalated, got %d", len(esc))
	}
	if esc[0].Status != domain.AnomalyEscalated {
		t.Fatalf("expected escalated, got %s", esc[0].Status)
	}

	// Second call should not re-escalate.
	esc, _ = alertSvc.EscalateOverdue(clock.Now())
	if len(esc) != 0 {
		t.Fatal("should not re-escalate")
	}
}

func TestAlertServiceAcknowledgePreventsEscalation(t *testing.T) {
	_, clock, _, _, _, alertSvc := newTestServices()

	a, _ := alertSvc.ReportAnomaly(AnomalyRequest{
		TaskID: "task-1", RangerID: "r1",
		Type: domain.AnomalyPoaching, Level: domain.AnomalyLevel1,
	})

	// Acknowledge within 5 minutes.
	clock.Advance(5 * time.Minute)
	if _, err := alertSvc.Acknowledge(a.ID); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}

	// After 15 minutes: should NOT escalate.
	clock.Advance(11 * time.Minute)
	esc, _ := alertSvc.EscalateOverdue(clock.Now())
	if len(esc) != 0 {
		t.Fatal("acknowledged anomaly should not auto-escalate")
	}
}
