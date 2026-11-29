package assess

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// OpenAI provider (2026-11-28). Uses the Responses API with the picture as a
// base64 data URL and the same JSON Schema as structured output. Default
// model and prices from OpenAI's own docs (developers.openai.com, read
// 2026-11-28): gpt-6.2-sol, "to balance intelligence and cost", $2 / $10 per
// million tokens. /etc/propagation-controller/openai.model overrides the model.

const OpenAIModel = "gpt-6.2-sol"

var OpenAIPrices = map[string][2]float64{
	"gpt-6.2-astra": {8, 40},
	"gpt-6.2-sol":   {2, 10},
	"gpt-6.1-terra": {1, 5},
	"gpt-6-luna":    {0.10, 0.50},
}

type openAIReader struct {
	key, model string
	url        string
	http       *http.Client
}

func newOpenAI(key, model string) *openAIReader {
	return &openAIReader{key: key, model: model, url: "https://api.openai.com/v1/responses",
		http: &http.Client{Timeout: 3 * time.Minute}}
}

func (o *openAIReader) Model() string { return o.model }

func (o *openAIReader) Price() (float64, float64) {
	p := OpenAIPrices[o.model]
	return p[0], p[1]
}

type openAIResponse struct {
	Status string `json:"status"`
	Output []struct {
		Type    string `json:"type"`
		Content []struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Refusal string `json:"refusal"`
		} `json:"content"`
	} `json:"output"`
	Usage struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (o *openAIReader) Assess(ctx context.Context, jpg []byte, shelf Shelf, boxes []Box) (Result, Usage, error) {
	pic, err := annotate(jpg, boxes)
	if err != nil {
		return Result{}, Usage{}, err
	}
	body, _ := json.Marshal(map[string]any{
		"model":        o.model,
		"instructions": system,
		"input": []any{map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "input_image", "image_url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(pic), "detail": "high"},
			map[string]any{"type": "input_text", "text": shelfText(shelf, boxes)},
		}}},
		"text": map[string]any{"format": map[string]any{
			"type": "json_schema", "name": "shelf_assessment", "schema": schema, "strict": true}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.url, bytes.NewReader(body))
	if err != nil {
		return Result{}, Usage{}, err
	}
	req.Header.Set("Authorization", "Bearer "+o.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.http.Do(req)
	if err != nil {
		return Result{}, Usage{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var r openAIResponse
	_ = json.Unmarshal(raw, &r)
	use := Usage{InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if r.Error != nil && r.Error.Message != "" {
			msg = r.Error.Message
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return Result{}, use, fmt.Errorf("OpenAI answered %d: %s", resp.StatusCode, msg)
	}
	var text strings.Builder
	for _, item := range r.Output {
		if item.Type != "message" {
			continue
		}
		for _, c := range item.Content {
			switch c.Type {
			case "refusal":
				return Result{}, use, ErrDeclined
			case "output_text":
				text.WriteString(c.Text)
			}
		}
	}
	if r.Status == "incomplete" {
		return Result{}, use, fmt.Errorf("OpenAI stopped before finishing its answer")
	}
	var res Result
	if err := json.Unmarshal([]byte(text.String()), &res); err != nil {
		return Result{}, use, fmt.Errorf("could not read OpenAI's answer: %w", err)
	}
	return res, use, nil
}
