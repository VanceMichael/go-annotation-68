package store

import (
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hualong/patrol-server/internal/domain"
)

// MemoryStore is a mutex-guarded in-memory implementation of Store.
//
// Every mutating operation acquires s.mu, which guarantees that grid
// exclusivity, equipment locking, idempotency and waitlist promotion are
// observed atomically by concurrent callers.
type MemoryStore struct {
	mu sync.Mutex

	tasks      map[string]*domain.PatrolTask
	equipment  map[string]*domain.Equipment
	issues     map[string]*domain.EquipmentIssue
	anomalies  map[string]*domain.Anomaly
	attendance map[string]*domain.Attendance
	tracks     map[string][]*domain.TrackPoint
	trackCache []*domain.TrackPoint

	notifs []domain.Notification

	issuesByIdemKey map[string]string
	waitlist        []*domain.EquipmentIssue

	safetyThreshold map[domain.EquipmentType]int

	idCounter int64
}

// NewMemoryStore creates an empty store with default safety thresholds.
func NewMemoryStore() *MemoryStore {
	s := &MemoryStore{
		tasks:           make(map[string]*domain.PatrolTask),
		equipment:       make(map[string]*domain.Equipment),
		issues:          make(map[string]*domain.EquipmentIssue),
		anomalies:       make(map[string]*domain.Anomaly),
		attendance:      make(map[string]*domain.Attendance),
		tracks:          make(map[string][]*domain.TrackPoint),
		issuesByIdemKey: make(map[string]string),
		safetyThreshold: make(map[domain.EquipmentType]int),
	}
	for _, t := range []domain.EquipmentType{
		domain.EquipmentWalkieTalkie,
		domain.EquipmentGPSLocator,
		domain.EquipmentEmergencyPack,
	} {
		s.safetyThreshold[t] = domain.DefaultSafetyThreshold
	}
	return s
}

// Compile-time assertion that MemoryStore implements Store.
var _ Store = (*MemoryStore)(nil)

// ---- ID generation ----

// NextID returns a unique identifier with the given prefix.
func (s *MemoryStore) NextID(prefix string) string {
	n := atomic.AddInt64(&s.idCounter, 1)
	return fmt.Sprintf("%s-%d", prefix, n)
}

func (s *MemoryStore) nextIDLocked(prefix string) string {
	s.idCounter++
	return fmt.Sprintf("%s-%d", prefix, s.idCounter)
}

// ---- Patrol tasks ----

// SaveTask persists a patrol task, rejecting grid/slot conflicts.
func (s *MemoryStore) SaveTask(task *domain.PatrolTask) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hasConflictingTaskLocked(task.GridID, task.Slot, task.ID) {
		return domain.ErrGridConflict
	}
	s.tasks[task.ID] = task
	return nil
}

// GetTask loads a task by ID.
func (s *MemoryStore) GetTask(id string) (*domain.PatrolTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneTask(t), nil
}

// ListTasks returns all tasks.
func (s *MemoryStore) ListTasks() []*domain.PatrolTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.PatrolTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, cloneTask(t))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// UpdateTask overwrites a stored task.
func (s *MemoryStore) UpdateTask(task *domain.PatrolTask) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[task.ID]; !ok {
		return domain.ErrNotFound
	}
	s.tasks[task.ID] = task
	return nil
}

// HasConflictingTask reports whether a non-terminal task for the same grid
// overlaps the given slot.
func (s *MemoryStore) HasConflictingTask(gridID string, slot domain.TimeSlot, excludeID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasConflictingTaskLocked(gridID, slot, excludeID)
}

func (s *MemoryStore) hasConflictingTaskLocked(gridID string, slot domain.TimeSlot, excludeID string) bool {
	for _, t := range s.tasks {
		if t.ID == excludeID {
			continue
		}
		if t.GridID != gridID {
			continue
		}
		if t.Status == domain.PatrolTaskCancelled || t.Status == domain.PatrolTaskCompleted {
			continue
		}
		if t.Slot.Overlaps(slot) {
			return true
		}
	}
	return false
}

// ---- Equipment ----

// SaveEquipment registers a piece of gear.
func (s *MemoryStore) SaveEquipment(eq *domain.Equipment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.equipment[eq.ID]; ok {
		return domain.ErrConflict
	}
	s.equipment[eq.ID] = eq
	return nil
}

