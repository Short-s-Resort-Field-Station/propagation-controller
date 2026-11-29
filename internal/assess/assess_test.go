package assess

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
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
	if New(t.TempDir()+"/missing") != nil {
		t.Error("no key file should mean no assessor")
	}
}
