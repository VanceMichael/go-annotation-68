package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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

func newTestServer() (*Server, *fakeClock) {
	st := store.NewMemoryStore()
	clock := newFakeClock()
	srv := NewServer(
		service.NewPatrolService(st, clock),
		service.NewEquipmentService(st, clock),
		service.NewTrackingService(st, clock),
		service.NewAlertService(st, clock),
		st,
	)
	return srv, clock
}

func doRequest(t *testing.T, handler http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func TestHTTPCreateActivateCompleteFlow(t *testing.T) {
	srv, clock := newTestServer()
	handler := srv.NewRouter()

	// Register equipment.
	rr := doRequest(t, handler, "POST", "/api/equipment", map[string]any{
		"type": "walkie-talkie", "count": 5,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("register equipment: %d %s", rr.Code, rr.Body.String())
	}

	// Create task.
	start := clock.Now().Format(time.RFC3339)
	end := clock.Now().Add(8 * time.Hour).Format(time.RFC3339)
	rr = doRequest(t, handler, "POST", "/api/tasks", map[string]any{
		"captain_id":  "cap-1",
		"grid_id":     "grid-A",
		"fire_season": 1,
		"ranger_ids":  []string{"ranger-1"},
		"slot_start":  start,
		"slot_end":    end,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create task: %d %s", rr.Code, rr.Body.String())
	}
	var task taskResponse
	json.Unmarshal(rr.Body.Bytes(), &task)
	if task.Status != "assigned" {
		t.Fatalf("expected assigned, got %s", task.Status)
	}

	// Activate.
	rr = doRequest(t, handler, "POST", "/api/tasks/"+task.ID+"/activate", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("activate: %d %s", rr.Code, rr.Body.String())
	}

	// Submit issue.
	rr = doRequest(t, handler, "POST", "/api/issues", map[string]any{
		"task_id":         task.ID,
		"ranger_id":       "ranger-1",
		"requested_types": []string{"walkie-talkie"},
		"idempotency_key": "idem-1",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("submit issue: %d %s", rr.Code, rr.Body.String())
	}
	var issueResp map[string]any
	json.Unmarshal(rr.Body.Bytes(), &issueResp)
	issue := issueResp["issue"].(map[string]any)
	if issue["status"] != "locked" {
		t.Fatalf("expected locked, got %v", issue["status"])
	}

	// Confirm issue.
	rr = doRequest(t, handler, "POST", "/api/issues/"+issue["id"].(string)+"/confirm", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", rr.Code, rr.Body.String())
	}

	// Patrol 5 hours.
	clock.Advance(5 * time.Hour)

	// Return equipment.
	itemIDs := issue["item_ids"].([]any)
	ids := make([]string, 0, len(itemIDs))
	for _, id := range itemIDs {
		ids = append(ids, id.(string))
	}
	rr = doRequest(t, handler, "POST", "/api/issues/"+issue["id"].(string)+"/return", map[string]any{
		"item_ids": ids,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("return: %d %s", rr.Code, rr.Body.String())
	}

	// Complete task.
	rr = doRequest(t, handler, "POST", "/api/tasks/"+task.ID+"/complete", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("complete: %d %s", rr.Code, rr.Body.String())
	}
	var completeResp map[string]any
	json.Unmarshal(rr.Body.Bytes(), &completeResp)
	taskPart := completeResp["task"].(map[string]any)
	if taskPart["status"] != "completed" {
		t.Fatalf("expected completed, got %v", taskPart["status"])
	}
	if completeResp["invalid_count"].(float64) != 0 {
		t.Fatal("expected 0 invalid attendance")
	}
}

func TestHTTPInvalidInput(t *testing.T) {
	srv, _ := newTestServer()
	handler := srv.NewRouter()

	// Missing required fields.
	rr := doRequest(t, handler, "POST", "/api/tasks", map[string]any{
		"captain_id": "cap-1",
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing fields, got %d", rr.Code)
	}

	// Invalid fire season.
	now := time.Now().Format(time.RFC3339)
	rr = doRequest(t, handler, "POST", "/api/tasks", map[string]any{
		"captain_id":  "cap-1",
		"grid_id":     "g",
		"fire_season": 9,
		"ranger_ids":  []string{"r1"},
		"slot_start":  now,
		"slot_end":    now,
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid fire season, got %d", rr.Code)
	}

	// Non-existent task.
	rr = doRequest(t, handler, "GET", "/api/tasks/nope", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}

func TestHTTPGridConflict(t *testing.T) {
	srv, clock := newTestServer()
	handler := srv.NewRouter()

	start := clock.Now().Format(time.RFC3339)
	end := clock.Now().Add(8 * time.Hour).Format(time.RFC3339)
	body := map[string]any{
		"captain_id":  "cap-1",
		"grid_id":     "grid-X",
		"fire_season": 1,
		"ranger_ids":  []string{"r1"},
		"slot_start":  start,
		"slot_end":    end,
	}

	rr := doRequest(t, handler, "POST", "/api/tasks", body)
	if rr.Code != http.StatusCreated {
		t.Fatalf("first create: %d", rr.Code)
	}

	// Overlapping slot same grid → 409.
	rr = doRequest(t, handler, "POST", "/api/tasks", body)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 grid conflict, got %d %s", rr.Code, rr.Body.String())
	}
}

func TestHTTPAnomalyReportAndList(t *testing.T) {
	srv, _ := newTestServer()
	handler := srv.NewRouter()

	rr := doRequest(t, handler, "POST", "/api/anomalies", map[string]any{
		"task_id":     "t1",
		"ranger_id":   "r1",
		"type":        "fire",
		"level":       1,
		"description": "smoke on ridge",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("report anomaly: %d %s", rr.Code, rr.Body.String())
	}

	var a anomalyResponse
	json.Unmarshal(rr.Body.Bytes(), &a)
	if a.Status != "reported" {
		t.Fatalf("expected reported, got %s", a.Status)
	}

	// List anomalies.
	rr = doRequest(t, handler, "GET", "/api/anomalies", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list: %d", rr.Code)
	}
	var list []anomalyResponse
	json.Unmarshal(rr.Body.Bytes(), &list)
	if len(list) != 1 {
		t.Fatalf("expected 1 anomaly, got %d", len(list))
	}

	// Acknowledge.
	rr = doRequest(t, handler, "POST", "/api/anomalies/"+a.ID+"/acknowledge", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("acknowledge: %d", rr.Code)
	}
	json.Unmarshal(rr.Body.Bytes(), &a)
	if a.Status != "acknowledged" {
		t.Fatalf("expected acknowledged, got %s", a.Status)
	}
}

func TestHTTPTrackUploadAndReplay(t *testing.T) {
	srv, clock := newTestServer()
	handler := srv.NewRouter()

	// Signal lost: upload returns 202 and caches.
	srv.Tracking.SetSignalLost(true)
	rr := doRequest(t, handler, "POST", "/api/tracks", map[string]any{
		"task_id":     "t1",
		"ranger_id":   "r1",
		"latitude":    30.5,
		"longitude":   104.1,
		"recorded_at": clock.Now().Format(time.RFC3339),
	})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("expected 202 cached, got %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), `"cached":true`) {
		t.Fatalf("expected cached flag, got %s", rr.Body.String())
	}

	// Signal recovered and replay.
	srv.Tracking.SetSignalLost(false)
	rr = doRequest(t, handler, "POST", "/api/tracks/replay", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("replay: %d", rr.Code)
	}
	var replay map[string]int
	json.Unmarshal(rr.Body.Bytes(), &replay)
	if replay["replayed"] != 1 {
		t.Fatalf("expected 1 replayed, got %d", replay["replayed"])
	}

	// Verify tracks are now retrievable.
	rr = doRequest(t, handler, "GET", "/api/tracks/t1", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("get tracks: %d", rr.Code)
	}
	var tracks []trackResponse
	json.Unmarshal(rr.Body.Bytes(), &tracks)
	if len(tracks) != 1 {
		t.Fatalf("expected 1 track, got %d", len(tracks))
	}
}

func TestHTTPHealth(t *testing.T) {
	srv, _ := newTestServer()
	handler := srv.NewRouter()

	rr := doRequest(t, handler, "GET", "/api/health", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("health: %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), "ok") {
		t.Fatalf("expected ok, got %s", rr.Body.String())
	}
}