// GetEquipment loads gear by serial number.
func (s *MemoryStore) GetEquipment(id string) (*domain.Equipment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	eq, ok := s.equipment[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneEquipment(eq), nil
}

// ListEquipment returns all gear sorted by ID for determinism.
func (s *MemoryStore) ListEquipment() []*domain.Equipment {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.Equipment, 0, len(s.equipment))
	for _, eq := range s.equipment {
		out = append(out, cloneEquipment(eq))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// SetSafetyThreshold sets the stock floor for a type.
func (s *MemoryStore) SetSafetyThreshold(t domain.EquipmentType, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.safetyThreshold[t] = n
}

// InStockCount returns how many items of a type are in stock.
func (s *MemoryStore) InStockCount(t domain.EquipmentType) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inStockCountLocked(t)
}

func (s *MemoryStore) inStockCountLocked(t domain.EquipmentType) int {
	count := 0
	for _, eq := range s.equipment {
		if eq.Type == t && eq.Status == domain.EquipmentInStock {
			count++
		}
	}
	return count
}

// IsInventoryFrozen reports whether any type is below its threshold.
func (s *MemoryStore) IsInventoryFrozen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isFrozenLocked()
}

func (s *MemoryStore) isFrozenLocked() bool {
	// Only check types that have at least one item registered, so an
	// unregistered gear class never causes a false freeze.
	seen := make(map[domain.EquipmentType]bool)
	for _, eq := range s.equipment {
		seen[eq.Type] = true
	}
	for t, threshold := range s.safetyThreshold {
		if !seen[t] {
			continue
		}
		if s.inStockCountLocked(t) < threshold {
			return true
		}
	}
	return false
}

// isFrozenForTypesLocked reports whether any of the given types is below its
// safety threshold. Only requested types are checked so a shortage of one
// gear class does not block issue of another.
func (s *MemoryStore) isFrozenForTypesLocked(types []domain.EquipmentType) bool {
	seen := make(map[domain.EquipmentType]bool, len(types))
	for _, t := range types {
		seen[t] = true
	}
	for t := range seen {
		if s.inStockCountLocked(t) < s.safetyThreshold[t] {
			return true
		}
	}
	return false
}

