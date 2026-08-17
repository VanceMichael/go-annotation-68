package service

import (
	"errors"
	"sync/atomic"
	"time"

	"github.com/hualong/patrol-server/internal/domain"
	"github.com/hualong/patrol-server/internal/store"
)

// TrackingService handles location track uploads with local caching and
// replay on signal recovery, guaranteeing no track point is lost.
type TrackingService struct {
	store      store.Store
	clock      domain.Clock
	signalLost atomic.Bool
}

// NewTrackingService creates a TrackingService.
func NewTrackingService(s store.Store, clock domain.Clock) *TrackingService {
	return &TrackingService{store: s, clock: clock}
}

// SetSignalLost simulates terminal connectivity. When true, uploads are
// buffered locally and replayed once the flag is cleared.
func (s *TrackingService) SetSignalLost(lost bool) {
	s.signalLost.Store(lost)
}

// IsSignalLost reports the current simulated connectivity state.
func (s *TrackingService) IsSignalLost() bool {
	return s.signalLost.Load()
}

// TrackRequest captures a single GPS reading from the terminal.
type TrackRequest struct {
	TaskID     string
	RangerID   string
	Latitude   float64
	Longitude  float64
	RecordedAt time.Time
}

// Validate checks the request for obvious errors.
func (r TrackRequest) Validate() error {
	if r.TaskID == "" || r.RangerID == "" {
		return errors.New("task id and ranger id are required")
	}
	if r.RecordedAt.IsZero() {
		return errors.New("recorded-at timestamp is required")
	}
	if r.Latitude < -90 || r.Latitude > 90 {
		return errors.New("latitude out of range")
	}
	if r.Longitude < -180 || r.Longitude > 180 {
		return errors.New("longitude out of range")
	}
	return nil
}

// UploadTrack persists a track point when signal is available; otherwise it
// caches the point locally for later replay.
func (s *TrackingService) UploadTrack(req TrackRequest) (*domain.TrackPoint, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	point := &domain.TrackPoint{
		ID:         s.store.NextID("track"),
		TaskID:     req.TaskID,
		RangerID:   req.RangerID,
		Latitude:   req.Latitude,
		Longitude:  req.Longitude,
		RecordedAt: req.RecordedAt,
	}
	if s.signalLost.Load() {
		if err := s.store.CacheTrack(point); err != nil {
			return nil, err
		}
		return point, domain.ErrSignalLost
	}
	point.UploadedAt = s.clock.Now()
	if err := s.store.SaveTrack(point); err != nil {
		return nil, err
	}
	return point, nil
}

// ReplayCache flushes buffered track points to permanent storage once signal
// is restored. Returns the number of points replayed.
func (s *TrackingService) ReplayCache() (int, error) {
	if s.signalLost.Load() {
		return 0, nil
	}
	cached := s.store.ListCachedTracks()
	if len(cached) == 0 {
		return 0, nil
	}
	now := s.clock.Now()
	replayed := 0
	clearIDs := make([]string, 0, len(cached))
	for _, p := range cached {
		p.UploadedAt = now
		p.Cached = false
		if err := s.store.SaveTrack(p); err != nil {
			return replayed, err
		}
		clearIDs = append(clearIDs, p.ID)
		replayed++
	}
	s.store.ClearCachedTracks(clearIDs)
	return replayed, nil
}

// GetTracks returns track points for a task.
func (s *TrackingService) GetTracks(taskID string) []*domain.TrackPoint {
	return s.store.ListTracks(taskID)
}

// CachedCount returns how many track points are waiting for replay.
func (s *TrackingService) CachedCount() int {
	return len(s.store.ListCachedTracks())
}
