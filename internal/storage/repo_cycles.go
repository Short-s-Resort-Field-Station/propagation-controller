package storage

import (
	"database/sql"
	"errors"
	"time"
)

type Cycle struct {
	ID                       int64      `json:"id"`
	ZoneID                   int64      `json:"zone_id"`
	ZoneKey                  string     `json:"zone_key"`
	StartedAt                time.Time  `json:"started_at"`
	EndedAt                  *time.Time `json:"ended_at,omitempty"`
	RequestedDurationSeconds *int       `json:"requested_duration_seconds,omitempty"`
	ActualDurationSeconds    *int       `json:"actual_duration_seconds,omitempty"`
	TriggerType              string     `json:"trigger_type"`
	TriggerSource            *string    `json:"trigger_source,omitempty"`
	// RequestedBy is the signed-in person who asked for a run, drain or
	// purge (a username, or "Rack Console"); nil for scheduled, moisture and
	// engine-started cycles. Public reads drop it.
	RequestedBy         *string  `json:"requested_by,omitempty"`
	ReservoirLevelStart *float64 `json:"reservoir_level_start,omitempty"`
	ReservoirLevelEnd   *float64 `json:"reservoir_level_end,omitempty"`
	SoilMoistureStart   *float64 `json:"soil_moisture_start,omitempty"`
	SoilMoistureEnd     *float64 `json:"soil_moisture_end,omitempty"`
	Result              string   `json:"result"`
	AbortReason         *string  `json:"abort_reason,omitempty"`
	ErrorMessage        *string  `json:"error_message,omitempty"`
}

// Cycle results, as stored in irrigation_cycles.result.
const (
	CycleRunning   = "running"
	CycleComplete  = "complete"
	CycleAborted   = "aborted"
	CycleFailed    = "failed"
	CycleLockedOut = "locked_out"
)

// Trigger types: what started a cycle. A manual run's trigger type is the
// screen it came from (api, manual_web, manual_touch).
const (
	TriggerSchedule = "schedule"           // a timed irrigation schedule
	TriggerMoisture = "moisture_threshold" // a moisture rule fell below its trigger
	TriggerSystem   = "system"             // the engine itself: a post-drain purge or a restart drain
)

// Trigger sources that mark a cycle that ran the valve with the pump off:
// a drain-back on request, or the automatic purge after a soak.
const (
	SourceDrain = "drain"
	SourcePurge = "purge"
)

// SQL conditions on irrigation_cycles, built from the constants above.
const (
	notDrainOrPurge = "COALESCE(trigger_source, '') NOT IN ('" + SourceDrain + "', '" + SourcePurge + "')"
	notLockedOut    = "result != '" + CycleLockedOut + "'"
	pumpRan         = "COALESCE(actual_duration_seconds, 0) > 0"
)

type CycleRepo struct{ db *sql.DB }

func NewCycleRepo(db *sql.DB) *CycleRepo { return &CycleRepo{db: db} }

// CycleStart is what is known about a cycle when it leaves the queue.
type CycleStart struct {
	ZoneID           int64
	RequestedSeconds int
	TriggerType      string
	TriggerSource    *string
	RequestedBy      string // "" when nobody asked: stored as NULL
	ReservoirStart   *float64
	MoistureStart    *float64
}

