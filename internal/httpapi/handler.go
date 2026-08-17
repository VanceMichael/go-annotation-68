// Package httpapi exposes the patrol system over a JSON HTTP API.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hualong/patrol-server/internal/domain"
	"github.com/hualong/patrol-server/internal/service"
)

// Server bundles every service the HTTP handlers need.
type Server struct {
	Patrol    *service.PatrolService
	Equipment *service.EquipmentService
	Tracking  *service.TrackingService
	Alert     *service.AlertService
	Store     interface {
		ListNotifications() []domain.Notification
	}
}

// NewServer creates a Server from the given services.
func NewServer(
	patrol *service.PatrolService,
	equipment *service.EquipmentService,
	tracking *service.TrackingService,
	alert *service.AlertService,
	notifier interface{ ListNotifications() []domain.Notification },
) *Server {
	return &Server{
		Patrol:    patrol,
		Equipment: equipment,
		Tracking:  tracking,
		Alert:     alert,
		Store:     notifier,
	}
}

// ---- shared helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func errorStatus(err error) (int, string) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, err.Error()
	case errors.Is(err, domain.ErrGridConflict):
		return http.StatusConflict, err.Error()
	case errors.Is(err, domain.ErrConflict):
		return http.StatusConflict, err.Error()
	case errors.Is(err, domain.ErrInventoryFrozen):
		return http.StatusLocked, err.Error()
	case errors.Is(err, domain.ErrEquipmentUnavailable):
		return http.StatusConflict, err.Error()
	case errors.Is(err, domain.ErrPreviousShiftNotReturned):
		return http.StatusConflict, err.Error()
	case errors.Is(err, domain.ErrSignalLost):
		return http.StatusAccepted, err.Error()
	case errors.Is(err, domain.ErrIdempotentReplay):
		return http.StatusOK, err.Error()
	default:
		return http.StatusBadRequest, err.Error()
	}
}

func writeError(w http.ResponseWriter, err error) {
	status, msg := errorStatus(err)
	writeJSON(w, status, map[string]string{"error": msg})
}

// ---- DTOs ----

type createTaskRequest struct {
	CaptainID  string   `json:"captain_id"`
	GridID     string   `json:"grid_id"`
	FireSeason int      `json:"fire_season"`
	RangerIDs  []string `json:"ranger_ids"`
	SlotStart  string   `json:"slot_start"`
	SlotEnd    string   `json:"slot_end"`
}

type taskResponse struct {
	ID         string   `json:"id"`
	GridID     string   `json:"grid_id"`
	FireSeason string   `json:"fire_season"`
	CaptainID  string   `json:"captain_id"`
	RangerIDs  []string `json:"ranger_ids"`
	Status     string   `json:"status"`
	SlotStart  string   `json:"slot_start"`
	SlotEnd    string   `json:"slot_end"`
	CreatedAt  string   `json:"created_at"`
}

type attendanceResponse struct {
	TaskID     string `json:"task_id"`
	RangerID   string `json:"ranger_id"`
	CheckedOut string `json:"checked_out"`
	CheckedIn  string `json:"checked_in"`
	Duration   string `json:"duration"`
	Valid      bool   `json:"valid"`
}

func taskToResponse(t *domain.PatrolTask) taskResponse {
	rangerIDs := t.RangerIDs
	if rangerIDs == nil {
		rangerIDs = []string{}
	}
	return taskResponse{
		ID:         t.ID,
		GridID:     t.GridID,
		FireSeason: t.FireSeason.String(),
		CaptainID:  t.CaptainID,
		RangerIDs:  rangerIDs,
		Status:     t.Status.String(),
		SlotStart:  t.Slot.Start.Format(time.RFC3339),
		SlotEnd:    t.Slot.End.Format(time.RFC3339),
		CreatedAt:  t.CreatedAt.Format(time.RFC3339),
	}
}

