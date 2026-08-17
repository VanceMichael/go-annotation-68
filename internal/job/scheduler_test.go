package job

import (
	"sync"
	"testing"
	"time"

	"github.com/hualong/patrol-server/internal/config"
	"github.com/hualong/patrol-server/internal/domain"
	"github.com/hualong/patrol-server/internal/service"
	"github.com/hualong/patrol-server/internal/store"
)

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

func newTestEnv() (*store.MemoryStore, *fakeClock, *service.PatrolService, *service.EquipmentService, *service.TrackingService, *service.AlertService) {
	st := store.NewMemoryStore()
	clock := newFakeClock()
	return st, clock,
		service.NewPatrolService(st, clock),
		service.NewEquipmentService(st, clock),
		service.NewTrackingService(st, clock),
		service.NewAlertService(st, clock)
}

func newScheduler(cfg config.Config, clock *fakeClock, st *store.MemoryStore, alert *service.AlertService, track *service.TrackingService, eq *service.EquipmentService) *Scheduler {
	return New(cfg, clock, st, alert, track, eq)
}

func TestSchedulerEscalationJob(t *testing.T) {
	st, clock, _, _, _, alert := newTestEnv()

	// Report a Level-1 anomaly, then advance past the 15-minute deadline.
	a, _ := alert.ReportAnomaly(service.AnomalyRequest{
		TaskID: "t1", RangerID: "r1",
		Type: domain.AnomalyFire, Level: domain.AnomalyLevel1,
	})
	clock.Advance(16 * time.Minute)

	cfg := config.Default()
	cfg.EscalationInterval = 50 * time.Millisecond
	cfg.CacheReplayInterval = 5 * time.Second
	cfg.InventoryInterval = 5 * time.Second
	sched := newScheduler(cfg, clock, st, alert, nil, nil)
	sched.Start()

	// Wait for at least one escalation tick.
	deadline := time.After(2 * time.Second)
	escalated := false
	for !escalated {
		select {
		case <-deadline:
			t.Fatal("escalation did not fire in time")
		default:
		}
		updated, _ := st.GetAnomaly(a.ID)
		if updated.Status == domain.AnomalyEscalated {
			escalated = true
		}
		time.Sleep(20 * time.Millisecond)
	}
	sched.Stop()

	// Verify a notification was sent to the station master.
	notifs := st.ListNotifications()
	found := false
	for _, n := range notifs {
		if n.Topic == "anomaly-escalated" && n.Audience == "station-master" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected escalation notification for station master")
	}
}

func TestSchedulerRollbackJob(t *testing.T) {
	st, clock, _, eq, _, _ := newTestEnv()
	eq.RegisterEquipment(domain.EquipmentWalkieTalkie, 3)

	// Submit and leave in Locked state (never confirmed).
	res, err := eq.SubmitIssue(service.SubmitIssueRequest{
		TaskID: "t1", RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		IdempotencyKey: "k1",
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	issueID := res.Issue.ID

	// Advance past the rollback timeout.
	clock.Advance(3 * time.Minute)

	cfg := config.Default()
	cfg.EscalationInterval = 5 * time.Second
	cfg.CacheReplayInterval = 5 * time.Second
	cfg.InventoryInterval = 50 * time.Millisecond
	cfg.RollbackTimeout = 2 * time.Minute
	sched := newScheduler(cfg, clock, st, nil, nil, eq)
	sched.Start()

	deadline := time.After(2 * time.Second)
	rolledBack := false
	for !rolledBack {
		select {
		case <-deadline:
			t.Fatal("rollback did not fire in time")
		default:
		}
		issue, _ := st.GetIssue(issueID)
		if issue.Status == domain.IssueRolledBack {
			rolledBack = true
		}
		time.Sleep(20 * time.Millisecond)
	}
	sched.Stop()
}

func TestSchedulerCacheReplayJob(t *testing.T) {
	st, clock, _, _, track, _ := newTestEnv()

	// Cache 2 track points while signal is lost.
	track.SetSignalLost(true)
	for i := 0; i < 2; i++ {
		track.UploadTrack(service.TrackRequest{
			TaskID: "t1", RangerID: "r1",
			Latitude:   30.0,
			Longitude:  104.0,
			RecordedAt: clock.Now().Add(time.Duration(i) * 30 * time.Minute),
		})
	}
	if track.CachedCount() != 2 {
		t.Fatalf("expected 2 cached, got %d", track.CachedCount())
	}

	// Signal recovered before the job fires.
	track.SetSignalLost(false)

	cfg := config.Default()
	cfg.EscalationInterval = 5 * time.Second
	cfg.CacheReplayInterval = 50 * time.Millisecond
	cfg.InventoryInterval = 5 * time.Second
	sched := newScheduler(cfg, clock, st, nil, track, nil)
	sched.Start()

	deadline := time.After(2 * time.Second)
	replayed := false
	for !replayed {
		select {
		case <-deadline:
			t.Fatal("cache replay did not fire in time")
		default:
		}
		if track.CachedCount() == 0 {
			replayed = true
		}
		time.Sleep(20 * time.Millisecond)
	}
	sched.Stop()

	tracks := track.GetTracks("t1")
	if len(tracks) != 2 {
		t.Fatalf("expected 2 persisted tracks, got %d", len(tracks))
	}
}