func (s *MemoryStore) sortedEquipmentIDs() []string {
	ids := make([]string, 0, len(s.equipment))
	for id := range s.equipment {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ---- Equipment issues (atomic) ----

// TryLockItems attempts to reserve gear for an issue.
func (s *MemoryStore) TryLockItems(issue *domain.EquipmentIssue) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Idempotency: reject duplicate submission of the same key.
	if issue.IdempotencyKey != "" {
		if _, ok := s.issuesByIdemKey[issue.IdempotencyKey]; ok {
			return domain.ErrIdempotentReplay
		}
	}

	// Inventory freeze: block issue when stock is below the safety floor.
	if s.isFrozenForTypesLocked(issue.RequestedTypes) {
		s.addNotifLocked(domain.Notification{
			ID:        s.nextIDLocked("notif"),
			Topic:     "inventory-frozen",
			Message:   "equipment stock below safety threshold; issue frozen",
			Audience:  "warehouse-keeper",
			CreatedAt: issue.SubmittedAt,
		})
		return domain.ErrInventoryFrozen
	}

	// Reserve the idempotency key before allocation to prevent concurrent
	// duplicates. The issue itself is persisted after its final state is known.
	if issue.IdempotencyKey != "" {
		s.issuesByIdemKey[issue.IdempotencyKey] = issue.ID
	}

	allocated, err := s.tryAllocateWithSteal(issue)
	if err != nil {
		issue.Status = domain.IssueWaitlisted
		issue.ItemIDs = nil
		s.issues[issue.ID] = cloneIssue(issue)
		s.insertWaitlist(s.issues[issue.ID])
		return err
	}

	for _, id := range allocated {
		eq := s.equipment[id]
		eq.Status = domain.EquipmentLocked
		eq.Holder = issue.ID
	}
	issue.ItemIDs = allocated
	issue.Status = domain.IssueLocked
	s.issues[issue.ID] = cloneIssue(issue)

	// If this allocation dropped stock below the floor, notify the keeper.
	if s.isFrozenForTypesLocked(issue.RequestedTypes) {
		s.addNotifLocked(domain.Notification{
			ID:        s.nextIDLocked("notif"),
			Topic:     "inventory-low",
			Message:   "stock dropped below safety threshold after issue",
			Audience:  "warehouse-keeper",
			CreatedAt: issue.SubmittedAt,
		})
	}
	return nil
}

// tryAllocateWithSteal collects in-stock items first; when stock is
// insufficient it steals locked items from later-submitted issues.
func (s *MemoryStore) tryAllocateWithSteal(issue *domain.EquipmentIssue) ([]string, error) {
	needByType := make(map[domain.EquipmentType]int)
	for _, t := range issue.RequestedTypes {
		needByType[t]++
	}

	allocated := make([]string, 0, len(issue.RequestedTypes))
	haveByType := make(map[domain.EquipmentType]int)

	for t, need := range needByType {
		// Phase 1: take from in-stock items.
		for _, id := range s.sortedEquipmentIDs() {
			if haveByType[t] >= need {
				break
			}
			eq := s.equipment[id]
			if eq.Type == t && eq.Status == domain.EquipmentInStock {
				allocated = append(allocated, id)
				haveByType[t]++
			}
		}

		// Phase 2: steal from later-submitted locked issues.
		if haveByType[t] < need {
			for _, id := range s.sortedEquipmentIDs() {
				if haveByType[t] >= need {
					break
				}
				eq := s.equipment[id]
				if eq.Type != t || eq.Status != domain.EquipmentLocked {
					continue
				}
				holder := s.issues[eq.Holder]
				if holder == nil || !holder.SubmittedAt.After(issue.SubmittedAt) {
					continue
				}
				// Steal: detach from the holder and give to this issue.
				holder.ItemIDs = removeString(holder.ItemIDs, id)
				if len(holder.ItemIDs) == 0 {
					holder.Status = domain.IssueWaitlisted
					s.insertWaitlist(holder)
				}
				eq.Holder = issue.ID
				allocated = append(allocated, id)
				haveByType[t]++
			}
		}

		if haveByType[t] < need {
			return nil, domain.ErrEquipmentUnavailable
		}
	}
	return allocated, nil
}

// allocateFromStock collects only in-stock items (no stealing). Used during
// waitlist promotion so earlier submissions never displace later ones.
func (s *MemoryStore) allocateFromStock(issue *domain.EquipmentIssue) ([]string, error) {
	needByType := make(map[domain.EquipmentType]int)
	for _, t := range issue.RequestedTypes {
		needByType[t]++
	}

	allocated := make([]string, 0, len(issue.RequestedTypes))
	haveByType := make(map[domain.EquipmentType]int)

	for t, need := range needByType {
		for _, id := range s.sortedEquipmentIDs() {
			if haveByType[t] >= need {
				break
			}
			eq := s.equipment[id]
			if eq.Type == t && eq.Status == domain.EquipmentInStock {
				allocated = append(allocated, id)
				haveByType[t]++
			}
		}
		if haveByType[t] < need {
			return nil, domain.ErrEquipmentUnavailable
		}
	}
	return allocated, nil
}

// insertWaitlist inserts an issue maintaining ascending SubmittedAt order.
func (s *MemoryStore) insertWaitlist(issue *domain.EquipmentIssue) {
	idx := sort.Search(len(s.waitlist), func(i int) bool {
		return !s.waitlist[i].SubmittedAt.Before(issue.SubmittedAt)
	})
	s.waitlist = append(s.waitlist, nil)
	copy(s.waitlist[idx+1:], s.waitlist[idx:])
	s.waitlist[idx] = issue
}

// GetIssue loads an issue by ID.
func (s *MemoryStore) GetIssue(id string) (*domain.EquipmentIssue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	issue, ok := s.issues[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneIssue(issue), nil
}

// GetIssueByIdempotencyKey returns an issue previously submitted with the key.
func (s *MemoryStore) GetIssueByIdempotencyKey(key string) (*domain.EquipmentIssue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.issuesByIdemKey[key]
	if !ok {
		return nil, false
	}
	return cloneIssue(s.issues[id]), true
}

// ListIssues returns all issues sorted by submission time.
func (s *MemoryStore) ListIssues() []*domain.EquipmentIssue {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.EquipmentIssue, 0, len(s.issues))
	for _, iss := range s.issues {
		out = append(out, cloneIssue(iss))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].SubmittedAt.Before(out[j].SubmittedAt)
	})
	return out
}

// ListIssuesByRanger returns confirmed issues for a ranger.
func (s *MemoryStore) ListIssuesByRanger(rangerID string) []*domain.EquipmentIssue {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.EquipmentIssue, 0)
	for _, iss := range s.issues {
		if iss.RangerID == rangerID {
			out = append(out, cloneIssue(iss))
		}
	}
	return out
}

