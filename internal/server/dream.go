package server

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/jasondostal/rill/internal/auth"
	"github.com/jasondostal/rill/internal/memory"
)

// An operator can publish a selected briefing independently of automatic
// reviews. No request can configure a provider or invoke a model.
func (h *restHandler) registerDreamRoutes() {
	h.mux.HandleFunc("GET /api/dreams/status", h.dreamStatus)
	h.mux.HandleFunc("GET /api/dreams/activity", h.dreamActivity)
	h.mux.HandleFunc("POST /api/dreams/retry", h.retryReviews)
	h.mux.HandleFunc("GET /api/dreams/reviews", h.listReviews)
	h.mux.HandleFunc("POST /api/dreams/{id}/visibility", h.reviewVisibility)
	h.mux.HandleFunc("POST /api/dreams/replay", h.replayDream)
	h.mux.HandleFunc("POST /api/dreams/prepare", h.prepareDream)
	h.mux.HandleFunc("POST /api/dreams/{id}/submit", h.submitDream)
	h.mux.HandleFunc("GET /api/dreams/{id}", h.inspectDream)
	h.mux.HandleFunc("POST /api/dreams/{id}/publish", h.publishDream)
}

// A replay may contain superseded wording. Keep it out of ordinary agent reads.
func (h *restHandler) replayDream(w http.ResponseWriter, r *http.Request) {
	var request memory.ReplayQuery
	if !h.requireScope(w, r, "admin") || !h.requireScope(w, r, "read") || !decodeDream(w, r, &request) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	result, err := h.memStore.ReplayDream(r.Context(), request)
	dreamResponse(w, result, err)
}

func (h *restHandler) mayDraft(w http.ResponseWriter, r *http.Request) bool {
	return h.requireScope(w, r, "read") && h.requireScope(w, r, "write")
}

func decodeDream(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil || dec.Decode(new(any)) != io.EOF {
		writeBadRequest(w, "expected one valid dream request")
		return false
	}
	return true
}

func dreamResponse(w http.ResponseWriter, result any, err error) {
	if err != nil {
		writeStoreError(w, "dream", err, "")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *restHandler) prepareDream(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Project string   `json:"project"`
		Sources []string `json:"sources"`
	}
	if !h.mayDraft(w, r) || !decodeDream(w, r, &request) {
		return
	}
	if request.Sources != nil {
		result, err := h.memStore.PrepareSelectedDream(r.Context(), request.Project, request.Sources)
		dreamResponse(w, result, err)
		return
	}
	result, err := h.memStore.PrepareDream(r.Context(), request.Project)
	dreamResponse(w, result, err)
}

func (h *restHandler) submitDream(w http.ResponseWriter, r *http.Request) {
	var output memory.DreamOutput
	if !h.mayDraft(w, r) || !decodeDream(w, r, &output) {
		return
	}
	result, err := h.memStore.SubmitDream(r.Context(), r.PathValue("id"), output)
	dreamResponse(w, result, err)
}

func (h *restHandler) inspectDream(w http.ResponseWriter, r *http.Request) {
	if !h.mayDraft(w, r) {
		return
	}
	result, err := h.memStore.InspectDream(r.Context(), r.PathValue("id"))
	dreamResponse(w, result, err)
}

func (h *restHandler) publishDream(w http.ResponseWriter, r *http.Request) {
	if !h.requireScope(w, r, "admin") || !h.requireScope(w, r, "read") {
		return
	}
	result, err := h.memStore.PublishDream(r.Context(), r.PathValue("id"))
	dreamResponse(w, result, err)
}

func (h *restHandler) dreamStatus(w http.ResponseWriter, r *http.Request) {
	if !h.requireScope(w, r, "read") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	dreamResponse(w, struct {
		memory.DreamStatus
		Manage bool `json:"manage"`
	}{h.memStore.DreamStatus(), hasScope(auth.IdentityFromContext(r.Context()).Scopes, "admin")}, nil)
}

func (h *restHandler) dreamActivity(w http.ResponseWriter, r *http.Request) {
	if !h.requireScope(w, r, "read") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	activity, err := h.memStore.DreamActivity(r.Context(), r.URL.Query().Get("source"))
	dreamResponse(w, activity, err)
}

func (h *restHandler) reviewAccess(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	return h.requireScope(w, r, "read") && h.requireScope(w, r, "admin")
}
func (h *restHandler) listReviews(w http.ResponseWriter, r *http.Request) {
	if !h.reviewAccess(w, r) {
		return
	}
	result, err := h.memStore.Reviews(r.Context(), r.URL.Query().Get("project"))
	dreamResponse(w, map[string]any{"reviews": result}, err)
}
func (h *restHandler) reviewVisibility(w http.ResponseWriter, r *http.Request) {
	var patch struct {
		Hidden *bool `json:"hidden"`
	}
	if !h.reviewAccess(w, r) || !decodeDream(w, r, &patch) {
		return
	}
	if patch.Hidden == nil {
		writeBadRequest(w, "hidden must be true or false")
		return
	}
	id := r.PathValue("id")
	err := h.memStore.SetReviewHidden(r.Context(), id, *patch.Hidden)
	dreamResponse(w, map[string]any{"id": id, "hidden": *patch.Hidden}, err)
}

func (h *restHandler) retryReviews(w http.ResponseWriter, r *http.Request) {
	if !h.reviewAccess(w, r) || !decodeDream(w, r, &struct{}{}) {
		return
	}
	err := h.memStore.RetryReviews(r.Context())
	dreamResponse(w, map[string]bool{"released": err == nil}, err)
}
