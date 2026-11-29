// Package assess asks a vision model to read a shelf picture (2026-11-28).
//
// Austin asked for "a real vision model" after seeing the colour-and-shape
// plant finder: it cannot tell Texas Mountain Laurel from Chickasaw Plum or
// judge plant health. For each timed still (four a day per camera) the
// controller sends Claude the cropped tray picture with the camera's plant
// boxes drawn on and numbered, the species recorded on that shelf, its soil
// moisture and last watering, and gets back, per numbered plant, a species
// (one of the shelf's, or unsure), a health reading and a short note, plus a
// shelf summary. Results are advisory: nothing here touches a relay, and a
// person's correction always wins.
//
// Two providers (Austin, 2026-11-28: "make it compatible with an openai key
// as well"): Claude with /etc/propagation-controller/anthropic.key, or
// OpenAI with /etc/propagation-controller/openai.key (and optionally
// openai.model). Anthropic wins when both are installed. Keys are
// root-owned and readable by the daemon. No key, no assessments; everything
// else works.
package assess

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	DefaultKeyDir = "/etc/propagation-controller"
	Model         = "claude-opus-5-5"
	maxSide       = 1568 // the longest side the models use without downscaling
)

// Reader is one vision-model provider.
type Reader interface {
	Assess(ctx context.Context, jpg []byte, shelf Shelf, boxes []Box) (Result, Usage, error)
	Model() string
	// Price is USD per million input and output tokens (0, 0 if unknown).
	Price() (in, out float64)
}

func readKey(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// New returns a Reader for the first key found in dir, or nil.
func New(dir string) Reader {
	if key := readKey(filepath.Join(dir, "anthropic.key")); key != "" {
		return &Assessor{client: anthropic.NewClient(option.WithAPIKey(key)), timeout: 3 * time.Minute}
	}
	if key := readKey(filepath.Join(dir, "openai.key")); key != "" {
		model := readKey(filepath.Join(dir, "openai.model"))
		if model == "" {
			model = OpenAIModel
		}
		return newOpenAI(key, model)
	}
	return nil
}

// Box is one plant the camera box found, in fractions of the picture.
type Box struct {
	N          int
	X, Y, W, H float64
}

// Shelf is what the controller knows about the shelf in the picture.
type Shelf struct {
	Name        string
	Species     []string // "Buttonbush (Cephalanthus occidentalis)", ...
	MoisturePct *float64
	MoistureLo  *float64
	MoistureHi  *float64
	LastWatered string // e.g. "2026-11-28 18:16, 15 min soak", or ""
	Camera      string // which camera and how it renders colour
}

// PlantReading is the model's view of one numbered plant.
type PlantReading struct {
	N          int    `json:"n"`
	Species    string `json:"species"`    // one of the shelf's species, or "unsure"
	Confidence string `json:"confidence"` // low | medium | high
	Health     string `json:"health"`     // healthy | wilting | yellowing | browning | damaged | dead | unclear
	Note       string `json:"note"`
}

// Result is one assessment of one picture.
type Result struct {
	Summary       string         `json:"summary"`
	Concerns      []string       `json:"concerns"`
	Plants        []PlantReading `json:"plants"`
	MissedPlants  int            `json:"missed_plants"`   // plants visible but not boxed
	NotPlantBoxes []int          `json:"not_plant_boxes"` // boxes that are not plants
}

// Usage is what a call cost, for the running total on the Cameras tab.
type Usage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

// Assessor is the Claude provider.
type Assessor struct {
	client  anthropic.Client
	timeout time.Duration
}

func (a *Assessor) Model() string             { return Model }
func (a *Assessor) Price() (float64, float64) { return 4.0, 20.0 } // Claude Opus 5.5, 2026-11

var schema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"summary", "concerns", "plants", "missed_plants", "not_plant_boxes"},
	"properties": map[string]any{
		"summary":  map[string]any{"type": "string"},
		"concerns": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"plants": map[string]any{"type": "array", "items": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"n", "species", "confidence", "health", "note"},
			"properties": map[string]any{
				"n":          map[string]any{"type": "integer"},
				"species":    map[string]any{"type": "string"},
				"confidence": map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}},
				"health":     map[string]any{"type": "string", "enum": []string{"healthy", "wilting", "yellowing", "browning", "damaged", "dead", "unclear"}},
				"note":       map[string]any{"type": "string"},
			},
		}},
		"missed_plants":   map[string]any{"type": "integer"},
		"not_plant_boxes": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
	},
}

const system = `You read top-down pictures of one shelf of a native-plant propagation rack at a field station in the Texas Hill Country. Each shelf holds young plants of the species listed for it, in pots on a flood tray watered from below.

The picture is cropped to the tray. Numbered boxes mark plants a simple colour-based finder found; the numbers are what you report against. The finder misses pale seedlings, can box a single leaf, and can merge neighbouring plants.

For each numbered box give the species, chosen only from the shelf's list, or "unsure" when the picture does not show enough to tell; your confidence; a health reading; and a note of a few words on what you see (leaf shape, colour, wilting, damage). Name the species only from leaf and growth form you can see. Lighting and camera colour can be off; say so in a note rather than calling a plant yellow or pale because of it. List box numbers that are not plants. Count plants you can see that have no box.

Then a short summary of the shelf for the grower, and concerns worth acting on, most important first. Keep both plain and specific; leave concerns empty when nothing needs attention.`

