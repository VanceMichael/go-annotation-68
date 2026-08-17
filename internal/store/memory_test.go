package store

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/hualong/patrol-server/internal/domain"
)

// newTestStore returns a store with thresholds set to 0 so that tests focused
// on locking and contention are not blocked by the inventory freeze rule.
func newTestStore() *MemoryStore {
	s := NewMemoryStore()
	for _, t := range []domain.EquipmentType{
		domain.EquipmentWalkieTalkie,
		domain.EquipmentGPSLocator,
		domain.EquipmentEmergencyPack,
	} {
		s.SetSafetyThreshold(t, 0)
	}
	return s
}

func mustSaveEquipment(t *testing.T, s *MemoryStore, id string, typ domain.EquipmentType) {
	t.Helper()
	if err := s.SaveEquipment(&domain.Equipment{ID: id, Type: typ, Status: domain.EquipmentInStock}); err != nil {
		t.Fatalf("save equipment %s: %v", id, err)
	}
}

func TestSaveTaskGridConflict(t *testing.T) {
	s := newTestStore()
	now := time.Date(2026, 3, 15, 8, 0, 0, 0, time.UTC)
	slot := domain.TimeSlot{Start: now, End: now.Add(8 * time.Hour)}

	task1 := &domain.PatrolTask{ID: "t1", GridID: "grid-A", RangerIDs: []string{"r1"}, Slot: slot, Status: domain.PatrolTaskAssigned}
	if err := s.SaveTask(task1); err != nil {
		t.Fatalf("save task1: %v", err)
	}

	// Same grid, overlapping slot → conflict.
	task2 := &domain.PatrolTask{ID: "t2", GridID: "grid-A", RangerIDs: []string{"r2"}, Slot: slot, Status: domain.PatrolTaskAssigned}
	if err := s.SaveTask(task2); !errors.Is(err, domain.ErrGridConflict) {
		t.Fatalf("expected grid conflict, got %v", err)
	}

	// Different grid → OK.
	task3 := &domain.PatrolTask{ID: "t3", GridID: "grid-B", RangerIDs: []string{"r3"}, Slot: slot, Status: domain.PatrolTaskAssigned}
	if err := s.SaveTask(task3); err != nil {
		t.Fatalf("save task3: %v", err)
	}

	// Same grid, non-overlapping slot → OK.
	later := domain.TimeSlot{Start: now.Add(8 * time.Hour), End: now.Add(16 * time.Hour)}
	task4 := &domain.PatrolTask{ID: "t4", GridID: "grid-A", RangerIDs: []string{"r4"}, Slot: later, Status: domain.PatrolTaskAssigned}
	if err := s.SaveTask(task4); err != nil {
		t.Fatalf("save task4: %v", err)
	}
}

func TestTryLockItemsSubmissionTimePriority(t *testing.T) {
	s := newTestStore()
	mustSaveEquipment(t, s, "wt-1", domain.EquipmentWalkieTalkie)

	// Issue B is submitted later (T2) but its goroutine runs first and
	// acquires the lock first.
	t2 := time.Date(2026, 3, 15, 9, 0, 0, 0, time.UTC)
	issueB := &domain.EquipmentIssue{
		ID: "issue-B", RangerID: "ranger-B",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		SubmittedAt:    t2,
	}
	if err := s.TryLockItems(issueB); err != nil {
		t.Fatalf("lock B: %v", err)
	}
	if issueB.Status != domain.IssueLocked {
		t.Fatalf("B should be locked, got %s", issueB.Status)
	}

	// Issue A is submitted earlier (T1) but its goroutine runs second.
	t1 := t2.Add(-1 * time.Minute)
	issueA := &domain.EquipmentIssue{
		ID: "issue-A", RangerID: "ranger-A",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		SubmittedAt:    t1,
	}
	if err := s.TryLockItems(issueA); err != nil {
		t.Fatalf("lock A: %v", err)
	}

	// A should steal the item because it has the earlier submission time.
	// Check stored state (not the local pointer) because the steal logic
	// modifies the stored clone, not the original.
	storedA, _ := s.GetIssue("issue-A")
	if storedA.Status != domain.IssueLocked {
		t.Fatalf("A should be locked (earlier submission), got %s", storedA.Status)
	}
	storedB, _ := s.GetIssue("issue-B")
	if storedB.Status != domain.IssueWaitlisted {
		t.Fatalf("B should be waitlisted (later submission), got %s", storedB.Status)
	}
}

func TestReleaseIssueLockPromotesWaitlist(t *testing.T) {
	s := newTestStore()
	mustSaveEquipment(t, s, "wt-1", domain.EquipmentWalkieTalkie)

	t1 := time.Date(2026, 3, 15, 8, 0, 0, 0, time.UTC)
	t2 := t1.Add(1 * time.Minute)

	issueA := &domain.EquipmentIssue{ID: "A", RangerID: "rA", RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie}, SubmittedAt: t1}
	issueB := &domain.EquipmentIssue{ID: "B", RangerID: "rB", RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie}, SubmittedAt: t2}

	if err := s.TryLockItems(issueA); err != nil {
		t.Fatalf("lock A: %v", err)
	}
	if err := s.TryLockItems(issueB); err == nil {
		t.Fatal("B should fail (no stock)")
	}
	if issueB.Status != domain.IssueWaitlisted {
		t.Fatalf("B should be waitlisted, got %s", issueB.Status)
	}

	// Rollback A → B should be promoted.
	promoted := s.ReleaseIssueLock("A")
	if len(promoted) != 1 || promoted[0].ID != "B" {
		t.Fatalf("expected B promoted, got %v", promoted)
	}
	storedB, _ := s.GetIssue("B")
	if storedB.Status != domain.IssueLocked {
		t.Fatalf("B should be locked after promotion, got %s", storedB.Status)
	}
	storedA, _ := s.GetIssue("A")
	if storedA.Status != domain.IssueRolledBack {
		t.Fatalf("A should be rolled back, got %s", storedA.Status)
	}
}

