package service

import (
	"fmt"
	"time"

	"github.com/hualong/patrol-server/internal/domain"
	"github.com/hualong/patrol-server/internal/store"
)

// AlertService handles anomaly reporting and the 15-minute auto-escalation of
// Level-1 reports to the station master.
type AlertService struct {
	store store.Store
	clock domain.Clock
}

// NewAlertService creates an AlertService.
func NewAlertService(s store.Store, clock domain.Clock) *AlertService {
	return &AlertService{store: s, clock: clock}
}

// AnomalyRequest captures a field report.
type AnomalyRequest struct {
	TaskID      string
	RangerID    string
	Type        domain.AnomalyType
	Level       domain.AnomalyLevel
	Description string
}

// ReportAnomaly creates a new anomaly report in the Reported state.
func (s *AlertService) ReportAnomaly(req AnomalyRequest) (*domain.Anomaly, error) {
	if req.TaskID == "" || req.RangerID == "" {
		return nil, fmt.Errorf("task id and ranger id are required")
	}
	if req.Level < domain.AnomalyLevel1 || req.Level > domain.AnomalyLevel3 {
		return nil, fmt.Errorf("invalid anomaly level")
	}
	a := &domain.Anomaly{
		ID:          s.store.NextID("anomaly"),
		TaskID:      req.TaskID,
		RangerID:    req.RangerID,
		Type:        req.Type,
		Level:       req.Level,
		Status:      domain.AnomalyReported,
		ReportedAt:  s.clock.Now(),
		Description: req.Description,
	}
	if err := s.store.SaveAnomaly(a); err != nil {
		return nil, err
	}
	return a, nil
}

// Acknowledge marks an anomaly as seen by the station master, which prevents
// auto-escalation.
func (s *AlertService) Acknowledge(id string) (*domain.Anomaly, error) {
	a, err := s.store.GetAnomaly(id)
	if err != nil {
		return nil, err
	}
	if err := a.Acknowledge(s.clock.Now()); err != nil {
		return nil, err
	}
	if err := s.store.UpdateAnomaly(a); err != nil {
		return nil, err
	}
	return a, nil
}

// Resolve closes an anomaly report.
func (s *AlertService) Resolve(id string) (*domain.Anomaly, error) {
	a, err := s.store.GetAnomaly(id)
	if err != nil {
		return nil, err
	}
	if err := a.Resolve(s.clock.Now()); err != nil {
		return nil, err
	}
	if err := s.store.UpdateAnomaly(a); err != nil {
		return nil, err
	}
	return a, nil
}

// EscalateOverdue promotes every Level-1 anomaly that has exceeded the
// 15-minute deadline without acknowledgement and notifies the station master.
// The explicit timestamp lets the background job use a controlled clock.
func (s *AlertService) EscalateOverdue(now time.Time) ([]*domain.Anomaly, error) {
	overdue := s.store.ListOverdueAnomalies(now)
	escalated := make([]*domain.Anomaly, 0, len(overdue))
	for _, a := range overdue {
		if err := a.Escalate(now); err != nil {
			continue
		}
		if err := s.store.UpdateAnomaly(a); err != nil {
			continue
		}
		s.store.AddNotification(domain.Notification{
			ID:        s.store.NextID("notif"),
			Topic:     "anomaly-escalated",
			Message:   fmt.Sprintf("level-%d %s anomaly %s auto-escalated to station master", a.Level, a.Type, a.ID),
			Audience:  "station-master",
			CreatedAt: now,
		})
		escalated = append(escalated, a)
	}
	return escalated, nil
}

// ListAnomalies returns all anomaly reports.
func (s *AlertService) ListAnomalies() []*domain.Anomaly {
	return s.store.ListAnomalies()
}

// GetAnomaly loads a single anomaly.
func (s *AlertService) GetAnomaly(id string) (*domain.Anomaly, error) {
	return s.store.GetAnomaly(id)
}
