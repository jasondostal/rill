package server

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/jasondostal/rill/internal/memory"
)

// The server provides evidence and accepts drafts. It has no model key,
// process invocation or scheduling authority. Publishing is an operator action.
func (h *restHandler) registerDreamRoutes() {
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
