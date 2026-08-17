// Package store provides the persistence abstraction for the patrol system.
//
// The Store interface groups every atomic operation the application services
// need. The in-memory implementation (see memory.go) guards all access with a
// single mutex so that grid exclusivity, equipment locking, idempotency and
// waitlist promotion are race-free.
package store

import (
	"time"

	"github.com/hualong/patrol-server/internal/domain"
)

// Store is the persistence port used by the service and job layers.
type Store interface {
	// ---- ID generation ----

	// NextID returns a unique identifier with the given prefix.
	NextID(prefix string) string

	// ---- Patrol tasks ----

	// SaveTask persists a patrol task. It rejects the write when another
	// non-terminal task already occupies the same grid and overlapping slot.
	SaveTask(task *domain.PatrolTask) error
	// GetTask loads a task by ID.
	GetTask(id string) (*domain.PatrolTask, error)
	// ListTasks returns all tasks.
	ListTasks() []*domain.PatrolTask
	// UpdateTask overwrites a stored task.
	UpdateTask(task *domain.PatrolTask) error
	// HasConflictingTask reports whether a non-terminal task for the same
	// grid overlaps the given slot (excluding excludeID).
	HasConflictingTask(gridID string, slot domain.TimeSlot, excludeID string) bool

	// ---- Equipment ----

	// SaveEquipment registers a piece of gear.
	SaveEquipment(eq *domain.Equipment) error
	// GetEquipment loads gear by serial number.
	GetEquipment(id string) (*domain.Equipment, error)
	// ListEquipment returns all gear.
	ListEquipment() []*domain.Equipment
	// SetSafetyThreshold sets the stock floor for a type.
	SetSafetyThreshold(t domain.EquipmentType, n int)
	// InStockCount returns how many items of a type are in stock.
	InStockCount(t domain.EquipmentType) int
	// IsInventoryFrozen reports whether any type is below its threshold.
	IsInventoryFrozen() bool

	// ---- Equipment issues (atomic) ----

	// TryLockItems attempts to reserve gear for an issue. On success the
	// issue is set to Locked. When items are unavailable the issue is
	// waitlisted. The operation honours submission-time priority: if a
	// later-submitted issue currently holds the items, the lock is stolen.
	TryLockItems(issue *domain.EquipmentIssue) error
	// GetIssue loads an issue by ID.
	GetIssue(id string) (*domain.EquipmentIssue, error)
	// GetIssueByIdempotencyKey returns an issue previously submitted with
	// the given key, or nil when absent.
	GetIssueByIdempotencyKey(key string) (*domain.EquipmentIssue, bool)
	// ListIssues returns all issues.
	ListIssues() []*domain.EquipmentIssue
	// ListIssuesByRanger returns confirmed issues for a ranger.
	ListIssuesByRanger(rangerID string) []*domain.EquipmentIssue
	// ReleaseIssueLock rolls back a locked issue, returns items to stock
	// and promotes eligible waitlisted issues. Returns the promoted issues.
	ReleaseIssueLock(issueID string) []*domain.EquipmentIssue
	// ConfirmIssueItems finalises a locked issue, marking items as issued.
	ConfirmIssueItems(issueID string, now time.Time) error
	// ReturnItems returns issued gear back to stock and records the return.
	ReturnItems(issueID string, itemIDs []string, now time.Time) error
	// HasUnreturnedEquipment reports whether the ranger still holds gear
	// of the given type from a previous confirmed issue.
	HasUnreturnedEquipment(rangerID string, typ domain.EquipmentType) bool

	// ---- Anomalies ----

	// SaveAnomaly persists an anomaly report.
	SaveAnomaly(a *domain.Anomaly) error
	// GetAnomaly loads an anomaly by ID.
	GetAnomaly(id string) (*domain.Anomaly, error)
	// UpdateAnomaly overwrites a stored anomaly.
	UpdateAnomaly(a *domain.Anomaly) error
	// ListAnomalies returns all anomalies.
	ListAnomalies() []*domain.Anomaly
	// ListOverdueAnomalies returns Level-1 anomalies past the deadline.
	ListOverdueAnomalies(now time.Time) []*domain.Anomaly

	// ---- Attendance ----

	// SaveAttendance persists an attendance record.
	SaveAttendance(a *domain.Attendance) error
	// GetAttendance loads attendance for a task+ranger.
	GetAttendance(taskID, rangerID string) (*domain.Attendance, error)
	// ListAttendanceByTask returns all attendance for a task.
	ListAttendanceByTask(taskID string) []*domain.Attendance

	// ---- Tracks ----

	// SaveTrack persists a successfully uploaded track point.
	SaveTrack(point *domain.TrackPoint) error
	// ListTracks returns track points for a task.
	ListTracks(taskID string) []*domain.TrackPoint
	// CacheTrack stores a track point in the local replay buffer.
	CacheTrack(point *domain.TrackPoint) error
	// ListCachedTracks returns buffered track points.
	ListCachedTracks() []*domain.TrackPoint
	// ClearCachedTracks removes the given buffered points by ID.
	ClearCachedTracks(ids []string)

	// ---- Notifications ----

	// AddNotification records a notification for a staff role.
	AddNotification(n domain.Notification)
	// ListNotifications returns all notifications.
	ListNotifications() []domain.Notification
}
