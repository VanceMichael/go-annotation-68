package domain

import (
	"errors"
	"fmt"
	"time"
)

// EquipmentType identifies a class of field gear.
type EquipmentType int

const (
	EquipmentWalkieTalkie EquipmentType = iota
	EquipmentGPSLocator
	EquipmentEmergencyPack
)

// String returns a human-readable label for the equipment type.
func (t EquipmentType) String() string {
	switch t {
	case EquipmentWalkieTalkie:
		return "walkie-talkie"
	case EquipmentGPSLocator:
		return "gps-locator"
	case EquipmentEmergencyPack:
		return "emergency-pack"
	default:
		return "unknown"
	}
}

// EquipmentStatus enumerates the physical state of a piece of gear.
type EquipmentStatus int

const (
	// EquipmentInStock means the item is available in the warehouse.
	EquipmentInStock EquipmentStatus = iota
	// EquipmentLocked means the item is reserved by a submitted issue
	// that has not yet been confirmed (two-phase lock).
	EquipmentLocked
	// EquipmentIssued means the item has been handed to a ranger.
	EquipmentIssued
	// EquipmentReturned means the item came back to the warehouse and
	// is available for the next shift.
	EquipmentReturned
)

// String returns a human-readable label for the equipment status.
func (s EquipmentStatus) String() string {
	switch s {
	case EquipmentInStock:
		return "in-stock"
	case EquipmentLocked:
		return "locked"
	case EquipmentIssued:
		return "issued"
	case EquipmentReturned:
		return "returned"
	default:
		return "unknown"
	}
}

// Equipment is a single piece of gear tracked by serial number.
type Equipment struct {
	ID     string
	Type   EquipmentType
	Status EquipmentStatus
	Holder string // ranger ID when issued, issue ID when locked
}

// IssueStatus enumerates the lifecycle of an equipment issue request.
type IssueStatus int

const (
	// IssueSubmitted means the ranger sent the request; inventory may or
	// may not have been locked yet.
	IssueSubmitted IssueStatus = iota
	// IssueLocked means inventory was reserved for this issue.
	IssueLocked
	// IssueConfirmed means the issue was finalised; items are now issued.
	IssueConfirmed
	// IssueWaitlisted means the requested items were unavailable and the
	// request is queued behind earlier submissions.
	IssueWaitlisted
	// IssueRolledBack means the lock was released (e.g. client disconnect).
	IssueRolledBack
	// IssueCancelled means the ranger withdrew the request.
	IssueCancelled
)

// String returns a human-readable label for the issue status.
func (s IssueStatus) String() string {
	switch s {
	case IssueSubmitted:
		return "submitted"
	case IssueLocked:
		return "locked"
	case IssueConfirmed:
		return "confirmed"
	case IssueWaitlisted:
		return "waitlisted"
	case IssueRolledBack:
		return "rolled-back"
	case IssueCancelled:
		return "cancelled"
	default:
		return "unknown"
	}
}

// EquipmentIssue is a ranger's request to draw gear from the warehouse.
type EquipmentIssue struct {
	ID             string
	TaskID         string
	RangerID       string
	RequestedTypes []EquipmentType
	ItemIDs        []string
	Status         IssueStatus
	SubmittedAt    time.Time
	ConfirmedAt    time.Time
	ReturnedAt     time.Time
	IdempotencyKey string
}

// CanConfirm reports whether the issue may be finalised.
func (i *EquipmentIssue) CanConfirm() bool {
	return i.Status == IssueLocked
}

// Confirm transitions the issue to the confirmed state.
func (i *EquipmentIssue) Confirm(now time.Time) error {
	if !i.CanConfirm() {
		return fmt.Errorf("cannot confirm issue in %s state", i.Status)
	}
	i.Status = IssueConfirmed
	i.ConfirmedAt = now
	return nil
}

// MarkReturned records that all items in this issue were returned.
func (i *EquipmentIssue) MarkReturned(now time.Time) {
	i.ReturnedAt = now
}

// IsReturned reports whether the issue's items have been returned.
func (i *EquipmentIssue) IsReturned() bool {
	return !i.ReturnedAt.IsZero()
}

// TrackPoint is a single GPS reading transmitted during a patrol.
type TrackPoint struct {
	ID         string
	TaskID     string
	RangerID   string
	Latitude   float64
	Longitude  float64
	RecordedAt time.Time
	UploadedAt time.Time
	Cached     bool
}

// Notification is an in-system message directed at a staff role.
type Notification struct {
	ID        string
	Topic     string
	Message   string
	Audience  string // "warehouse-keeper", "station-master", "captain"
	CreatedAt time.Time
}

// TrackInterval is how often rangers must report their position.
const TrackInterval = 30 * time.Minute

// DefaultSafetyThreshold is the stock floor below which issue is frozen.
const DefaultSafetyThreshold = 2

// Sentinel business errors shared across layers.
var (
	// ErrNotFound is returned when an entity does not exist.
	ErrNotFound = errors.New("entity not found")
	// ErrConflict signals a uniqueness or state conflict.
	ErrConflict = errors.New("conflict")
	// ErrGridConflict means a patrol group already occupies the grid slot.
	ErrGridConflict = errors.New("grid time slot already occupied")
	// ErrInventoryFrozen means stock is below the safety threshold.
	ErrInventoryFrozen = errors.New("inventory frozen below safety threshold")
	// ErrEquipmentUnavailable means requested gear is out of stock.
	ErrEquipmentUnavailable = errors.New("equipment unavailable")
	// ErrPreviousShiftNotReturned means the ranger still holds gear.
	ErrPreviousShiftNotReturned = errors.New("previous shift equipment not returned")
	// ErrIdempotentReplay means the idempotency key was already used.
	ErrIdempotentReplay = errors.New("idempotent replay")
	// ErrSignalLost means the tracking upload could not reach the server.
	ErrSignalLost = errors.New("signal lost, track cached locally")
)
