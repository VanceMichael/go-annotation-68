package service

import (
	"errors"
	"fmt"

	"github.com/hualong/patrol-server/internal/domain"
	"github.com/hualong/patrol-server/internal/store"
)

// EquipmentService orchestrates gear registration, two-phase issue locking,
// idempotent submission, rollback and returns.
type EquipmentService struct {
	store store.Store
	clock domain.Clock
}

// NewEquipmentService creates an EquipmentService.
func NewEquipmentService(s store.Store, clock domain.Clock) *EquipmentService {
	return &EquipmentService{store: s, clock: clock}
}

// RegisterEquipment adds count new items of the given type to the warehouse.
func (s *EquipmentService) RegisterEquipment(typ domain.EquipmentType, count int) ([]*domain.Equipment, error) {
	if count <= 0 {
		return nil, errors.New("count must be positive")
	}
	items := make([]*domain.Equipment, 0, count)
	for i := 0; i < count; i++ {
		eq := &domain.Equipment{
			ID:     s.store.NextID("eq"),
			Type:   typ,
			Status: domain.EquipmentInStock,
		}
		if err := s.store.SaveEquipment(eq); err != nil {
			return nil, err
		}
		items = append(items, eq)
	}
	return items, nil
}

// SetSafetyThreshold configures the stock floor for a type.
func (s *EquipmentService) SetSafetyThreshold(typ domain.EquipmentType, n int) {
	s.store.SetSafetyThreshold(typ, n)
}

// SubmitIssueRequest captures a ranger's request to draw gear.
type SubmitIssueRequest struct {
	TaskID         string
	RangerID       string
	RequestedTypes []domain.EquipmentType
	IdempotencyKey string
}

// SubmitIssueResult is the outcome of a submission attempt.
type SubmitIssueResult struct {
	Issue      *domain.EquipmentIssue
	Waitlisted bool
	Frozen     bool
}

// SubmitIssue handles the two-phase lock with idempotency, previous-shift
// verification and submission-time priority contention resolution.
func (s *EquipmentService) SubmitIssue(req SubmitIssueRequest) (*SubmitIssueResult, error) {
	if req.TaskID == "" || req.RangerID == "" {
		return nil, errors.New("task id and ranger id are required")
	}
	if len(req.RequestedTypes) == 0 {
		return nil, errors.New("at least one equipment type is required")
	}

	// Idempotency: if the same key was already accepted, return the original.
	if req.IdempotencyKey != "" {
		if existing, ok := s.store.GetIssueByIdempotencyKey(req.IdempotencyKey); ok {
			return &SubmitIssueResult{Issue: existing}, nil
		}
	}

	// Rule: a ranger may not draw a walkie-talkie until the previous shift
	// returned the one they still hold.
	for _, t := range req.RequestedTypes {
		if t == domain.EquipmentWalkieTalkie {
			if s.store.HasUnreturnedEquipment(req.RangerID, domain.EquipmentWalkieTalkie) {
				return nil, domain.ErrPreviousShiftNotReturned
			}
		}
	}

	issue := &domain.EquipmentIssue{
		ID:             s.store.NextID("issue"),
		TaskID:         req.TaskID,
		RangerID:       req.RangerID,
		RequestedTypes: req.RequestedTypes,
		Status:         domain.IssueSubmitted,
		SubmittedAt:    s.clock.Now(),
		IdempotencyKey: req.IdempotencyKey,
	}

	err := s.store.TryLockItems(issue)
	if errors.Is(err, domain.ErrIdempotentReplay) {
		// A concurrent goroutine won the idempotency race; return its result.
		existing, _ := s.store.GetIssueByIdempotencyKey(req.IdempotencyKey)
		return &SubmitIssueResult{Issue: existing}, nil
	}

	result := &SubmitIssueResult{Issue: issue}
	switch {
	case errors.Is(err, domain.ErrEquipmentUnavailable):
		result.Waitlisted = true
		return result, nil
	case errors.Is(err, domain.ErrInventoryFrozen):
		result.Frozen = true
		return result, err
	case err != nil:
		return result, err
	}
	return result, nil
}

// ConfirmIssue finalises a locked issue, marking the gear as issued.
func (s *EquipmentService) ConfirmIssue(issueID string) (*domain.EquipmentIssue, error) {
	if err := s.store.ConfirmIssueItems(issueID, s.clock.Now()); err != nil {
		return nil, err
	}
	return s.store.GetIssue(issueID)
}

// RollbackIssue releases the inventory lock (e.g. after a mid-submission
// disconnect) and returns the issues promoted from the waitlist.
func (s *EquipmentService) RollbackIssue(issueID string) ([]*domain.EquipmentIssue, error) {
	promoted := s.store.ReleaseIssueLock(issueID)
	return promoted, nil
}

// ReturnEquipment returns issued gear and records the return on the issue.
func (s *EquipmentService) ReturnEquipment(issueID string, itemIDs []string) error {
	if len(itemIDs) == 0 {
		return errors.New("at least one item id is required")
	}
	if err := s.store.ReturnItems(issueID, itemIDs, s.clock.Now()); err != nil {
		return err
	}
	return nil
}

// GetIssue loads an issue by ID.
func (s *EquipmentService) GetIssue(issueID string) (*domain.EquipmentIssue, error) {
	return s.store.GetIssue(issueID)
}

// ListIssues returns all issues.
func (s *EquipmentService) ListIssues() []*domain.EquipmentIssue {
	return s.store.ListIssues()
}

// ListEquipment returns all gear.
func (s *EquipmentService) ListEquipment() []*domain.Equipment {
	return s.store.ListEquipment()
}

// InventorySnapshot summarises current stock per type.
type InventorySnapshot struct {
	Type      domain.EquipmentType
	InStock   int
	Frozen    bool
	Threshold int
}

// InventorySnapshot returns stock levels for all equipment types.
func (s *EquipmentService) InventorySnapshot() []InventorySnapshot {
	types := []domain.EquipmentType{
		domain.EquipmentWalkieTalkie,
		domain.EquipmentGPSLocator,
		domain.EquipmentEmergencyPack,
	}
	out := make([]InventorySnapshot, 0, len(types))
	frozen := s.store.IsInventoryFrozen()
	for _, t := range types {
		out = append(out, InventorySnapshot{
			Type:      t,
			InStock:   s.store.InStockCount(t),
			Frozen:    frozen,
			Threshold: domain.DefaultSafetyThreshold,
		})
	}
	return out
}

// Restock adds items and clears the inventory freeze notification when stock
// recovers above the safety threshold.
func (s *EquipmentService) Restock(typ domain.EquipmentType, count int) ([]*domain.Equipment, error) {
	items, err := s.RegisterEquipment(typ, count)
	if err != nil {
		return nil, err
	}
	if !s.store.IsInventoryFrozen() {
		s.store.AddNotification(domain.Notification{
			ID:        s.store.NextID("notif"),
			Topic:     "inventory-restocked",
			Message:   fmt.Sprintf("%s restocked above safety threshold", typ),
			Audience:  "warehouse-keeper",
			CreatedAt: s.clock.Now(),
		})
	}
	return items, nil
}
