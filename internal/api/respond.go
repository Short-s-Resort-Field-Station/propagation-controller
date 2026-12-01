package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"propagation-controller/internal/fault"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// maxJSONBody caps a JSON request body. A route that needs a different cap
// calls readJSONLimit itself.
const maxJSONBody = 64 << 10

// readJSON decodes a JSON request body of at most maxJSONBody bytes.
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	return readJSONLimit(w, r, v, maxJSONBody)
}

// readJSONLimit decodes a JSON request body of at most max bytes. An empty
// body is no fields, not an error: v keeps its zero value and the handler's
// own checks decide whether something required is missing.
func readJSONLimit(w http.ResponseWriter, r *http.Request, v any, max int64) error {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, max)).Decode(v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// readOptionalJSON is for commands that stop or make the unit safe: the body
// is optional (they must work from a bare curl), so a missing or malformed
// body leaves v at its zero value and the command still runs.
func readOptionalJSON(w http.ResponseWriter, r *http.Request, v any) {
	_ = readJSON(w, r, v)
}

// timeRange reads the optional ?from= and ?to= bounds, answering 400 and
// returning ok=false if either is not RFC3339.
func timeRange(w http.ResponseWriter, q url.Values) (from, to *time.Time, ok bool) {
	if from, ok = parseTimeParam(w, q.Get("from"), "from"); !ok {
		return nil, nil, false
	}
	if to, ok = parseTimeParam(w, q.Get("to"), "to"); !ok {
		return nil, nil, false
	}
	return from, to, true
}

func parseTimeParam(w http.ResponseWriter, value, name string) (*time.Time, bool) {
	if value == "" {
		return nil, true
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		writeError(w, http.StatusBadRequest, name+" must be RFC3339 (e.g. 2026-07-05T12:00:00Z)")
		return nil, false
	}
	return &t, true
}

func parseIntOr(value string, fallback int) int {
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return n
}

// refusalStatus is the HTTP status for an error from a domain package: the
// refusal's class (see internal/fault), or 500 for anything else.
func refusalStatus(err error) int {
	switch fault.ClassOf(err) {
	case fault.Invalid:
		return http.StatusBadRequest
	case fault.NotFound:
		return http.StatusNotFound
	case fault.Conflict:
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

// readBack checks the read that follows a save, for a reply that shows the
// row as stored. A failed or empty read answers 500 ("<what> saved but could
// not be read back"): the save itself went through. It reports whether row
// is usable.
func readBack[T any](w http.ResponseWriter, what string, row *T, err error) bool {
	if err != nil || row == nil {
		writeError(w, http.StatusInternalServerError, what+" saved but could not be read back")
		return false
	}
	return true
}
