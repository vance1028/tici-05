// Package httpapi is the HTTP surface of the traceability service.
//
// Every handler is a thin shell: it reads the request, asks a package below for an answer,
// and turns a failure into the status its code stands for. Nothing below this package
// knows about HTTP.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"tici/internal/audit"
	"tici/internal/chain"
	"tici/internal/errs"
	"tici/internal/grade"
	"tici/internal/intake"
	"tici/internal/model"
	"tici/internal/store"
	"tici/internal/submit"
)

// OfferBudget is how long one reading may wait for room in the intake queue before the
// bench is told it was not taken.
const OfferBudget = 200 * time.Millisecond

// Server wires the store, the intake queue and the regulator client to HTTP endpoints.
type Server struct {
	store     *store.Store
	queue     *intake.Queue
	submitter *submit.Submitter
	journal   *audit.Journal

	// sealer owns a buffer, so only one request may be sealing at a time.
	sealMu sync.Mutex
	sealer *chain.Sealer

	// reports holds the last consistency report worked out for each pack.
	reportMu sync.RWMutex
	reports  map[string]intake.Report

	mux *http.ServeMux
}

// New builds the server and registers routes. A nil journal means the service keeps no
// audit journal, which is how it runs when no journal path is configured.
func New(st *store.Store, q *intake.Queue, sub *submit.Submitter, journal *audit.Journal) *Server {
	s := &Server{
		store:     st,
		queue:     q,
		submitter: sub,
		journal:   journal,
		sealer:    chain.NewSealer(),
		reports:   map[string]intake.Report{},
		mux:       http.NewServeMux(),
	}
	s.routes()
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.mux.HandleFunc("GET /api/codes", s.codes)
	s.mux.HandleFunc("GET /api/bands", s.bands)
	s.mux.HandleFunc("GET /api/parties", s.parties)
	s.mux.HandleFunc("GET /api/packs", s.packs)
	s.mux.HandleFunc("GET /api/packs/{id}", s.pack)
	s.mux.HandleFunc("GET /api/packs/{id}/grade", s.gradeOf)
	s.mux.HandleFunc("GET /api/packs/{id}/custody", s.custody)
	s.mux.HandleFunc("GET /api/packs/{id}/passport", s.passport)
	s.mux.HandleFunc("GET /api/packs/{id}/consistency", s.consistency)
	s.mux.HandleFunc("GET /api/manifests", s.manifests)
	s.mux.HandleFunc("GET /api/manifests/{id}", s.manifest)
	s.mux.HandleFunc("GET /api/carbon", s.carbon)
	s.mux.HandleFunc("POST /api/packs/{id}/readings", s.addReadings)
	s.mux.HandleFunc("POST /api/packs/{id}/analysis", s.runAnalysis)
	s.mux.HandleFunc("POST /api/packs/{id}/transfer", s.transfer)
	s.mux.HandleFunc("POST /api/manifests/{id}/submit", s.submitManifest)
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorResponse struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

// statusFor maps a failure's code onto the status the API answers with.
func statusFor(err error) int {
	switch errs.CodeOf(err) {
	case errs.CodeNotFound:
		return http.StatusNotFound
	case errs.CodeBadRequest:
		return http.StatusBadRequest
	case errs.CodeConflict:
		return http.StatusConflict
	case errs.CodeUnprocessable:
		return http.StatusUnprocessableEntity
	case errs.CodeUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func writeError(w http.ResponseWriter, err error) {
	writeJSON(w, statusFor(err), errorResponse{Code: string(errs.CodeOf(err)), Error: err.Error()})
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errs.Wrap(errs.CodeBadRequest, err, "body cannot be read")
	}
	return nil
}

// note writes one record to the audit journal, when there is one. A journal that cannot
// take the record is reported, because a handover nobody can prove happened is worse than
// a handover that was refused.
func (s *Server) note(kind, packID, text string) error {
	if s.journal == nil {
		return nil
	}
	if _, err := s.journal.Append(audit.Record{Kind: kind, PackID: packID, Note: text}); err != nil {
		return err
	}
	return s.journal.Flush()
}

// --- read handlers ---

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"journal":  s.journal != nil,
		"queue":    s.queue.Len(),
		"queueCap": s.queue.Cap(),
	})
}

