package api

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"propagation-controller/internal/batch"
	"propagation-controller/internal/storage"
)

// Propagation batches: what is on the rack, where it came from,
// how many, and a dated log of what happened to it. The shape is the shared
// two-sheet batch format (docs/BATCH-FORMAT.md) so the same rows export to CSV
// and can be read by Long Watch or kept by hand in a spreadsheet.

type batchView struct {
	storage.Batch
	Log []storage.BatchLogEntry `json:"log,omitempty"`
}

func (s *Server) handleListBatches(w http.ResponseWriter, r *http.Request) {
	list, err := s.Batches.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"batches": list})
}

func (s *Server) batchFromPath(w http.ResponseWriter, r *http.Request) *storage.Batch {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "batch id must be a number")
		return nil
	}
	b, err := s.Batches.Get(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil
	}
	if b == nil {
		writeError(w, http.StatusNotFound, "no such batch")
		return nil
	}
	return b
}

func (s *Server) writeBatch(w http.ResponseWriter, status int, id int64) {
	b, err := s.Batches.Get(id)
	if !readBack(w, "batch", b, err) {
		return
	}
	log, err := s.Batches.Log(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, status, batchView{Batch: *b, Log: log})
}

func (s *Server) handleGetBatch(w http.ResponseWriter, r *http.Request) {
	if b := s.batchFromPath(w, r); b != nil {
		s.writeBatch(w, http.StatusOK, b.ID)
	}
}

func (s *Server) handleCreateBatch(w http.ResponseWriter, r *http.Request) {
	var f batch.Fields
	if err := readJSON(w, r, &f); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	b, err := batch.New(f, s.Zones, time.Now())
	if err == nil {
		err = batch.CodeFree(s.Batches, b.BatchCode)
	}
	if err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	id, err := s.Batches.Insert(b, batch.Opening(b, eventActor(r)))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.EventLog.Info("batch_created", fmt.Sprintf("batch %s (%s) started", b.BatchCode, b.Species), eventActor(r), nil)
	s.writeBatch(w, http.StatusCreated, id)
}

func (s *Server) handlePatchBatch(w http.ResponseWriter, r *http.Request) {
	b := s.batchFromPath(w, r)
	if b == nil {
		return
	}
	var f batch.Fields
	if err := readJSON(w, r, &f); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	before := *b
	err := batch.Apply(b, f, s.Zones)
	if err == nil && b.BatchCode != before.BatchCode {
		err = batch.CodeFree(s.Batches, b.BatchCode)
	}
	if err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	if err := s.Batches.Update(*b, batch.MoveLines(before, *b, eventActor(r), time.Now())); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeBatch(w, http.StatusOK, b.ID)
}

// handleBatchLog adds a dated line to a batch's log (see batch.AddLine).
func (s *Server) handleBatchLog(w http.ResponseWriter, r *http.Request) {
	b := s.batchFromPath(w, r)
	if b == nil {
		return
	}
	var l batch.LogLine
	if err := readJSON(w, r, &l); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	entry, err := batch.AddLine(b, l, eventActor(r), s.Zones, time.Now())
	if err != nil {
		writeError(w, refusalStatus(err), err.Error())
		return
	}
	if err := s.Batches.Update(*b, []storage.BatchLogEntry{entry}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeBatch(w, http.StatusCreated, b.ID)
}

func (s *Server) handleDeleteBatch(w http.ResponseWriter, r *http.Request) {
	b := s.batchFromPath(w, r)
	if b == nil {
		return
	}
	if err := s.Batches.Delete(b.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.EventLog.Info("batch_deleted", fmt.Sprintf("batch %s deleted", b.BatchCode), eventActor(r), nil)
	w.WriteHeader(http.StatusNoContent)
}

// ---- export: the two sheets -------------------------------------------------

var (
	batchSheetHeader = []string{"batch_code", "species", "species_code", "source", "started_on", "method",
		"container", "medium", "count_started", "count_current", "status", "location", "notes"}
	logSheetHeader = []string{"batch_code", "date", "event", "count", "location", "note",
		"waterings", "moisture_low_pct", "moisture_high_pct", "light_hours", "conditions_source"}
)

func intCell(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

func pctCell(f *float64) string {
	if f == nil {
		return ""
	}
	return strconv.FormatFloat(*f, 'f', 1, 64)
}

// shelfNames maps zone_key to the words a person reads: "Shelf 2".
func (s *Server) shelfNames() map[string]string {
	out := map[string]string{}
	if zs, err := s.Zones.List(); err == nil {
		for _, z := range zs {
			out[z.ZoneKey] = z.Name
		}
	}
	return out
}

func (s *Server) exportGate(w http.ResponseWriter, r *http.Request, filename string) *csv.Writer {
	// Seed sources and counts are the grower's records, and the read API is
	// reachable from the internet, so exports are for signed-in people.
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	return csv.NewWriter(w)
}

func (s *Server) handleExportBatches(w http.ResponseWriter, r *http.Request) {
	list, err := s.Batches.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cw := s.exportGate(w, r, "propagation-batches-v1.csv")
	if cw == nil {
		return
	}
	names := s.shelfNames()
	_ = cw.Write(batchSheetHeader)
	for _, b := range list {
		_ = cw.Write([]string{b.BatchCode, b.Species, b.SpeciesCode, b.Source, b.StartedOn, b.Method,
			b.Container, b.Medium, intCell(b.CountStarted), intCell(b.CountCurrent), b.Status,
			names[b.ZoneKey], b.Notes})
	}
	cw.Flush()
}

func (s *Server) handleExportBatchLog(w http.ResponseWriter, r *http.Request) {
	list, err := s.Batches.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	all, err := s.Batches.Log(0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cw := s.exportGate(w, r, "propagation-log-v1.csv")
	if cw == nil {
		return
	}
	byBatch := map[int64][]storage.BatchLogEntry{}
	for _, e := range all {
		byBatch[e.BatchID] = append(byBatch[e.BatchID], e)
	}
	names := s.shelfNames()
	now := time.Now()
	_ = cw.Write(logSheetHeader)
	for _, b := range list {
		log := byBatch[b.ID]
		for _, e := range log {
			_ = cw.Write([]string{b.BatchCode, e.OccurredOn, e.Event, intCell(e.Count), names[e.ZoneKey], e.Note, "", "", "", "", ""})
		}
		// What the rack measured while the batch sat on it, a week per row,
		// dated the last day of that week. light_hours is in the format but
		// this unit does not yet total it, so the cell is left empty.
		for _, sp := range batch.Spans(log, now) {
			for _, wk := range batch.WeekChunks(sp) {
				c, err := s.Batches.Conditions(wk.ZoneKey, wk.From, wk.To)
				if err != nil || (c.Waterings == 0 && c.MoistureLow == nil && c.MoistureHigh == nil) {
					continue
				}
				last := wk.To.Add(-time.Second)
				_ = cw.Write([]string{b.BatchCode, last.Format(batch.DateLayout), "conditions", "", names[wk.ZoneKey], "",
					strconv.Itoa(c.Waterings), pctCell(c.MoistureLow), pctCell(c.MoistureHigh), "", "measured"})
			}
		}
	}
	cw.Flush()
}
