package httpapi

import (
	"net/http"
)

// NewRouter builds the mux with all routes wired to the Server.
func (s *Server) NewRouter() http.Handler {
	mux := http.NewServeMux()

	// Health
	mux.HandleFunc("GET /api/health", s.Health)

	// Patrol tasks
	mux.HandleFunc("POST /api/tasks", s.CreateTask)
	mux.HandleFunc("GET /api/tasks", s.ListTasks)
	mux.HandleFunc("GET /api/tasks/{id}", s.GetTask)
	mux.HandleFunc("POST /api/tasks/{id}/activate", s.ActivateTask)
	mux.HandleFunc("POST /api/tasks/{id}/complete", s.CompleteTask)
	mux.HandleFunc("POST /api/tasks/{id}/cancel", s.CancelTask)

	// Equipment
	mux.HandleFunc("POST /api/equipment", s.RegisterEquipment)
	mux.HandleFunc("GET /api/equipment", s.ListEquipment)
	mux.HandleFunc("GET /api/equipment/inventory", s.InventorySnapshot)
	mux.HandleFunc("POST /api/issues", s.SubmitIssue)
	mux.HandleFunc("GET /api/issues", s.ListIssues)
	mux.HandleFunc("GET /api/issues/{id}", s.GetIssue)
	mux.HandleFunc("POST /api/issues/{id}/confirm", s.ConfirmIssue)
	mux.HandleFunc("POST /api/issues/{id}/rollback", s.RollbackIssue)
	mux.HandleFunc("POST /api/issues/{id}/return", s.ReturnEquipment)

	// Tracking
	mux.HandleFunc("POST /api/tracks", s.UploadTrack)
	mux.HandleFunc("GET /api/tracks/{taskId}", s.GetTracks)
	mux.HandleFunc("POST /api/tracks/replay", s.ReplayCache)

	// Anomalies
	mux.HandleFunc("POST /api/anomalies", s.ReportAnomaly)
	mux.HandleFunc("GET /api/anomalies", s.ListAnomalies)
	mux.HandleFunc("GET /api/anomalies/{id}", s.GetAnomaly)
	mux.HandleFunc("POST /api/anomalies/{id}/acknowledge", s.AcknowledgeAnomaly)
	mux.HandleFunc("POST /api/anomalies/{id}/resolve", s.ResolveAnomaly)

	// Notifications
	mux.HandleFunc("GET /api/notifications", s.ListNotifications)

	return withRecovery(mux)
}

// withRecovery wraps the handler so panics do not crash the process.
func withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rv := recover(); rv != nil {
				http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
				_ = rv
			}
		}()
		next.ServeHTTP(w, r)
	})
}