func (s *Server) codes(w http.ResponseWriter, r *http.Request) {
	type row struct {
		Code   string `json:"code"`
		Status int    `json:"status"`
	}
	out := make([]row, 0, len(errs.Codes()))
	for _, c := range errs.Codes() {
		out = append(out, row{Code: string(c), Status: statusFor(errs.Sentinel(c))})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) bands(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, grade.Bands())
}

func (s *Server) parties(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Parties())
}

func (s *Server) packs(w http.ResponseWriter, r *http.Request) {
	type row struct {
		ID          string `json:"id"`
		VIN         string `json:"vin"`
		Chemistry   string `json:"chemistry"`
		RetiredOn   string `json:"retired_on"`
		Cells       int    `json:"cells"`
		MeasuredMAh int64  `json:"measured_mah"`
		RatedMAh    int64  `json:"rated_mah"`
		CycleCount  int64  `json:"cycle_count"`
		HolderID    string `json:"holder_id"`
		Handovers   int    `json:"handovers"`
	}
	all := s.store.Packs()
	out := make([]row, 0, len(all))
	for _, p := range all {
		out = append(out, row{
			ID: p.ID, VIN: p.VIN, Chemistry: string(p.Chemistry),
			RetiredOn: p.RetiredOnText(), Cells: len(p.Cells),
			MeasuredMAh: p.MeasuredMAh(), RatedMAh: p.RatedMAh,
			CycleCount: p.CycleCount, HolderID: p.HolderID,
			Handovers: len(s.store.Custody(p.ID)),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) pack(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.Pack(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// gradeOf answers with what the pack is still good for.
func (s *Server) gradeOf(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.Pack(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	verdict := grade.Judge(p)
	writeJSON(w, http.StatusOK, map[string]any{
		"verdict":          verdict,
		"reusable":         grade.Reusable(verdict.Grade),
		"avoided_co2e_g":   grade.AvoidedCO2eG(p.MassG, verdict.Grade),
		"measured_mah":     p.MeasuredMAh(),
		"rated_mah":        p.RatedMAh,
		"max_cycles":       grade.MaxCycles,
		"pack_cycle_count": p.CycleCount,
	})
}

func (s *Server) custody(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.Pack(id); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.store.Custody(id))
}

// passport answers with the sealed chain of custody and whether it still checks out.
func (s *Server) passport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.Pack(id); err != nil {
		writeError(w, err)
		return
	}
	events := s.store.Custody(id)

	s.sealMu.Lock()
	sealed := s.sealer.Seal(events)
	s.sealMu.Unlock()

	out := map[string]any{
		"pack_id":  id,
		"chain":    sealed,
		"head":     chain.Head(sealed),
		"verified": true,
	}
	if err := chain.Verify(sealed); err != nil {
		out["verified"] = false
		out["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) consistency(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.Pack(id); err != nil {
		writeError(w, err)
		return
	}
	s.reportMu.RLock()
	report, ok := s.reports[id]
	s.reportMu.RUnlock()
	if !ok {
		writeError(w, errs.New(errs.CodeNotFound,
			"pack %s has not been analysed yet", id))
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) manifests(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Manifests())
}

func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	m, err := s.store.Manifest(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// carbon answers with the emissions each pack's disposition avoids.
func (s *Server) carbon(w http.ResponseWriter, r *http.Request) {
	type row struct {
		PackID   string `json:"pack_id"`
		Grade    string `json:"grade"`
		Reusable bool   `json:"reusable"`
		MassG    int64  `json:"mass_g"`
		AvoidedG int64  `json:"avoided_co2e_g"`
	}
	all := s.store.Packs()
	out := make([]row, 0, len(all))
	var total int64
	for _, p := range all {
		v := grade.Judge(p)
		avoided := grade.AvoidedCO2eG(p.MassG, v.Grade)
		total += avoided
		out = append(out, row{
			PackID: p.ID, Grade: string(v.Grade), Reusable: grade.Reusable(v.Grade),
			MassG: p.MassG, AvoidedG: avoided,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"packs":                out,
		"total_avoided_co2e_g": total,
		"per_kg_reuse_g":       grade.AvoidedPerKgReuseG,
		"per_kg_recover_g":     grade.AvoidedPerKgRecoverG,
	})
}

// --- write handlers ---

// addReadings takes a batch of bench readings into the intake queue.
//
// The batch stops at the first reading the queue cannot take, and the bench is told how
// many made it in. The readings that made it in stay in the queue; nothing is rolled back,
// because a reading that was measured is a fact.
func (s *Server) addReadings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.Pack(id); err != nil {
		writeError(w, err)
		return
	}
	var req struct {
		Readings []struct {
			CellID         string `json:"cell_id"`
			CapacityMAh    int64  `json:"capacity_mah"`
			ResistanceUOhm int64  `json:"resistance_uohm"`
			Bench          string `json:"bench"`
		} `json:"readings"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	if len(req.Readings) == 0 {
		writeError(w, errs.New(errs.CodeBadRequest, "a batch needs at least one reading"))
		return
	}

	accepted := 0
	for _, one := range req.Readings {
		if one.CellID == "" {
			writeError(w, errs.New(errs.CodeBadRequest,
				"reading %d has no cell id", accepted+1))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), OfferBudget)
		err := s.queue.Offer(ctx, model.Reading{
			PackID: id, CellID: one.CellID, CapacityMAh: one.CapacityMAh,
			ResistanceUOhm: one.ResistanceUOhm, Bench: one.Bench,
		})
		cancel()
		if err != nil {
			writeJSON(w, statusFor(err), map[string]any{
				"pack_id":  id,
				"offered":  len(req.Readings),
				"accepted": accepted,
				"queued":   s.queue.Len(),
				"code":     string(errs.CodeOf(err)),
				"error":    err.Error(),
			})
			return
		}
		accepted++
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"pack_id":  id,
		"offered":  len(req.Readings),
		"accepted": accepted,
		"queued":   s.queue.Len(),
	})
}

// runAnalysis empties the intake queue and works out the consistency report.
func (s *Server) runAnalysis(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.Pack(id); err != nil {
		writeError(w, err)
		return
	}
	drained := s.queue.Drain()
	s.store.AddReadings(drained)

	report := intake.Analyse(id, s.store.Readings(id))
	s.reportMu.Lock()
	s.reports[id] = report
	s.reportMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"drained": len(drained),
		"report":  report,
	})
}

// transfer records one handover of a pack.
func (s *Server) transfer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		ToID    string `json:"to_id"`
		Purpose string `json:"purpose"`
		Day     int    `json:"day"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	event, err := s.store.Transfer(id, req.ToID, req.Purpose, req.Day)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.note(audit.KindTransfer, id, req.Purpose+" -> "+req.ToID); err != nil {
		writeError(w, errs.Wrap(errs.CodeInternal, err,
			"handover of pack %s could not be recorded in the journal", id))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"event":      event,
		"handovers":  len(s.store.Custody(id)),
		"generation": s.store.Generation(),
	})
}

// submitManifest files a transfer manifest with the regulator.
func (s *Server) submitManifest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m, err := s.store.Manifest(id)
	if err != nil {
		writeError(w, err)
		return
	}
	if m.State == model.ManifestSubmitted {
		writeError(w, errs.New(errs.CodeConflict, "manifest %s is already on file", id))
		return
	}

	receipt, attempts, err := s.submitter.Submit(r.Context(), m)
	if err != nil {
		updated, uerr := s.store.UpdateManifest(id, model.ManifestRejected, "", attempts, err.Error())
		if uerr != nil {
			writeError(w, uerr)
			return
		}
		writeJSON(w, statusFor(err), map[string]any{
			"manifest": updated,
			"attempts": attempts,
			"allowed":  s.submitter.Attempts(),
			"code":     string(errs.CodeOf(err)),
			"error":    err.Error(),
		})
		return
	}
	updated, uerr := s.store.UpdateManifest(id, model.ManifestSubmitted, receipt.ID, attempts, "")
	if uerr != nil {
		writeError(w, uerr)
		return
	}
	if err := s.note(audit.KindManifest, m.PackID, "filed "+id+" as "+receipt.ID); err != nil {
		writeError(w, errs.Wrap(errs.CodeInternal, err,
			"manifest %s was filed but could not be recorded in the journal", id))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"manifest": updated,
		"receipt":  receipt,
		"attempts": attempts,
		"allowed":  s.submitter.Attempts(),
	})
}
