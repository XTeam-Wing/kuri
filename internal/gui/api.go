package gui

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"kuri/internal/provider"
)

type request struct {
	provider.Config
	Name    string   `json:"name"`
	IDs     []string `json:"ids"`
	AutoIDs []string `json:"autoIDs,omitempty"`
	ID      string   `json:"id"`
	Path    string   `json:"path"`
	Confirm string   `json:"confirm"`
	Key     string   `json:"key"`
}

func reply(writer http.ResponseWriter, status int, data any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	json.NewEncoder(writer).Encode(data)
}

func (a *app) api(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Kuri")), []byte(a.token)) != 1 {
		http.NotFound(w, r)
		return
	}
	var out any
	var err error
	switch {
	case r.Method == http.MethodGet:
		out, err = a.get(r.URL.Path)
	case r.Method == http.MethodPost && r.Header.Get("Content-Type") == "application/json":
		var q request
		if q, err = decodeRequest(w, r); err == nil {
			out, err = a.post(r.Context(), r.URL.Path, q)
		}
	default:
		err = errNoRoute
	}
	switch {
	case err == errNoRoute:
		http.NotFound(w, r)
	case err != nil:
		reply(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case out == nil:
		reply(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		reply(w, http.StatusOK, out)
	}
}

func decodeRequest(w http.ResponseWriter, r *http.Request) (request, error) {
	force := r.URL.Path == "/api/force/plan" || r.URL.Path == "/api/force/delete"
	limit := int64(32 << 10)
	if force {
		// Only the combined plan can contain 512 scan IDs plus 1000 single-item IDs.
		limit = 64 << 10
	}
	var q request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(&struct{}{}) != io.EOF || (!force && len(q.AutoIDs) > 0) {
		return request{}, errors.New("参数不完整")
	}
	return q, nil
}