// Insert records a cycle the moment it leaves the queue, so an active
// cycle is visible in history immediately (result = "running").
func (r *CycleRepo) Insert(c CycleStart) (int64, error) {
	var requestedBy *string
	if c.RequestedBy != "" {
		requestedBy = &c.RequestedBy
	}
	res, err := r.db.Exec(
		`INSERT INTO irrigation_cycles
		 (zone_id, started_at, requested_duration_seconds, trigger_type, trigger_source, requested_by,
		  reservoir_level_start, soil_moisture_start, result)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'running')`,
		c.ZoneID, time.Now().UTC(), c.RequestedSeconds, c.TriggerType, c.TriggerSource, requestedBy,
		c.ReservoirStart, c.MoistureStart,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (r *CycleRepo) Finish(id int64, actualSeconds *int, result string,
	abortReason, errorMessage *string, reservoirEnd, moistureEnd *float64) error {
	_, err := r.db.Exec(
		`UPDATE irrigation_cycles SET
		 ended_at = ?, actual_duration_seconds = ?, result = ?,
		 abort_reason = ?, error_message = ?, reservoir_level_end = ?, soil_moisture_end = ?
		 WHERE id = ?`,
		time.Now().UTC(), actualSeconds, result, abortReason, errorMessage,
		reservoirEnd, moistureEnd, id,
	)
	return err
}

const cycleColumns = `c.id, c.zone_id, z.zone_key, c.started_at, c.ended_at,
	c.requested_duration_seconds, c.actual_duration_seconds, c.trigger_type, c.trigger_source, c.requested_by,
	c.reservoir_level_start, c.reservoir_level_end, c.soil_moisture_start, c.soil_moisture_end,
	c.result, c.abort_reason, c.error_message`

func scanCycle(row interface{ Scan(...any) error }) (Cycle, error) {
	var c Cycle
	err := row.Scan(&c.ID, &c.ZoneID, &c.ZoneKey, &c.StartedAt, &c.EndedAt,
		&c.RequestedDurationSeconds, &c.ActualDurationSeconds, &c.TriggerType, &c.TriggerSource, &c.RequestedBy,
		&c.ReservoirLevelStart, &c.ReservoirLevelEnd, &c.SoilMoistureStart, &c.SoilMoistureEnd,
		&c.Result, &c.AbortReason, &c.ErrorMessage)
	return c, err
}

func (r *CycleRepo) Get(id int64) (*Cycle, error) {
	c, err := scanCycle(r.db.QueryRow(
		`SELECT `+cycleColumns+` FROM irrigation_cycles c
		 JOIN irrigation_zones z ON z.id = c.zone_id WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *CycleRepo) List(zoneKey string, limit int) ([]Cycle, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `SELECT ` + cycleColumns + ` FROM irrigation_cycles c
	          JOIN irrigation_zones z ON z.id = c.zone_id`
	args := []any{}
	if zoneKey != "" {
		query += ` WHERE z.zone_key = ?`
		args = append(args, zoneKey)
	}
	query += ` ORDER BY c.started_at DESC, c.id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cycles []Cycle
	for rows.Next() {
		c, err := scanCycle(rows)
		if err != nil {
			return nil, err
		}
		cycles = append(cycles, c)
	}
	return cycles, rows.Err()
}

// lastCycle is the newest cycle on a zone matching an extra SQL condition
// (on irrigation_cycles columns), or nil if there is none.
func (r *CycleRepo) lastCycle(zoneID int64, where string) (*Cycle, error) {
	c, err := scanCycle(r.db.QueryRow(
		`SELECT `+cycleColumns+` FROM irrigation_cycles c
		 JOIN irrigation_zones z ON z.id = c.zone_id
		 WHERE c.zone_id = ? AND (`+where+`)
		 ORDER BY c.started_at DESC, c.id DESC LIMIT 1`, zoneID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// LastByTriggerForZone is the most recent cycle on this shelf started by one
// kind of trigger (storage.TriggerMoisture, say), refused attempts included.
// The moisture rule uses it to learn what became of the watering it asked for.
func (r *CycleRepo) LastByTriggerForZone(zoneID int64, triggerType string) (*Cycle, error) {
	c, err := scanCycle(r.db.QueryRow(
		`SELECT `+cycleColumns+` FROM irrigation_cycles c
		 JOIN irrigation_zones z ON z.id = c.zone_id
		 WHERE c.zone_id = ? AND c.trigger_type = ?
		 ORDER BY c.started_at DESC, c.id DESC LIMIT 1`, zoneID, triggerType))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// LastForZone is the most recent cycle of any kind on this shelf, refused
// attempts included.
func (r *CycleRepo) LastForZone(zoneID int64) (*Cycle, error) {
	return r.lastCycle(zoneID, "1")
}

// LastWateringForZone is the most recent cycle that ran the pump on this
// shelf. Drains and purges record 0 s of pump time and refused attempts
// record none, so "Last Water" on the screens does not show those.
func (r *CycleRepo) LastWateringForZone(zoneID int64) (*Cycle, error) {
	return r.lastCycle(zoneID, pumpRan+" AND "+notDrainOrPurge)
}

// LastAttemptForZone is the most recent cycle that was not refused
// (anything but locked_out): soaks, hand drains and the automatic purge
// all count. The moisture rule's minimum interval runs from it, so a purge
// or a hand drain also restarts that interval.
func (r *CycleRepo) LastAttemptForZone(zoneID int64) (*Cycle, error) {
	return r.lastCycle(zoneID, notLockedOut)
}

// CountCyclesSince counts cycles for a zone with the given trigger type that
// started after the cutoff, refused attempts excluded. Used for
// max-cycles-per-day enforcement.
func (r *CycleRepo) CountCyclesSince(zoneID int64, triggerType string, since time.Time) (int, error) {
	var n int
	err := r.db.QueryRow(
		`SELECT COUNT(*) FROM irrigation_cycles
		 WHERE zone_id = ? AND trigger_type = ? AND started_at >= ? AND `+notLockedOut,
		zoneID, triggerType, since.UTC()).Scan(&n)
	return n, err
}

// AbortInterrupted marks every cycle still "running" as aborted. Called once
// at engine start: a cycle can only be left running by a crash or power loss,
// and the startup safe-state has already closed its valve.
func (r *CycleRepo) AbortInterrupted(reason string) (int64, error) {
	res, err := r.db.Exec(
		`UPDATE irrigation_cycles SET ended_at = ?, result = '`+CycleAborted+`', abort_reason = ?
		 WHERE result = '`+CycleRunning+`'`, time.Now().UTC(), reason)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RunningZoneKeys lists the zones with a cycle still marked "running" —
// read at engine start, before AbortInterrupted, to know which trays a crash
// or power loss may have left holding water. Purges are skipped: a
// 60-second valve re-open leaves nothing behind.
func (r *CycleRepo) RunningZoneKeys() ([]string, error) {
	rows, err := r.db.Query(
		`SELECT DISTINCT z.zone_key FROM irrigation_cycles c
		 JOIN irrigation_zones z ON z.id = c.zone_id
		 WHERE c.result = '` + CycleRunning + `' AND COALESCE(c.trigger_source, '') != '` + SourcePurge + `'
		 ORDER BY z.zone_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
