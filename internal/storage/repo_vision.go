package storage

import (
	"database/sql"
	"errors"
	"time"
)

// Shelf cameras (2026-11-21). Every time in these tables is RFC 3339 UTC text,
// written by VisionTime, so rows sort and compare as strings.

func VisionTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

type VisionCamera struct {
	ID         int64  `json:"id"`
	CameraKey  string `json:"camera_key"`
	Name       string `json:"name"`
	ZoneKey    string `json:"zone_key"`
	Enabled    bool   `json:"enabled"`
	LayoutJSON string `json:"-"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type VisionCapture struct {
	ID           int64    `json:"id"`
	CameraKey    string   `json:"camera_key"`
	CapturedAt   string   `json:"captured_at"`
	ImageFile    string   `json:"-"`
	Width        int      `json:"width"`
	Height       int      `json:"height"`
	GreenPct     *float64 `json:"green_pct"`
	AnalysisJSON string   `json:"-"`
	HasImage     bool     `json:"has_image"`
}

type VisionObservation struct {
	CaptureID int64   `json:"capture_id"`
	CameraKey string  `json:"camera_key"`
	BatchCode string  `json:"batch_code"`
	Pots      int     `json:"pots"`
	WithPlant int     `json:"with_plant"`
	GreenPct  float64 `json:"green_pct"`
	SeenAt    string  `json:"seen_at"`
}

type VisionAlert struct {
	ID        int64  `json:"id"`
	AlertKey  string `json:"alert_key"`
	Kind      string `json:"kind"`
	CameraKey string `json:"camera_key"`
	BatchCode string `json:"batch_code"`
	Message   string `json:"message"`
	OpenedAt  string `json:"opened_at"`
	ClosedAt  string `json:"closed_at"`
	AckedAt   string `json:"acked_at"`
	AckedBy   string `json:"acked_by,omitempty"`
}

type VisionDevice struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	CreatedAt  string `json:"created_at"`
	LastSeenAt string `json:"last_seen_at"`
}

type VisionRepo struct{ db *sql.DB }

func NewVisionRepo(db *sql.DB) *VisionRepo { return &VisionRepo{db: db} }

// ---- cameras ----------------------------------------------------------------

const visionCamCols = `id, camera_key, name, zone_key, enabled, layout_json, created_at, updated_at`

func scanVisionCam(sc interface{ Scan(...any) error }) (*VisionCamera, error) {
	var c VisionCamera
	var en int
	if err := sc.Scan(&c.ID, &c.CameraKey, &c.Name, &c.ZoneKey, &en, &c.LayoutJSON, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	c.Enabled = en != 0
	return &c, nil
}

func (r *VisionRepo) Cameras() ([]VisionCamera, error) {
	rows, err := r.db.Query(`SELECT ` + visionCamCols + ` FROM vision_cameras ORDER BY camera_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VisionCamera{}
	for rows.Next() {
		c, err := scanVisionCam(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (r *VisionRepo) Camera(key string) (*VisionCamera, error) {
	c, err := scanVisionCam(r.db.QueryRow(`SELECT `+visionCamCols+` FROM vision_cameras WHERE camera_key = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

// UpsertCamera creates the camera or replaces its settings.
func (r *VisionRepo) UpsertCamera(c VisionCamera, now time.Time) error {
	ts := VisionTime(now)
	en := 0
	if c.Enabled {
		en = 1
	}
	_, err := r.db.Exec(`INSERT INTO vision_cameras (camera_key, name, zone_key, enabled, layout_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(camera_key) DO UPDATE SET name = excluded.name, zone_key = excluded.zone_key,
			enabled = excluded.enabled, layout_json = excluded.layout_json, updated_at = excluded.updated_at`,
		c.CameraKey, c.Name, c.ZoneKey, en, c.LayoutJSON, ts, ts)
	return err
}

func (r *VisionRepo) DeleteCamera(key string) error {
	_, err := r.db.Exec(`DELETE FROM vision_cameras WHERE camera_key = ?`, key)
	return err
}

// ---- captures and observations ----------------------------------------------

const visionCapCols = `id, camera_key, captured_at, image_file, width, height, green_pct, analysis_json`

func scanVisionCap(sc interface{ Scan(...any) error }) (*VisionCapture, error) {
	var c VisionCapture
	var g sql.NullFloat64
	if err := sc.Scan(&c.ID, &c.CameraKey, &c.CapturedAt, &c.ImageFile, &c.Width, &c.Height, &g, &c.AnalysisJSON); err != nil {
		return nil, err
	}
	if g.Valid {
		c.GreenPct = &g.Float64
	}
	c.HasImage = c.ImageFile != ""
	return &c, nil
}

// InsertCapture stores a capture and its per-batch rows in one transaction.
func (r *VisionRepo) InsertCapture(c VisionCapture, obs []VisionObservation, now time.Time) (int64, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO vision_captures (camera_key, captured_at, image_file, width, height, green_pct, analysis_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.CameraKey, c.CapturedAt, c.ImageFile, c.Width, c.Height, c.GreenPct, c.AnalysisJSON, VisionTime(now))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, o := range obs {
		if _, err := tx.Exec(`INSERT INTO vision_observations (capture_id, camera_key, batch_code, pots, with_plant, green_pct, seen_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, id, c.CameraKey, o.BatchCode, o.Pots, o.WithPlant, o.GreenPct, c.CapturedAt); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

func (r *VisionRepo) SetCaptureImage(id int64, file string) error {
	_, err := r.db.Exec(`UPDATE vision_captures SET image_file = ? WHERE id = ?`, file, id)
	return err
}

func (r *VisionRepo) Capture(id int64) (*VisionCapture, error) {
	c, err := scanVisionCap(r.db.QueryRow(`SELECT `+visionCapCols+` FROM vision_captures WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

// Captures lists a camera's captures, newest first.
func (r *VisionRepo) Captures(cameraKey string, limit int) ([]VisionCapture, error) {
	rows, err := r.db.Query(`SELECT `+visionCapCols+` FROM vision_captures WHERE camera_key = ?
		ORDER BY captured_at DESC, id DESC LIMIT ?`, cameraKey, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VisionCapture{}
	for rows.Next() {
		c, err := scanVisionCap(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (r *VisionRepo) LatestCapture(cameraKey string) (*VisionCapture, error) {
	list, err := r.Captures(cameraKey, 1)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

func (r *VisionRepo) ObservationsFor(captureID int64) ([]VisionObservation, error) {
	return r.queryObs(`WHERE capture_id = ? ORDER BY batch_code`, captureID)
}

// BatchHistory returns a batch's observations from one camera, newest first.
func (r *VisionRepo) BatchHistory(cameraKey, batchCode string, limit int) ([]VisionObservation, error) {
	return r.queryObs(`WHERE camera_key = ? AND batch_code = ? ORDER BY seen_at DESC, id DESC LIMIT ?`, cameraKey, batchCode, limit)
}

// BatchAsOf returns the newest observation of a batch at or before a time.
func (r *VisionRepo) BatchAsOf(cameraKey, batchCode, at string) (*VisionObservation, error) {
	list, err := r.queryObs(`WHERE camera_key = ? AND batch_code = ? AND seen_at <= ? ORDER BY seen_at DESC, id DESC LIMIT 1`, cameraKey, batchCode, at)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

func (r *VisionRepo) queryObs(where string, args ...any) ([]VisionObservation, error) {
	rows, err := r.db.Query(`SELECT capture_id, camera_key, batch_code, pots, with_plant, green_pct, seen_at
		FROM vision_observations `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VisionObservation{}
	for rows.Next() {
		var o VisionObservation
		if err := rows.Scan(&o.CaptureID, &o.CameraKey, &o.BatchCode, &o.Pots, &o.WithPlant, &o.GreenPct, &o.SeenAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ExpiredImages lists captures older than `before` that still hold a picture,
// except each camera's first capture of a day, which is kept as the long record.
func (r *VisionRepo) ExpiredImages(before string) ([]VisionCapture, error) {
	rows, err := r.db.Query(`SELECT `+visionCapCols+` FROM vision_captures c
		WHERE image_file != '' AND captured_at < ?
		AND id NOT IN (SELECT MIN(id) FROM vision_captures WHERE image_file != ''
			GROUP BY camera_key, substr(captured_at, 1, 10))
		AND id NOT IN (SELECT capture_id FROM vision_labels)`, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VisionCapture{}
	for rows.Next() {
		c, err := scanVisionCap(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// ---- plant corrections ---------------------------------------------------------

// VisionLabel is a person's corrected list of plants for one still.
type VisionLabel struct {
	CaptureID  int64  `json:"capture_id"`
	PlantsJSON string `json:"-"`
	LabeledBy  string `json:"labeled_by"`
	LabeledAt  string `json:"labeled_at"`
}

func (r *VisionRepo) SaveLabel(l VisionLabel) error {
	_, err := r.db.Exec(`INSERT INTO vision_labels (capture_id, plants_json, labeled_by, labeled_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(capture_id) DO UPDATE SET plants_json = excluded.plants_json,
			labeled_by = excluded.labeled_by, labeled_at = excluded.labeled_at`,
		l.CaptureID, l.PlantsJSON, l.LabeledBy, l.LabeledAt)
	return err
}

func (r *VisionRepo) DeleteLabel(captureID int64) error {
	_, err := r.db.Exec(`DELETE FROM vision_labels WHERE capture_id = ?`, captureID)
	return err
}

func (r *VisionRepo) Label(captureID int64) (*VisionLabel, error) {
	var l VisionLabel
	err := r.db.QueryRow(`SELECT capture_id, plants_json, labeled_by, labeled_at FROM vision_labels WHERE capture_id = ?`,
		captureID).Scan(&l.CaptureID, &l.PlantsJSON, &l.LabeledBy, &l.LabeledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &l, err
}

// LatestLabelBefore is the newest correction on an earlier still from the same
// camera, with that still's time, or nil. A fixed camera sees the same pots
// from one still to the next, so a person's last correction carries forward.
func (r *VisionRepo) LatestLabelBefore(cameraKey, capturedAt string) (*VisionLabel, string, error) {
	var l VisionLabel
	var at string
	err := r.db.QueryRow(`SELECT l.capture_id, l.plants_json, l.labeled_by, l.labeled_at, c.captured_at
		FROM vision_labels l JOIN vision_captures c ON c.id = l.capture_id
		WHERE c.camera_key = ? AND c.captured_at < ?
		ORDER BY c.captured_at DESC LIMIT 1`, cameraKey, capturedAt).
		Scan(&l.CaptureID, &l.PlantsJSON, &l.LabeledBy, &l.LabeledAt, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return &l, at, nil
}

// LabelCount is how many stills from a camera people have corrected.
func (r *VisionRepo) LabelCount(cameraKey string) int {
	var n int
	_ = r.db.QueryRow(`SELECT COUNT(*) FROM vision_labels l JOIN vision_captures c ON c.id = l.capture_id
		WHERE c.camera_key = ?`, cameraKey).Scan(&n)
	return n
}

// ---- alerts -----------------------------------------------------------------

const visionAlertCols = `id, alert_key, kind, camera_key, batch_code, message, opened_at, closed_at, acked_at, acked_by`

func (r *VisionRepo) queryAlerts(where string, args ...any) ([]VisionAlert, error) {
	rows, err := r.db.Query(`SELECT `+visionAlertCols+` FROM vision_alerts `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VisionAlert{}
	for rows.Next() {
		var a VisionAlert
		if err := rows.Scan(&a.ID, &a.AlertKey, &a.Kind, &a.CameraKey, &a.BatchCode, &a.Message, &a.OpenedAt, &a.ClosedAt, &a.AckedAt, &a.AckedBy); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *VisionRepo) OpenAlerts() ([]VisionAlert, error) {
	return r.queryAlerts(`WHERE closed_at = '' ORDER BY opened_at DESC, id DESC`)
}

func (r *VisionRepo) RecentAlerts(limit int) ([]VisionAlert, error) {
	return r.queryAlerts(`ORDER BY opened_at DESC, id DESC LIMIT ?`, limit)
}

// OpenAlert opens the alert unless one with the same key is already open.
// It reports whether a new alert was opened.
func (r *VisionRepo) OpenAlert(a VisionAlert, now time.Time) (bool, error) {
	var n int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM vision_alerts WHERE alert_key = ? AND closed_at = ''`, a.AlertKey).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		_, err := r.db.Exec(`UPDATE vision_alerts SET message = ? WHERE alert_key = ? AND closed_at = ''`, a.Message, a.AlertKey)
		return false, err
	}
	_, err := r.db.Exec(`INSERT INTO vision_alerts (alert_key, kind, camera_key, batch_code, message, opened_at)
		VALUES (?, ?, ?, ?, ?, ?)`, a.AlertKey, a.Kind, a.CameraKey, a.BatchCode, a.Message, VisionTime(now))
	return err == nil, err
}

// CloseAlert closes the open alert with this key and reports whether one was open.
func (r *VisionRepo) CloseAlert(key string, now time.Time) (bool, error) {
	res, err := r.db.Exec(`UPDATE vision_alerts SET closed_at = ? WHERE alert_key = ? AND closed_at = ''`, VisionTime(now), key)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (r *VisionRepo) AckAlert(id int64, by string, now time.Time) (bool, error) {
	res, err := r.db.Exec(`UPDATE vision_alerts SET acked_at = ?, acked_by = ? WHERE id = ? AND acked_at = ''`, VisionTime(now), by, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ---- camera boxes -----------------------------------------------------------

func (r *VisionRepo) Devices() ([]VisionDevice, error) {
	rows, err := r.db.Query(`SELECT id, name, created_at, last_seen_at FROM vision_devices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VisionDevice{}
	for rows.Next() {
		var d VisionDevice
		if err := rows.Scan(&d.ID, &d.Name, &d.CreatedAt, &d.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *VisionRepo) InsertDevice(name, tokenHash string, now time.Time) (int64, error) {
	res, err := r.db.Exec(`INSERT INTO vision_devices (name, token_hash, created_at) VALUES (?, ?, ?)`, name, tokenHash, VisionTime(now))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (r *VisionRepo) DeleteDevice(id int64) error {
	_, err := r.db.Exec(`DELETE FROM vision_devices WHERE id = ?`, id)
	return err
}

// DeviceByHash finds the camera box holding a token and stamps it as seen.
func (r *VisionRepo) DeviceByHash(tokenHash string, now time.Time) (*VisionDevice, error) {
	var d VisionDevice
	err := r.db.QueryRow(`SELECT id, name, created_at, last_seen_at FROM vision_devices WHERE token_hash = ?`, tokenHash).
		Scan(&d.ID, &d.Name, &d.CreatedAt, &d.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, _ = r.db.Exec(`UPDATE vision_devices SET last_seen_at = ? WHERE id = ?`, VisionTime(now), d.ID)
	return &d, nil
}

// LastSeen is the newest time any camera box reported, "" if never.
func (r *VisionRepo) LastSeen() string {
	var s sql.NullString
	_ = r.db.QueryRow(`SELECT MAX(last_seen_at) FROM vision_devices`).Scan(&s)
	return s.String
}

// ---- measurements between stills ------------------------------------------------

type VisionMeasure struct {
	CameraKey string  `json:"camera_key"`
	At        string  `json:"at"`
	Plants    int     `json:"plants"`
	LeafPct   float64 `json:"leaf_pct"`
	GreenPct  float64 `json:"green_pct"`
	PinkPct   float64 `json:"pink_pct"`
}

func (r *VisionRepo) InsertMeasure(m VisionMeasure) error {
	_, err := r.db.Exec(`INSERT INTO vision_measures (camera_key, at, plants, leaf_pct, green_pct, pink_pct)
		VALUES (?, ?, ?, ?, ?, ?)`, m.CameraKey, m.At, m.Plants, m.LeafPct, m.GreenPct, m.PinkPct)
	return err
}

// Measures lists a camera's measurements since a time, oldest first.
func (r *VisionRepo) Measures(cameraKey, since string, limit int) ([]VisionMeasure, error) {
	rows, err := r.db.Query(`SELECT camera_key, at, plants, leaf_pct, green_pct, pink_pct FROM vision_measures
		WHERE camera_key = ? AND at >= ? ORDER BY at ASC LIMIT ?`, cameraKey, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VisionMeasure{}
	for rows.Next() {
		var m VisionMeasure
		if err := rows.Scan(&m.CameraKey, &m.At, &m.Plants, &m.LeafPct, &m.GreenPct, &m.PinkPct); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *VisionRepo) PruneMeasures(before string) error {
	_, err := r.db.Exec(`DELETE FROM vision_measures WHERE at < ?`, before)
	return err
}

// ---- vision-model assessments -----------------------------------------------------

type VisionAssessment struct {
	CaptureID    int64  `json:"capture_id"`
	Model        string `json:"model"`
	ResultJSON   string `json:"-"`
	Error        string `json:"error,omitempty"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	CreatedAt    string `json:"created_at"`
}

func (r *VisionRepo) SaveAssessment(a VisionAssessment) error {
	_, err := r.db.Exec(`INSERT INTO vision_assessments (capture_id, model, result_json, error, input_tokens, output_tokens, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(capture_id) DO UPDATE SET model = excluded.model, result_json = excluded.result_json,
			error = excluded.error, input_tokens = excluded.input_tokens, output_tokens = excluded.output_tokens,
			created_at = excluded.created_at`,
		a.CaptureID, a.Model, a.ResultJSON, a.Error, a.InputTokens, a.OutputTokens, a.CreatedAt)
	return err
}

func (r *VisionRepo) Assessment(captureID int64) (*VisionAssessment, error) {
	var a VisionAssessment
	err := r.db.QueryRow(`SELECT capture_id, model, result_json, error, input_tokens, output_tokens, created_at
		FROM vision_assessments WHERE capture_id = ?`, captureID).
		Scan(&a.CaptureID, &a.Model, &a.ResultJSON, &a.Error, &a.InputTokens, &a.OutputTokens, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &a, err
}

// AssessmentTotals is how many assessments ran since a time and their tokens.
func (r *VisionRepo) AssessmentTotals(since string) (n int, in, out int64) {
	_ = r.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(input_tokens), 0), COALESCE(SUM(output_tokens), 0)
		FROM vision_assessments WHERE created_at >= ?`, since).Scan(&n, &in, &out)
	return
}