func TestIdempotencyKeyReplay(t *testing.T) {
	s := newTestStore()
	mustSaveEquipment(t, s, "wt-1", domain.EquipmentWalkieTalkie)

	now := time.Date(2026, 3, 15, 8, 0, 0, 0, time.UTC)
	issue1 := &domain.EquipmentIssue{
		ID: "issue-1", RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		SubmittedAt:    now, IdempotencyKey: "key-abc",
	}
	if err := s.TryLockItems(issue1); err != nil {
		t.Fatalf("first submit: %v", err)
	}

	// Replay with the same key → rejected.
	issue2 := &domain.EquipmentIssue{
		ID: "issue-2", RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		SubmittedAt:    now, IdempotencyKey: "key-abc",
	}
	if err := s.TryLockItems(issue2); !errors.Is(err, domain.ErrIdempotentReplay) {
		t.Fatalf("expected idempotent replay error, got %v", err)
	}

	// The original issue is still the one stored.
	existing, ok := s.GetIssueByIdempotencyKey("key-abc")
	if !ok || existing.ID != "issue-1" {
		t.Fatalf("expected original issue, got %v", existing)
	}
}

func TestInventoryFreezeBelowThreshold(t *testing.T) {
	s := NewMemoryStore() // default thresholds (2)
	mustSaveEquipment(t, s, "wt-1", domain.EquipmentWalkieTalkie)
	if !s.IsInventoryFrozen() {
		t.Fatal("expected frozen with 1 < 2")
	}

	now := time.Date(2026, 3, 15, 8, 0, 0, 0, time.UTC)
	issue := &domain.EquipmentIssue{
		ID: "i1", RangerID: "r1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		SubmittedAt:    now,
	}
	if err := s.TryLockItems(issue); !errors.Is(err, domain.ErrInventoryFrozen) {
		t.Fatalf("expected inventory frozen, got %v", err)
	}

	// Restock above threshold → unfrozen.
	mustSaveEquipment(t, s, "wt-2", domain.EquipmentWalkieTalkie)
	mustSaveEquipment(t, s, "wt-3", domain.EquipmentWalkieTalkie)
	if s.IsInventoryFrozen() {
		t.Fatal("expected unfrozen after restock")
	}
}

func TestConcurrentEquipmentLockNoRace(t *testing.T) {
	s := newTestStore()
	mustSaveEquipment(t, s, "wt-1", domain.EquipmentWalkieTalkie)

	base := time.Date(2026, 3, 15, 8, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			issue := &domain.EquipmentIssue{
				ID:             fmt.Sprintf("issue-%d", idx),
				RangerID:       fmt.Sprintf("ranger-%d", idx),
				RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
				SubmittedAt:    base.Add(time.Duration(idx) * time.Millisecond),
			}
			_ = s.TryLockItems(issue)
		}(i)
	}
	wg.Wait()

	// Check final statuses: exactly 1 should be locked (the earliest submission).
	lockedCount := 0
	waitlistedCount := 0
	for i := 0; i < 20; i++ {
		issue, err := s.GetIssue(fmt.Sprintf("issue-%d", i))
		if err != nil {
			t.Fatalf("get issue %d: %v", i, err)
		}
		switch issue.Status {
		case domain.IssueLocked:
			lockedCount++
		case domain.IssueWaitlisted:
			waitlistedCount++
		}
	}

	if lockedCount != 1 {
		t.Fatalf("expected exactly 1 locked, got %d", lockedCount)
	}
	if lockedCount+waitlistedCount != 20 {
		t.Fatalf("expected 20 accounted, got %d", lockedCount+waitlistedCount)
	}
}

func TestHasUnreturnedEquipment(t *testing.T) {
	s := newTestStore()
	mustSaveEquipment(t, s, "wt-1", domain.EquipmentWalkieTalkie)

	now := time.Date(2026, 3, 15, 8, 0, 0, 0, time.UTC)
	issue := &domain.EquipmentIssue{
		ID: "i1", RangerID: "ranger-1",
		RequestedTypes: []domain.EquipmentType{domain.EquipmentWalkieTalkie},
		SubmittedAt:    now,
	}
	if err := s.TryLockItems(issue); err != nil {
		t.Fatalf("lock: %v", err)
	}
	if err := s.ConfirmIssueItems("i1", now); err != nil {
		t.Fatalf("confirm: %v", err)
	}

	if !s.HasUnreturnedEquipment("ranger-1", domain.EquipmentWalkieTalkie) {
		t.Fatal("ranger should have unreturned walkie-talkie")
	}

	// Return the item.
	if err := s.ReturnItems("i1", issue.ItemIDs, now.Add(time.Hour)); err != nil {
		t.Fatalf("return: %v", err)
	}
	if s.HasUnreturnedEquipment("ranger-1", domain.EquipmentWalkieTalkie) {
		t.Fatal("ranger should not have unreturned walkie-talkie after return")
	}
}