// ReleaseIssueLock rolls back a locked issue and promotes the waitlist.
func (s *MemoryStore) ReleaseIssueLock(issueID string) []*domain.EquipmentIssue {
	s.mu.Lock()
	defer s.mu.Unlock()

	issue, ok := s.issues[issueID]
	if !ok {
		return nil
	}
	if issue.Status != domain.IssueLocked && issue.Status != domain.IssueSubmitted {
		return nil
	}

	// Release locked items back to stock.
	for _, id := range issue.ItemIDs {
		eq := s.equipment[id]
		if eq != nil && eq.Status == domain.EquipmentLocked {
			eq.Status = domain.EquipmentInStock
			eq.Holder = ""
		}
	}
	issue.ItemIDs = nil
	issue.Status = domain.IssueRolledBack

	// Promote waitlisted issues that can now be fulfilled.
	promoted := make([]*domain.EquipmentIssue, 0)
	remaining := make([]*domain.EquipmentIssue, 0)
	for _, w := range s.waitlist {
		allocated, err := s.allocateFromStock(w)
		if err != nil {
			remaining = append(remaining, w)
			continue
		}
		for _, id := range allocated {
			eq := s.equipment[id]
			eq.Status = domain.EquipmentLocked
			eq.Holder = w.ID
		}
		w.ItemIDs = allocated
		w.Status = domain.IssueLocked
		promoted = append(promoted, cloneIssue(w))
	}
	s.waitlist = remaining
	return promoted
}

// ConfirmIssueItems finalises a locked issue, marking items as issued.
func (s *MemoryStore) ConfirmIssueItems(issueID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	issue, ok := s.issues[issueID]
	if !ok {
		return domain.ErrNotFound
	}
	if issue.Status != domain.IssueLocked {
		return domain.ErrConflict
	}
	for _, id := range issue.ItemIDs {
		eq := s.equipment[id]
		if eq == nil || eq.Status != domain.EquipmentLocked {
			return domain.ErrConflict
		}
	}
	for _, id := range issue.ItemIDs {
		eq := s.equipment[id]
		eq.Status = domain.EquipmentIssued
		eq.Holder = issue.RangerID
	}
	issue.Status = domain.IssueConfirmed
	issue.ConfirmedAt = now
	return nil
}

// ReturnItems returns issued gear back to stock and records the return.
func (s *MemoryStore) ReturnItems(issueID string, itemIDs []string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	issue, ok := s.issues[issueID]
	if !ok {
		return domain.ErrNotFound
	}
	if issue.Status != domain.IssueConfirmed {
		return domain.ErrConflict
	}
	for _, id := range itemIDs {
		eq := s.equipment[id]
		if eq == nil {
			continue
		}
		if eq.Status == domain.EquipmentIssued || eq.Status == domain.EquipmentLocked {
			eq.Status = domain.EquipmentInStock
			eq.Holder = ""
		}
	}
	// Mark the issue returned when no issued items remain.
	allReturned := true
	for _, id := range issue.ItemIDs {
		eq := s.equipment[id]
		if eq != nil && eq.Status == domain.EquipmentIssued {
			allReturned = false
			break
		}
	}
	if allReturned {
		issue.MarkReturned(now)
	}
	return nil
}

// HasUnreturnedEquipment reports whether the ranger still holds gear of the
// given type from a previous confirmed issue.
func (s *MemoryStore) HasUnreturnedEquipment(rangerID string, typ domain.EquipmentType) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasUnreturnedEquipmentLocked(rangerID, typ)
}

func (s *MemoryStore) hasUnreturnedEquipmentLocked(rangerID string, typ domain.EquipmentType) bool {
	for _, issue := range s.issues {
		if issue.RangerID != rangerID || issue.Status != domain.IssueConfirmed {
			continue
		}
		if issue.IsReturned() {
			continue
		}
		for _, id := range issue.ItemIDs {
			eq := s.equipment[id]
			if eq != nil && eq.Type == typ && eq.Status == domain.EquipmentIssued {
				return true
			}
		}
	}
	return false
}

// ---- Anomalies ----

// SaveAnomaly persists an anomaly report.
func (s *MemoryStore) SaveAnomaly(a *domain.Anomaly) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.anomalies[a.ID]; ok {
		return domain.ErrConflict
	}
	s.anomalies[a.ID] = a
	return nil
}