func attendanceToResponse(a *domain.Attendance) attendanceResponse {
	out := attendanceResponse{
		TaskID:   a.TaskID,
		RangerID: a.RangerID,
		Valid:    a.Valid,
	}
	if !a.CheckedOut.IsZero() {
		out.CheckedOut = a.CheckedOut.Format(time.RFC3339)
	}
	if !a.CheckedIn.IsZero() {
		out.CheckedIn = a.CheckedIn.Format(time.RFC3339)
	}
	if a.Duration > 0 {
		out.Duration = a.Duration.String()
	}
	return out
}

func parseEquipmentType(s string) (domain.EquipmentType, error) {
	switch s {
	case "walkie-talkie":
		return domain.EquipmentWalkieTalkie, nil
	case "gps-locator":
		return domain.EquipmentGPSLocator, nil
	case "emergency-pack":
		return domain.EquipmentEmergencyPack, nil
	default:
		return 0, fmt.Errorf("unknown equipment type: %s", s)
	}
}

func parseAnomalyType(s string) (domain.AnomalyType, error) {
	switch s {
	case "fire":
		return domain.AnomalyFire, nil
	case "poaching":
		return domain.AnomalyPoaching, nil
	case "wildlife-abnormal":
		return domain.AnomalyWildlifeAbnormal, nil
	default:
		return 0, fmt.Errorf("unknown anomaly type: %s", s)
	}
}

type equipmentResponse struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Holder string `json:"holder,omitempty"`
}

func equipmentToResponse(eq *domain.Equipment) equipmentResponse {
	return equipmentResponse{
		ID:     eq.ID,
		Type:   eq.Type.String(),
		Status: eq.Status.String(),
		Holder: eq.Holder,
	}
}

