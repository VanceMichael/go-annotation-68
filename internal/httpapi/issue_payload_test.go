package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestHTTPIssuePayloadAlwaysCarriesItemArray pins the JSON contract the ranger
// terminal relies on: every issue payload must expose item_ids as a JSON
// array, including issues that currently hold no gear, so the client can
// iterate the field without a type check.
func TestHTTPIssuePayloadAlwaysCarriesItemArray(t *testing.T) {
	srv, _ := newTestServer()
	handler := srv.NewRouter()

	rr := doRequest(t, handler, "POST", "/api/equipment", map[string]any{
		"type": "walkie-talkie", "count": 3,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("register equipment: %d %s", rr.Code, rr.Body.String())
	}

	rr = doRequest(t, handler, "POST", "/api/issues", map[string]any{
		"task_id":         "task-1",
		"ranger_id":       "ranger-1",
		"requested_types": []string{"walkie-talkie"},
		"idempotency_key": "idem-payload-1",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("submit issue: %d %s", rr.Code, rr.Body.String())
	}
	var submitted map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &submitted); err != nil {
		t.Fatalf("decode submit response: %v", err)
	}
	issueID := submitted["issue"].(map[string]any)["id"].(string)

	// The terminal dropped the connection before confirming, so the lock is
	// rolled back and the issue no longer holds any gear.
	rr = doRequest(t, handler, "POST", "/api/issues/"+issueID+"/rollback", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("rollback: %d %s", rr.Code, rr.Body.String())
	}

	assertItemIDsIsArray := func(t *testing.T, label string, payload map[string]any) {
		t.Helper()
		raw, ok := payload["item_ids"]
		if !ok {
			t.Fatalf("%s: item_ids missing from payload %v", label, payload)
		}
		if _, ok := raw.([]any); !ok {
			t.Fatalf("%s: item_ids must be a JSON array, got %#v", label, raw)
		}
	}

	rr = doRequest(t, handler, "GET", "/api/issues/"+issueID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("get issue: %d %s", rr.Code, rr.Body.String())
	}
	var detail map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode issue detail: %v", err)
	}
	assertItemIDsIsArray(t, "GET /api/issues/{id}", detail)

	rr = doRequest(t, handler, "GET", "/api/issues", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list issues: %d %s", rr.Code, rr.Body.String())
	}
	var list []map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode issue list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 issue in the list, got %d", len(list))
	}
	assertItemIDsIsArray(t, "GET /api/issues", list[0])
}