// GetAnomaly loads an anomaly by ID.
func (s *MemoryStore) GetAnomaly(id string) (*domain.Anomaly, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.anomalies[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneAnomaly(a), nil
}

// UpdateAnomaly overwrites a stored anomaly.
func (s *MemoryStore) UpdateAnomaly(a *domain.Anomaly) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.anomalies[a.ID]; !ok {
		return domain.ErrNotFound
	}
	s.anomalies[a.ID] = a
	return nil
}

// ListAnomalies returns all anomalies sorted by report time.
func (s *MemoryStore) ListAnomalies() []*domain.Anomaly {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.Anomaly, 0, len(s.anomalies))
	for _, a := range s.anomalies {
		out = append(out, cloneAnomaly(a))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ReportedAt.Before(out[j].ReportedAt)
	})
	return out
}

// ListOverdueAnomalies returns Level-1 anomalies past the escalation deadline.
func (s *MemoryStore) ListOverdueAnomalies(now time.Time) []*domain.Anomaly {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.Anomaly, 0)
	for _, a := range s.anomalies {
		if a.ShouldEscalate(now) {
			out = append(out, cloneAnomaly(a))
		}
	}
	return out
}

// ---- Attendance ----

func attendanceKey(taskID, rangerID string) string {
	return taskID + "|" + rangerID
}

// SaveAttendance persists an attendance record.
func (s *MemoryStore) SaveAttendance(a *domain.Attendance) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attendance[attendanceKey(a.TaskID, a.RangerID)] = a
	return nil
}

// GetAttendance loads attendance for a task+ranger.
func (s *MemoryStore) GetAttendance(taskID, rangerID string) (*domain.Attendance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.attendance[attendanceKey(taskID, rangerID)]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneAttendance(a), nil
}

// ListAttendanceByTask returns all attendance for a task.
func (s *MemoryStore) ListAttendanceByTask(taskID string) []*domain.Attendance {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.Attendance, 0)
	for _, a := range s.attendance {
		if a.TaskID == taskID {
			out = append(out, cloneAttendance(a))
		}
	}
	return out
}

// ---- Tracks ----

// SaveTrack persists a successfully uploaded track point.
func (s *MemoryStore) SaveTrack(point *domain.TrackPoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	point.Cached = false
	s.tracks[point.TaskID] = append(s.tracks[point.TaskID], point)
	return nil
}

// ListTracks returns track points for a task sorted by recorded time.
func (s *MemoryStore) ListTracks(taskID string) []*domain.TrackPoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.tracks[taskID]
	out := make([]*domain.TrackPoint, 0, len(src))
	for _, p := range src {
		out = append(out, cloneTrackPoint(p))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].RecordedAt.Before(out[j].RecordedAt)
	})
	return out
}

// CacheTrack stores a track point in the local replay buffer.
func (s *MemoryStore) CacheTrack(point *domain.TrackPoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	point.Cached = true
	s.trackCache = append(s.trackCache, cloneTrackPoint(point))
	return nil
}

// ListCachedTracks returns buffered track points sorted by recorded time.
func (s *MemoryStore) ListCachedTracks() []*domain.TrackPoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.TrackPoint, 0, len(s.trackCache))
	for _, p := range s.trackCache {
		out = append(out, cloneTrackPoint(p))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].RecordedAt.Before(out[j].RecordedAt)
	})
	return out
}

// ClearCachedTracks removes the given buffered points by ID.
func (s *MemoryStore) ClearCachedTracks(ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	remove := make(map[string]bool, len(ids))
	for _, id := range ids {
		remove[id] = true
	}
	remaining := make([]*domain.TrackPoint, 0, len(s.trackCache))
	for _, p := range s.trackCache {
		if !remove[p.ID] {
			remaining = append(remaining, p)
		}
	}
	s.trackCache = remaining
}

// ---- Notifications ----

// AddNotification records a notification for a staff role.
func (s *MemoryStore) AddNotification(n domain.Notification) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addNotifLocked(n)
}

func (s *MemoryStore) addNotifLocked(n domain.Notification) {
	s.notifs = append(s.notifs, n)
}

// ListNotifications returns all notifications.
func (s *MemoryStore) ListNotifications() []domain.Notification {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]domain.Notification(nil), s.notifs...)
	return out
}

// ---- helpers ----

func removeString(slice []string, val string) []string {
	out := make([]string, 0, len(slice))
	for _, v := range slice {
		if v != val {
			out = append(out, v)
		}
	}
	return out
}
