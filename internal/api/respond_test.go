package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteJSONShape(t *testing.T) {
	w := httptest.NewRecorder()
	writeJSON(w, http.StatusCreated, map[string]any{"id": 7, "name": "M-07"})
	if w.Code != http.StatusCreated || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, content type %q", w.Code, w.Header().Get("Content-Type"))
	}
	if w.Body.String() != `{"id":7,"name":"M-07"}`+"\n" {
		t.Fatalf("body %q", w.Body.String())
	}
}

func TestWriteErrorShape(t *testing.T) {
	w := httptest.NewRecorder()
	writeError(w, http.StatusConflict, "already exists")
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusConflict || w.Header().Get("Content-Type") != "application/json" ||
		len(body) != 1 || body["error"] != "already exists" {
		t.Fatalf("error reply: %d %q %v", w.Code, w.Header().Get("Content-Type"), body)
	}
}

func jsonRequest(body string) (*httptest.ResponseRecorder, *http.Request) {
	return httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
}

func TestReadJSONBodyCap(t *testing.T) {
	var v struct{ Note string }
	// A body just under the cap decodes.
	under := `{"note":"` + strings.Repeat("a", maxJSONBody-20) + `"}`
	w, r := jsonRequest(under)
	if err := readJSON(w, r, &v); err != nil || len(v.Note) != maxJSONBody-20 {
		t.Fatalf("body under 64 KiB: %v (note %d bytes)", err, len(v.Note))
	}
	over := `{"note":"` + strings.Repeat("a", maxJSONBody) + `"}`
	w, r = jsonRequest(over)
	var big struct{ Note string }
	err := readJSON(w, r, &big)
	var tooBig *http.MaxBytesError
	if !errors.As(err, &tooBig) || tooBig.Limit != 64<<10 {
		t.Fatalf("body over 64 KiB: want a MaxBytesError at 64 KiB, got %v", err)
	}
	if big.Note != "" {
		t.Fatal("an oversized body was partly decoded")
	}
	w, r = jsonRequest(`{"note":`)
	if err := readJSON(w, r, &v); err == nil {
		t.Fatal("truncated JSON accepted")
	}
}

// A handler that refuses a big body says so with a 400, not a 500.
func TestReadJSONOversizedBodyIs400(t *testing.T) {
	f := newFullServer(t)
	body := `{"schedule_key":"x","name":"` + strings.Repeat("n", maxJSONBody) + `"}`
	if w := f.call("POST", "/schedules", rack, "", body); w.Code != http.StatusBadRequest {
		t.Fatalf("oversized body: want 400, got %d", w.Code)
	}
}

func TestReadOptionalJSON(t *testing.T) {
	type req struct {
		Reason string `json:"reason"`
		Actor  string `json:"actor"`
	}
	for name, body := range map[string]string{
		"empty":     "",
		"garbage":   "not json at all",
		"truncated": `{"reason":"flood","actor":"manual_web"`,
		"oversized": `{"reason":"` + strings.Repeat("r", maxJSONBody) + `","actor":"manual_web"}`,
	} {
		w, r := jsonRequest(body)
		var v req
		readOptionalJSON(w, r, &v)
		if v != (req{}) {
			t.Errorf("%s: want the zero value, got %+v", name, v)
		}
		if w.Code != http.StatusOK || w.Body.Len() != 0 {
			t.Errorf("%s: readOptionalJSON must not write a response (got %d %q)", name, w.Code, w.Body.String())
		}
	}
	w, r := jsonRequest(`{"reason":"flood","actor":"manual_web"}`)
	var v req
	readOptionalJSON(w, r, &v)
	if v.Reason != "flood" || v.Actor != "manual_web" {
		t.Fatalf("good body: %+v", v)
	}
}