func shelfText(s Shelf, boxes []Box) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Shelf: %s\n", s.Name)
	if len(s.Species) > 0 {
		fmt.Fprintf(&b, "Species recorded on this shelf: %s\n", strings.Join(s.Species, "; "))
	} else {
		b.WriteString("No species are recorded for this shelf.\n")
	}
	if s.MoisturePct != nil {
		fmt.Fprintf(&b, "Soil moisture now: %.0f%% (probe in one pot)", *s.MoisturePct)
		if s.MoistureLo != nil && s.MoistureHi != nil {
			fmt.Fprintf(&b, "; target band %.0f-%.0f%%", *s.MoistureLo, *s.MoistureHi)
		}
		b.WriteString("\n")
	}
	if s.LastWatered != "" {
		fmt.Fprintf(&b, "Last watering: %s\n", s.LastWatered)
	}
	if s.Camera != "" {
		fmt.Fprintf(&b, "Camera: %s\n", s.Camera)
	}
	fmt.Fprintf(&b, "Numbered boxes in the picture: %d.\n", len(boxes))
	return b.String()
}

// annotate draws the numbered boxes on the picture and fits it to maxSide.
func annotate(jpg []byte, boxes []Box) ([]byte, error) {
	src, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		return nil, fmt.Errorf("decode picture: %w", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := 1.0
	if m := max(w, h); m > maxSide {
		scale = float64(maxSide) / float64(m)
	}
	ow, oh := int(float64(w)*scale), int(float64(h)*scale)
	dst := image.NewRGBA(image.Rect(0, 0, ow, oh))
	// Nearest-neighbour scaling is enough to read plants by.
	for y := 0; y < oh; y++ {
		sy := b.Min.Y + int(float64(y)/scale)
		for x := 0; x < ow; x++ {
			dst.Set(x, y, src.At(b.Min.X+int(float64(x)/scale), sy))
		}
	}
	yellow := color.RGBA{255, 214, 0, 255}
	black := color.RGBA{0, 0, 0, 255}
	face := basicfont.Face7x13
	for _, bx := range boxes {
		x0, y0 := int(bx.X*float64(ow)), int(bx.Y*float64(oh))
		x1, y1 := int((bx.X+bx.W)*float64(ow)), int((bx.Y+bx.H)*float64(oh))
		for t := 0; t < 2; t++ {
			for x := x0; x <= x1; x++ {
				dst.Set(x, y0+t, yellow)
				dst.Set(x, y1-t, yellow)
			}
			for y := y0; y <= y1; y++ {
				dst.Set(x0+t, y, yellow)
				dst.Set(x1-t, y, yellow)
			}
		}
		label := fmt.Sprint(bx.N)
		lw := len(label)*7 + 4
		draw.Draw(dst, image.Rect(x0, y0, x0+lw, y0+15), image.NewUniform(yellow), image.Point{}, draw.Src)
		d := font.Drawer{Dst: dst, Src: image.NewUniform(black), Face: face, Dot: fixed.P(x0+2, y0+12)}
		d.DrawString(label)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// ErrDeclined is returned when the model declines the request.
var ErrDeclined = errors.New("the vision model declined to assess this picture")

// Assess sends one picture and returns the model's reading of it.
func (a *Assessor) Assess(ctx context.Context, jpg []byte, shelf Shelf, boxes []Box) (Result, Usage, error) {
	pic, err := annotate(jpg, boxes)
	if err != nil {
		return Result{}, Usage{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	resp, err := a.client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
		Model:     Model,
		MaxTokens: 16000,
		System:    []anthropic.BetaTextBlockParam{{Text: system}},
		Messages: []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(
			anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
				Data: base64.StdEncoding.EncodeToString(pic), MediaType: "image/jpeg"}),
			anthropic.NewBetaTextBlock(shelfText(shelf, boxes)),
		)},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortMedium,
			Format: anthropic.BetaJSONOutputFormatParam{Schema: schema},
		},
		// A policy decline is retried server-side on a fallback model.
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	})
	if err != nil {
		return Result{}, Usage{}, err
	}
	use := Usage{InputTokens: resp.Usage.InputTokens, OutputTokens: resp.Usage.OutputTokens}
	if resp.StopReason == anthropic.BetaStopReasonRefusal {
		return Result{}, use, ErrDeclined
	}
	var text strings.Builder
	for _, blk := range resp.Content {
		if t, ok := blk.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	var r Result
	if err := json.Unmarshal([]byte(text.String()), &r); err != nil {
		return Result{}, use, fmt.Errorf("could not read the model's answer (stop reason %s): %w", resp.StopReason, err)
	}
	return r, use, nil
}
