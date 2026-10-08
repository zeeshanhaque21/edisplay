package api

import (
	"net/http"
	"strconv"
	"time"

	"edisplay/internal/dashboard"
)

// focusEditRequest is the PATCH /dashboard/focus-log/{id} payload.
type focusEditRequest struct {
	RequestID string `json:"request_id"`
	Revision  int64  `json:"revision"`
	Name      string `json:"name"`
	Start     string `json:"start"`
	End       string `json:"end"`
}

// focusEdit handles PATCH /dashboard/focus-log/{id}: rename or retime a finished slice.
func (s *Server) focusEdit(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	if !s.timerLimiter.allow(d.ID) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many requests.")
		return
	}
	var req focusEditRequest
	if !dashboardState(w, r, &req, maxDashboardBody) {
		return
	}
	start, serr := time.Parse(time.RFC3339, req.Start)
	end, eerr := time.Parse(time.RFC3339, req.End)
	if req.RequestID == "" || serr != nil || eerr != nil {
		writeErr(w, http.StatusBadRequest, "invalid", "A request id and RFC 3339 start and end are required.")
		return
	}
	store, err := s.dash.get(d.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "Could not load dashboard state.")
		return
	}
	snap, err := store.EditFocusEntry(r.PathValue("id"), dashboard.FocusEdit{Name: req.Name, Start: start, End: end}, req.RequestID, req.Revision)
	if err != nil {
		dashErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.dashboardResponse(snap))
}

// focusDelete handles DELETE /dashboard/focus-log/{id}?request_id=&revision=.
func (s *Server) focusDelete(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	if !s.timerLimiter.allow(d.ID) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many requests.")
		return
	}
	reqID := r.URL.Query().Get("request_id")
	rev, perr := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
	if reqID == "" || perr != nil {
		writeErr(w, http.StatusBadRequest, "invalid", "A request id and revision are required.")
		return
	}
	store, err := s.dash.get(d.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "Could not load dashboard state.")
		return
	}
	snap, err := store.DeleteFocusEntry(r.PathValue("id"), reqID, rev)
	if err != nil {
		dashErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.dashboardResponse(snap))
}
