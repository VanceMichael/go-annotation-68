// Package job runs periodic background maintenance: anomaly escalation,
// track-cache replay and stale issue rollback.
package job

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/hualong/patrol-server/internal/config"
	"github.com/hualong/patrol-server/internal/domain"
	"github.com/hualong/patrol-server/internal/service"
	"github.com/hualong/patrol-server/internal/store"
)

// Scheduler periodically executes escalation, cache-replay and rollback jobs.
type Scheduler struct {
	cfg          config.Config
	clock        domain.Clock
	store        store.Store
	alertSvc     *service.AlertService
	trackingSvc  *service.TrackingService
	equipmentSvc *service.EquipmentService

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New creates a Scheduler wired to the given services.
func New(
	cfg config.Config,
	clock domain.Clock,
	s store.Store,
	alertSvc *service.AlertService,
	trackingSvc *service.TrackingService,
	equipmentSvc *service.EquipmentService,
) *Scheduler {
	return &Scheduler{
		cfg:          cfg,
		clock:        clock,
		store:        s,
		alertSvc:     alertSvc,
		trackingSvc:  trackingSvc,
		equipmentSvc: equipmentSvc,
	}
}

// Start launches the background loops. It is safe to call once.
func (s *Scheduler) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.wg.Add(3)
	go s.loop(ctx, s.cfg.EscalationInterval, s.runEscalation)
	go s.loop(ctx, s.cfg.CacheReplayInterval, s.runCacheReplay)
	go s.loop(ctx, s.cfg.InventoryInterval, s.runRollback)
}

// Stop signals all loops to exit and waits for them to drain.
func (s *Scheduler) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

func (s *Scheduler) loop(ctx context.Context, interval time.Duration, fn func()) {
	defer s.wg.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fn()
		}
	}
}

// runEscalation escalates Level-1 anomalies past the 15-minute deadline.
func (s *Scheduler) runEscalation() {
	if _, err := s.alertSvc.EscalateOverdue(s.clock.Now()); err != nil {
		// In production this would be logged; tests cover the path directly.
		_ = err
	}
}

// runCacheReplay flushes buffered track points when signal is restored.
func (s *Scheduler) runCacheReplay() {
	if _, err := s.trackingSvc.ReplayCache(); err != nil {
		_ = err
	}
}

// runRollback rolls back equipment issues that stayed Locked longer than the
// configured timeout, modelling a client that disconnected mid-submission.
func (s *Scheduler) runRollback() {
	now := s.clock.Now()
	threshold := s.cfg.RollbackTimeout
	for _, issue := range s.store.ListIssues() {
		if issue.Status != domain.IssueLocked {
			continue
		}
		if now.Sub(issue.SubmittedAt) <= threshold {
			continue
		}
		s.equipmentSvc.RollbackIssue(issue.ID)
		s.store.AddNotification(domain.Notification{
			ID:        s.store.NextID("notif"),
			Topic:     "issue-rollback",
			Message:   fmt.Sprintf("issue %s rolled back: unconfirmed beyond %s", issue.ID, threshold),
			Audience:  "warehouse-keeper",
			CreatedAt: now,
		})
	}
}
