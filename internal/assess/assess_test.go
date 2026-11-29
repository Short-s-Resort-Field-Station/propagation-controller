package assess

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAnnotateDrawsBoxesAndFits(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	for y := 0; y < 1000; y++ {
		for x := 0; x < 2000; x++ {
			src.Set(x, y, color.RGBA{30, 60, 30, 255})
		}
	}
	var in bytes.Buffer
	_ = jpeg.Encode(&in, src, nil)
	out, err := annotate(in.Bytes(), []Box{{N: 1, X: 0.1, Y: 0.1, W: 0.2, H: 0.3}, {N: 12, X: 0.6, Y: 0.5, W: 0.3, H: 0.4}})
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != maxSide || b.Dy() != maxSide/2 {
		t.Fatalf("picture should fit %d px on its long side, got %v", maxSide, b)
	}
	// The left edge of box 1, below its number label, is yellow.
	bx, by := 0.1*float64(maxSide), 0.3*float64(maxSide/2)
	r, g, b, _ := img.At(int(bx)+1, int(by)).RGBA()
	if r>>8 < 200 || g>>8 < 170 || b>>8 > 90 {
		t.Errorf("box edge not drawn: %d %d %d", r>>8, g>>8, b>>8)
	}
}

func TestSchemaIsValidJSONAndClosed(t *testing.T) {
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m["additionalProperties"] != false {
		t.Error("top-level schema must be closed for structured output")
	}
}

func TestNewWithoutKey(t *testing.T) {
	if New(t.TempDir()) != nil {
		t.Error("no key file should mean no assessor")
	}
}

func TestNewPicksAnthropicThenOpenAI(t *testing.T) {
	dir := t.TempDir()
	if New(dir) != nil {
		t.Fatal("no keys should mean no reader")
	}
	_ = os.WriteFile(filepath.Join(dir, "openai.key"), []byte("sk-test\n"), 0o600)
	r := New(dir)
	if r == nil || r.Model() != OpenAIModel {
		t.Fatalf("an OpenAI key alone should give the OpenAI reader, got %v", r)
	}
	if in, out := r.Price(); in != 2 || out != 10 {
		t.Errorf("price for %s: %v %v", OpenAIModel, in, out)
	}
	_ = os.WriteFile(filepath.Join(dir, "anthropic.key"), []byte("sk-ant-test\n"), 0o600)
	if r := New(dir); r == nil || r.Model() != Model {
		t.Fatalf("an Anthropic key should win, got %v", r)
	}
}

// TestOpenAIRequestAndAnswer checks the request shape and reading the answer
// against a stand-in server.
func TestOpenAIRequestAndAnswer(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Errorf("auth header: %q", r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		ans, _ := json.Marshal(Result{Summary: "fine", Concerns: []string{}, Plants: []PlantReading{{N: 1, Species: "Buttonbush", Confidence: "high", Health: "healthy", Note: "ok"}}, NotPlantBoxes: []int{}})
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed",
			"output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": string(ans)}}}},
			"usage":  map[string]any{"input_tokens": 1800, "output_tokens": 400}})
	}))
	defer srv.Close()
	o := newOpenAI("sk-test", OpenAIModel)
	o.url = srv.URL
	src := image.NewRGBA(image.Rect(0, 0, 100, 80))
	var in bytes.Buffer
	_ = jpeg.Encode(&in, src, nil)
	res, use, err := o.Assess(context.Background(), in.Bytes(), Shelf{Name: "Shelf 2", Species: []string{"Buttonbush"}}, []Box{{N: 1, X: 0.1, Y: 0.1, W: 0.3, H: 0.3}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Summary != "fine" || len(res.Plants) != 1 || use.InputTokens != 1800 {
		t.Fatalf("answer not read: %+v %+v", res, use)
	}
	format := got["text"].(map[string]any)["format"].(map[string]any)
	if format["type"] != "json_schema" || format["strict"] != true || got["model"] != OpenAIModel {
		t.Errorf("request shape: %v", got)
	}
}