type issueResponse struct {
	ID             string   `json:"id"`
	TaskID         string   `json:"task_id"`
	RangerID       string   `json:"ranger_id"`
	RequestedTypes []string `json:"requested_types"`
	ItemIDs        []string `json:"item_ids"`
	Status         string   `json:"status"`
	SubmittedAt    string   `json:"submitted_at"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
}

func issueToResponse(i *domain.EquipmentIssue) issueResponse {
	types := make([]string, 0, len(i.RequestedTypes))
	for _, t := range i.RequestedTypes {
		types = append(types, t.String())
	}
	items := i.ItemIDs
	if items == nil {
		items = []string{}
	}
	return issueResponse{
		ID:             i.ID,
		TaskID:         i.TaskID,
		RangerID:       i.RangerID,
		RequestedTypes: types,
		ItemIDs:        items,
		Status:         i.Status.String(),
		SubmittedAt:    i.SubmittedAt.Format(time.RFC3339),
		IdempotencyKey: i.IdempotencyKey,
	}
}

type anomalyResponse struct {
	ID          string `json:"id"`
	TaskID      string `json:"task_id"`
	RangerID    string `json:"ranger_id"`
	Type        string `json:"type"`
	Level       int    `json:"level"`
	Status      string `json:"status"`
	ReportedAt  string `json:"reported_at"`
	EscalatedAt string `json:"escalated_at,omitempty"`
	ResolvedAt  string `json:"resolved_at,omitempty"`
	Description string `json:"description"`
}

func anomalyToResponse(a *domain.Anomaly) anomalyResponse {
	out := anomalyResponse{
		ID:          a.ID,
		TaskID:      a.TaskID,
		RangerID:    a.RangerID,
		Type:        a.Type.String(),
		Level:       int(a.Level),
		Status:      a.Status.String(),
		ReportedAt:  a.ReportedAt.Format(time.RFC3339),
		Description: a.Description,
	}
	if !a.EscalatedAt.IsZero() {
		out.EscalatedAt = a.EscalatedAt.Format(time.RFC3339)
	}
	if !a.ResolvedAt.IsZero() {
		out.ResolvedAt = a.ResolvedAt.Format(time.RFC3339)
	}
	return out
}

type trackResponse struct {
	ID         string  `json:"id"`
	TaskID     string  `json:"task_id"`
	RangerID   string  `json:"ranger_id"`
	Latitude   float64 `json:"latitude"`
	Longitude  float64 `json:"longitude"`
	RecordedAt string  `json:"recorded_at"`
	UploadedAt string  `json:"uploaded_at,omitempty"`
	Cached     bool    `json:"cached"`
}

func trackToResponse(p *domain.TrackPoint) trackResponse {
	out := trackResponse{
		ID:         p.ID,
		TaskID:     p.TaskID,
		RangerID:   p.RangerID,
		Latitude:   p.Latitude,
		Longitude:  p.Longitude,
		RecordedAt: p.RecordedAt.Format(time.RFC3339),
		Cached:     p.Cached,
	}
	if !p.UploadedAt.IsZero() {
		out.UploadedAt = p.UploadedAt.Format(time.RFC3339)
	}
	return out
}

type notificationResponse struct {
	ID        string `json:"id"`
	Topic     string `json:"topic"`
	Message   string `json:"message"`
	Audience  string `json:"audience"`
	CreatedAt string `json:"created_at"`
}

func notifToResponse(n domain.Notification) notificationResponse {
	return notificationResponse{
		ID:        n.ID,
		Topic:     n.Topic,
		Message:   n.Message,
		Audience:  n.Audience,
		CreatedAt: n.CreatedAt.Format(time.RFC3339),
	}
}

// ---- Handlers: patrol tasks ----

// CreateTask handles POST /api/tasks.
func (s *Server) CreateTask(w http.ResponseWriter, r *http.Request) {
	var req createTaskRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, fmt.Errorf("invalid request body: %w", err))
		return
	}
	start, err := time.Parse(time.RFC3339, req.SlotStart)
	if err != nil {
		writeError(w, fmt.Errorf("invalid slot_start: %w", err))
		return
	}
	end, err := time.Parse(time.RFC3339, req.SlotEnd)
	if err != nil {
		writeError(w, fmt.Errorf("invalid slot_end: %w", err))
		return
	}
	task, err := s.Patrol.CreateTask(service.CreateTaskRequest{
		CaptainID:  req.CaptainID,
		GridID:     req.GridID,
		FireSeason: domain.FireSeasonLevel(req.FireSeason),
		RangerIDs:  req.RangerIDs,
		Slot:       domain.TimeSlot{Start: start, End: end},
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, taskToResponse(task))
}

// ListTasks handles GET /api/tasks.
func (s *Server) ListTasks(w http.ResponseWriter, r *http.Request) {
	tasks := s.Patrol.ListTasks()
	out := make([]taskResponse, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, taskToResponse(t))
	}
	writeJSON(w, http.StatusOK, out)
}

// GetTask handles GET /api/tasks/{id}.
func (s *Server) GetTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	task, atts, err := s.Patrol.GetTask(id)
	if err != nil {
		writeError(w, err)
		return
	}
	attOut := make([]attendanceResponse, 0, len(atts))
	for _, a := range atts {
		attOut = append(attOut, attendanceToResponse(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"task":       taskToResponse(task),
		"attendance": attOut,
	})
}

// ActivateTask handles POST /api/tasks/{id}/activate.
func (s *Server) ActivateTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	task, err := s.Patrol.ActivateTask(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, taskToResponse(task))
}

// CompleteTask handles POST /api/tasks/{id}/complete.
func (s *Server) CompleteTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	result, err := s.Patrol.CompleteTask(id)
	if err != nil {
		writeError(w, err)
		return
	}
	attOut := make([]attendanceResponse, 0, len(result.Attendance))
	for _, a := range result.Attendance {
		attOut = append(attOut, attendanceToResponse(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"task":          taskToResponse(result.Task),
		"attendance":    attOut,
		"invalid_count": result.InvalidCount,
	})
}

// CancelTask handles POST /api/tasks/{id}/cancel.
func (s *Server) CancelTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	task, err := s.Patrol.CancelTask(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, taskToResponse(task))
}

// ---- Handlers: equipment ----

type registerEquipmentRequest struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// RegisterEquipment handles POST /api/equipment.
func (s *Server) RegisterEquipment(w http.ResponseWriter, r *http.Request) {
	var req registerEquipmentRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, fmt.Errorf("invalid request body: %w", err))
		return
	}
	typ, err := parseEquipmentType(req.Type)
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := s.Equipment.RegisterEquipment(typ, req.Count)
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]equipmentResponse, 0, len(items))
	for _, eq := range items {
		out = append(out, equipmentToResponse(eq))
	}
	writeJSON(w, http.StatusCreated, out)
}

// ListEquipment handles GET /api/equipment.
func (s *Server) ListEquipment(w http.ResponseWriter, r *http.Request) {
	items := s.Equipment.ListEquipment()
	out := make([]equipmentResponse, 0, len(items))
	for _, eq := range items {
		out = append(out, equipmentToResponse(eq))
	}
	writeJSON(w, http.StatusOK, out)
}

// InventorySnapshot handles GET /api/equipment/inventory.
func (s *Server) InventorySnapshot(w http.ResponseWriter, r *http.Request) {
	snap := s.Equipment.InventorySnapshot()
	out := make([]map[string]any, 0, len(snap))
	for _, sn := range snap {
		out = append(out, map[string]any{
			"type":      sn.Type.String(),
			"in_stock":  sn.InStock,
			"frozen":    sn.Frozen,
			"threshold": sn.Threshold,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

type submitIssueRequest struct {
	TaskID         string   `json:"task_id"`
	RangerID       string   `json:"ranger_id"`
	RequestedTypes []string `json:"requested_types"`
	IdempotencyKey string   `json:"idempotency_key"`
}

// SubmitIssue handles POST /api/issues.
func (s *Server) SubmitIssue(w http.ResponseWriter, r *http.Request) {
	var req submitIssueRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, fmt.Errorf("invalid request body: %w", err))
		return
	}
	types := make([]domain.EquipmentType, 0, len(req.RequestedTypes))
	for _, ts := range req.RequestedTypes {
		t, err := parseEquipmentType(ts)
		if err != nil {
			writeError(w, err)
			return
		}
		types = append(types, t)
	}
	result, err := s.Equipment.SubmitIssue(service.SubmitIssueRequest{
		TaskID:         req.TaskID,
		RangerID:       req.RangerID,
		RequestedTypes: types,
		IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil && !errors.Is(err, domain.ErrEquipmentUnavailable) {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"issue":      issueToResponse(result.Issue),
		"waitlisted": result.Waitlisted,
		"frozen":     result.Frozen,
	})
}

// ListIssues handles GET /api/issues.
func (s *Server) ListIssues(w http.ResponseWriter, r *http.Request) {
	issues := s.Equipment.ListIssues()
	out := make([]issueResponse, 0, len(issues))
	for _, i := range issues {
		out = append(out, issueToResponse(i))
	}
	writeJSON(w, http.StatusOK, out)
}

// GetIssue handles GET /api/issues/{id}.
func (s *Server) GetIssue(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	issue, err := s.Equipment.GetIssue(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, issueToResponse(issue))
}

// ConfirmIssue handles POST /api/issues/{id}/confirm.
func (s *Server) ConfirmIssue(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	issue, err := s.Equipment.ConfirmIssue(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, issueToResponse(issue))
}

// RollbackIssue handles POST /api/issues/{id}/rollback.
func (s *Server) RollbackIssue(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	promoted, err := s.Equipment.RollbackIssue(id)
	if err != nil {
		writeError(w, err)
		return
	}
	promotedOut := make([]issueResponse, 0, len(promoted))
	for _, p := range promoted {
		promotedOut = append(promotedOut, issueToResponse(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rolled_back": id,
		"promoted":    promotedOut,
	})
}

type returnRequest struct {
	ItemIDs []string `json:"item_ids"`
}

// ReturnEquipment handles POST /api/issues/{id}/return.
func (s *Server) ReturnEquipment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req returnRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if err := s.Equipment.ReturnEquipment(id, req.ItemIDs); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---- Handlers: tracking ----

type uploadTrackRequest struct {
	TaskID     string  `json:"task_id"`
	RangerID   string  `json:"ranger_id"`
	Latitude   float64 `json:"latitude"`
	Longitude  float64 `json:"longitude"`
	RecordedAt string  `json:"recorded_at"`
}

// UploadTrack handles POST /api/tracks.
func (s *Server) UploadTrack(w http.ResponseWriter, r *http.Request) {
	var req uploadTrackRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, fmt.Errorf("invalid request body: %w", err))
		return
	}
	recordedAt, err := time.Parse(time.RFC3339, req.RecordedAt)
	if err != nil {
		writeError(w, fmt.Errorf("invalid recorded_at: %w", err))
		return
	}
	point, err := s.Tracking.UploadTrack(service.TrackRequest{
		TaskID:     req.TaskID,
		RangerID:   req.RangerID,
		Latitude:   req.Latitude,
		Longitude:  req.Longitude,
		RecordedAt: recordedAt,
	})
	if err != nil && !errors.Is(err, domain.ErrSignalLost) {
		writeError(w, err)
		return
	}
	resp := trackToResponse(point)
	if errors.Is(err, domain.ErrSignalLost) {
		resp.Cached = true
		writeJSON(w, http.StatusAccepted, resp)
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}

// GetTracks handles GET /api/tracks/{taskId}.
func (s *Server) GetTracks(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("taskId")
	tracks := s.Tracking.GetTracks(taskID)
	out := make([]trackResponse, 0, len(tracks))
	for _, p := range tracks {
		out = append(out, trackToResponse(p))
	}
	writeJSON(w, http.StatusOK, out)
}

// ReplayCache handles POST /api/tracks/replay.
func (s *Server) ReplayCache(w http.ResponseWriter, r *http.Request) {
	n, err := s.Tracking.ReplayCache()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"replayed": n})
}

// ---- Handlers: anomalies ----

type reportAnomalyRequest struct {
	TaskID      string `json:"task_id"`
	RangerID    string `json:"ranger_id"`
	Type        string `json:"type"`
	Level       int    `json:"level"`
	Description string `json:"description"`
}

// ReportAnomaly handles POST /api/anomalies.
func (s *Server) ReportAnomaly(w http.ResponseWriter, r *http.Request) {
	var req reportAnomalyRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, fmt.Errorf("invalid request body: %w", err))
		return
	}
	typ, err := parseAnomalyType(req.Type)
	if err != nil {
		writeError(w, err)
		return
	}
	a, err := s.Alert.ReportAnomaly(service.AnomalyRequest{
		TaskID:      req.TaskID,
		RangerID:    req.RangerID,
		Type:        typ,
		Level:       domain.AnomalyLevel(req.Level),
		Description: req.Description,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, anomalyToResponse(a))
}

// ListAnomalies handles GET /api/anomalies.
func (s *Server) ListAnomalies(w http.ResponseWriter, r *http.Request) {
	anomalies := s.Alert.ListAnomalies()
	out := make([]anomalyResponse, 0, len(anomalies))
	for _, a := range anomalies {
		out = append(out, anomalyToResponse(a))
	}
	writeJSON(w, http.StatusOK, out)
}

// GetAnomaly handles GET /api/anomalies/{id}.
func (s *Server) GetAnomaly(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a, err := s.Alert.GetAnomaly(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, anomalyToResponse(a))
}

// AcknowledgeAnomaly handles POST /api/anomalies/{id}/acknowledge.
func (s *Server) AcknowledgeAnomaly(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a, err := s.Alert.Acknowledge(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, anomalyToResponse(a))
}

// ResolveAnomaly handles POST /api/anomalies/{id}/resolve.
func (s *Server) ResolveAnomaly(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a, err := s.Alert.Resolve(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, anomalyToResponse(a))
}

// ---- Handlers: notifications & health ----

// ListNotifications handles GET /api/notifications.
func (s *Server) ListNotifications(w http.ResponseWriter, r *http.Request) {
	notifs := s.Store.ListNotifications()
	out := make([]notificationResponse, 0, len(notifs))
	for _, n := range notifs {
		out = append(out, notifToResponse(n))
	}
	writeJSON(w, http.StatusOK, out)
}

// Health handles GET /api/health.
func (s *Server) Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ParseIntQueryParam extracts an integer query parameter with a default.
func ParseIntQueryParam(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

// SplitCSV splits a comma-separated query parameter.
func SplitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
