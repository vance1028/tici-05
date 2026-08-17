package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"tici/internal/intake"
	"tici/internal/seed"
	"tici/internal/store"
	"tici/internal/submit"
)

func newTestServer(t *testing.T, queueCap int) (*Server, *httptest.Server) {
	t.Helper()
	st := store.New(seed.Data())
	queue := intake.NewQueue(queueCap)
	sub := submit.New(seed.NewRegistry(), 3, time.Second, 5*time.Millisecond)
	srv := New(st, queue, sub, nil)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return srv, ts
}

func do(t *testing.T, ts *httptest.Server, method, path string, body any) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, ts.URL+path, r)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	return resp
}

func decodeBody(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode body: %v", err)
	}
}

func assertStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("status = %d, want %d", resp.StatusCode, want)
	}
}

func TestHealthz(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodGet, "/healthz", nil)
	assertStatus(t, resp, http.StatusOK)
	var body map[string]any
	decodeBody(t, resp, &body)
	if body["status"] != "ok" {
		t.Fatalf("status field = %v", body["status"])
	}
	if body["journal"] != false {
		t.Fatalf("journal field = %v, want false", body["journal"])
	}
}

func TestCodesMapOntoStatuses(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodGet, "/api/codes", nil)
	assertStatus(t, resp, http.StatusOK)
	var rows []struct {
		Code   string `json:"code"`
		Status int    `json:"status"`
	}
	decodeBody(t, resp, &rows)
	want := map[string]int{
		"NOT_FOUND": 404, "BAD_REQUEST": 400, "CONFLICT": 409,
		"UNPROCESSABLE": 422, "UNAVAILABLE": 503, "INTERNAL": 500,
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %d, want %d", len(rows), len(want))
	}
	for _, r := range rows {
		if want[r.Code] != r.Status {
			t.Fatalf("%s maps to %d, want %d", r.Code, r.Status, want[r.Code])
		}
	}
}

func TestPacksBoard(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodGet, "/api/packs", nil)
	assertStatus(t, resp, http.StatusOK)
	var rows []struct {
		ID          string `json:"id"`
		Cells       int    `json:"cells"`
		MeasuredMAh int64  `json:"measured_mah"`
		Handovers   int    `json:"handovers"`
	}
	decodeBody(t, resp, &rows)
	if len(rows) != 7 {
		t.Fatalf("packs = %d, want 7", len(rows))
	}
	for _, r := range rows {
		if r.Cells != seed.CellsPerPack {
			t.Fatalf("%s lists %d cells", r.ID, r.Cells)
		}
		if r.MeasuredMAh <= 0 || r.Handovers < 1 {
			t.Fatalf("%s = %+v", r.ID, r)
		}
	}
}

func TestGradeOfTheDatasetsOwnPacks(t *testing.T) {
	_, ts := newTestServer(t, 8)
	for _, one := range []struct {
		id   string
		want string
	}{
		{seed.PackVehicle, "vehicle"},
		{seed.PackStorage, "storage"},
		{seed.PackWideSpread, "low_power"},
		{seed.PackMaterial, "material"},
		{seed.PackScrap, "scrap"},
		{seed.PackHighCycles, "storage"},
		{seed.PackLowPower, "low_power"},
	} {
		resp := do(t, ts, http.MethodGet, "/api/packs/"+one.id+"/grade", nil)
		assertStatus(t, resp, http.StatusOK)
		var body struct {
			Verdict struct {
				Grade     string `json:"grade"`
				SOHPer10k int64  `json:"soh_per_10k"`
				Band      struct {
					Floor int64 `json:"floor_per_10k"`
					Ceil  int64 `json:"ceil_per_10k"`
				} `json:"band"`
			} `json:"verdict"`
		}
		decodeBody(t, resp, &body)
		if body.Verdict.Grade != one.want {
			t.Fatalf("%s: grade = %q, want %q", one.id, body.Verdict.Grade, one.want)
		}
		soh := body.Verdict.SOHPer10k
		if soh < body.Verdict.Band.Floor || soh >= body.Verdict.Band.Ceil {
			t.Fatalf("%s: a reading of %d came back in the band [%d, %d)",
				one.id, soh, body.Verdict.Band.Floor, body.Verdict.Band.Ceil)
		}
	}
}

func TestPackNotFound(t *testing.T) {
	_, ts := newTestServer(t, 8)
	for _, path := range []string{
		"/api/packs/nope",
		"/api/packs/nope/grade",
		"/api/packs/nope/custody",
		"/api/packs/nope/passport",
		"/api/packs/nope/consistency",
		"/api/manifests/nope",
	} {
		resp := do(t, ts, http.MethodGet, path, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", path, resp.StatusCode)
		}
		resp.Body.Close()
	}
}

func TestPassportChecksOut(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodGet, "/api/packs/"+seed.PackVehicle+"/passport", nil)
	assertStatus(t, resp, http.StatusOK)
	var body struct {
		Chain []struct {
			Seq     int    `json:"seq"`
			Payload []byte `json:"payload"`
			Digest  string `json:"digest"`
			Prev    string `json:"prev"`
		} `json:"chain"`
		Head     string `json:"head"`
		Verified bool   `json:"verified"`
		Error    string `json:"error"`
	}
	decodeBody(t, resp, &body)
	if !body.Verified {
		t.Fatalf("the passport does not check out: %s", body.Error)
	}
	if len(body.Chain) != 2 {
		t.Fatalf("the chain has %d records, want 2", len(body.Chain))
	}
	if body.Head != body.Chain[1].Digest {
		t.Fatalf("head = %s, want %s", body.Head, body.Chain[1].Digest)
	}
	// Each record has to describe its own handover.
	for i, one := range body.Chain {
		if !bytes.Contains(one.Payload, []byte("|seq="+strconv.Itoa(i+1)+"|")) {
			t.Fatalf("record %d does not describe handover %d: %q", one.Seq, i+1, one.Payload)
		}
	}
}

func TestPassportsOfDifferentPacksAreDifferent(t *testing.T) {
	_, ts := newTestServer(t, 8)
	heads := map[string]string{}
	for _, id := range []string{seed.PackVehicle, seed.PackStorage, seed.PackMaterial} {
		resp := do(t, ts, http.MethodGet, "/api/packs/"+id+"/passport", nil)
		assertStatus(t, resp, http.StatusOK)
		var body struct {
			Head     string `json:"head"`
			Verified bool   `json:"verified"`
		}
		decodeBody(t, resp, &body)
		if !body.Verified {
			t.Fatalf("%s: the passport does not check out", id)
		}
		for other, head := range heads {
			if head == body.Head {
				t.Fatalf("%s and %s have the same passport head", id, other)
			}
		}
		heads[id] = body.Head
	}
}

func TestReadingsThenAnalysis(t *testing.T) {
	_, ts := newTestServer(t, 8)
	batch := map[string]any{"readings": []map[string]any{
		{"cell_id": "c1", "capacity_mah": 4180, "resistance_uohm": 1282, "bench": "bench-1"},
		{"cell_id": "c2", "capacity_mah": 4190, "resistance_uohm": 1281, "bench": "bench-1"},
		{"cell_id": "c3", "capacity_mah": 4200, "resistance_uohm": 1280, "bench": "bench-1"},
	}}
	resp := do(t, ts, http.MethodPost, "/api/packs/"+seed.PackVehicle+"/readings", batch)
	assertStatus(t, resp, http.StatusAccepted)
	var taken struct {
		Offered  int `json:"offered"`
		Accepted int `json:"accepted"`
		Queued   int `json:"queued"`
	}
	decodeBody(t, resp, &taken)
	if taken.Accepted != 3 || taken.Offered != 3 || taken.Queued != 3 {
		t.Fatalf("batch = %+v", taken)
	}

	resp = do(t, ts, http.MethodPost, "/api/packs/"+seed.PackVehicle+"/analysis", nil)
	assertStatus(t, resp, http.StatusOK)
	var analysed struct {
		Drained int `json:"drained"`
		Report  struct {
			CellCount  int   `json:"cell_count"`
			SpreadMAh  int64 `json:"spread_mah"`
			Consistent bool  `json:"consistent"`
		} `json:"report"`
	}
	decodeBody(t, resp, &analysed)
	if analysed.Drained != 3 {
		t.Fatalf("drained %d readings, want 3", analysed.Drained)
	}
	if analysed.Report.CellCount != taken.Accepted {
		t.Fatalf("the report covers %d cells but %d readings were taken",
			analysed.Report.CellCount, taken.Accepted)
	}
	if analysed.Report.SpreadMAh != 20 || !analysed.Report.Consistent {
		t.Fatalf("report = %+v", analysed.Report)
	}

	resp = do(t, ts, http.MethodGet, "/api/packs/"+seed.PackVehicle+"/consistency", nil)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
}

func TestABatchLargerThanTheQueueIsRefusedRatherThanTrimmed(t *testing.T) {
	_, ts := newTestServer(t, 4)
	made := make([]map[string]any, 0, 6)
	for i := 0; i < 6; i++ {
		made = append(made, map[string]any{
			"cell_id": "c" + strconv.Itoa(i), "capacity_mah": 4180 + i,
			"resistance_uohm": 1280, "bench": "bench-1",
		})
	}
	resp := do(t, ts, http.MethodPost, "/api/packs/"+seed.PackVehicle+"/readings",
		map[string]any{"readings": made})
	assertStatus(t, resp, http.StatusServiceUnavailable)
	var body struct {
		Offered  int    `json:"offered"`
		Accepted int    `json:"accepted"`
		Queued   int    `json:"queued"`
		Code     string `json:"code"`
	}
	decodeBody(t, resp, &body)
	if body.Offered != 6 {
		t.Fatalf("offered = %d, want 6", body.Offered)
	}
	if body.Accepted != 4 {
		t.Fatalf("accepted = %d, want 4 (the queue holds four)", body.Accepted)
	}
	if body.Queued != 4 {
		t.Fatalf("queued = %d, want 4", body.Queued)
	}
	if body.Code != "UNAVAILABLE" {
		t.Fatalf("code = %q, want UNAVAILABLE", body.Code)
	}

	// And the report covers exactly what was accepted, not what was offered.
	resp = do(t, ts, http.MethodPost, "/api/packs/"+seed.PackVehicle+"/analysis", nil)
	assertStatus(t, resp, http.StatusOK)
	var analysed struct {
		Report struct {
			CellCount int `json:"cell_count"`
		} `json:"report"`
	}
	decodeBody(t, resp, &analysed)
	if analysed.Report.CellCount != body.Accepted {
		t.Fatalf("the report covers %d cells but %d readings were accepted",
			analysed.Report.CellCount, body.Accepted)
	}
}

func TestReadingsRefusesAnEmptyBatch(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodPost, "/api/packs/"+seed.PackVehicle+"/readings",
		map[string]any{"readings": []map[string]any{}})
	assertStatus(t, resp, http.StatusBadRequest)
	resp.Body.Close()

	resp = do(t, ts, http.MethodPost, "/api/packs/"+seed.PackVehicle+"/readings",
		map[string]any{"readings": []map[string]any{{"capacity_mah": 4180}}})
	assertStatus(t, resp, http.StatusBadRequest)
	resp.Body.Close()
}

func TestConsistencyBeforeAnyAnalysis(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodGet, "/api/packs/"+seed.PackStorage+"/consistency", nil)
	assertStatus(t, resp, http.StatusNotFound)
	resp.Body.Close()
}

func TestTransferRecordsAHandover(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodPost, "/api/packs/"+seed.PackWideSpread+"/transfer",
		map[string]any{"to_id": seed.PartyRepurposer, "purpose": "second-life", "day": 20})
	assertStatus(t, resp, http.StatusCreated)
	var body struct {
		Event struct {
			Seq   int    `json:"seq"`
			ToID  string `json:"to_id"`
			MassG int64  `json:"mass_g"`
		} `json:"event"`
		Handovers int `json:"handovers"`
	}
	decodeBody(t, resp, &body)
	if body.Event.Seq != 2 || body.Handovers != 2 {
		t.Fatalf("event = %+v, handovers = %d", body.Event, body.Handovers)
	}
	if body.Event.ToID != seed.PartyRepurposer {
		t.Fatalf("the handover went to %q", body.Event.ToID)
	}

	// The passport grows with it and still checks out.
	resp = do(t, ts, http.MethodGet, "/api/packs/"+seed.PackWideSpread+"/passport", nil)
	assertStatus(t, resp, http.StatusOK)
	var passport struct {
		Chain    []json.RawMessage `json:"chain"`
		Verified bool              `json:"verified"`
	}
	decodeBody(t, resp, &passport)
	if len(passport.Chain) != 2 || !passport.Verified {
		t.Fatalf("passport has %d records, verified = %v", len(passport.Chain), passport.Verified)
	}
}

func TestTransferRefusesWhatItMayNotRecord(t *testing.T) {
	_, ts := newTestServer(t, 8)
	cases := []struct {
		what string
		pack string
		body map[string]any
		want int
	}{
		{"unknown pack", "nope",
			map[string]any{"to_id": seed.PartyRepurposer, "day": 20}, 404},
		{"unknown party", seed.PackWideSpread,
			map[string]any{"to_id": "pty-nope", "day": 20}, 404},
		{"already the holder", seed.PackWideSpread,
			map[string]any{"to_id": seed.PartyGrader, "day": 20}, 409},
		{"day zero", seed.PackWideSpread,
			map[string]any{"to_id": seed.PartyRepurposer, "day": 0}, 400},
		{"a party off the accepted list", seed.PackWideSpread,
			map[string]any{"to_id": seed.PartyGrey, "day": 20}, 422},
	}
	for _, one := range cases {
		resp := do(t, ts, http.MethodPost, "/api/packs/"+one.pack+"/transfer", one.body)
		if resp.StatusCode != one.want {
			t.Fatalf("%s: status = %d, want %d", one.what, resp.StatusCode, one.want)
		}
		resp.Body.Close()
	}
}

func TestSubmitManifestSucceedsOnARetry(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodPost, "/api/manifests/"+seed.ManifestMaterial+"/submit", nil)
	assertStatus(t, resp, http.StatusOK)
	var body struct {
		Manifest struct {
			State     string `json:"state"`
			ReceiptID string `json:"receipt_id"`
			Attempts  int    `json:"attempts"`
		} `json:"manifest"`
		Receipt struct {
			ID      string `json:"id"`
			Attempt int    `json:"attempt"`
		} `json:"receipt"`
		Attempts int `json:"attempts"`
		Allowed  int `json:"allowed"`
	}
	decodeBody(t, resp, &body)
	if body.Manifest.State != "submitted" {
		t.Fatalf("the manifest is %q", body.Manifest.State)
	}
	if body.Attempts != 2 {
		t.Fatalf("it took %d attempts, want 2: the regulator turns the first one away",
			body.Attempts)
	}
	if body.Allowed != 3 {
		t.Fatalf("allowed = %d, want 3", body.Allowed)
	}
	if body.Receipt.ID != "rcpt-"+seed.ManifestMaterial || body.Receipt.Attempt != 2 {
		t.Fatalf("receipt = %+v", body.Receipt)
	}
	if body.Manifest.ReceiptID != body.Receipt.ID {
		t.Fatalf("the manifest carries receipt %q", body.Manifest.ReceiptID)
	}
}

func TestSubmitManifestThatIsAlreadyOnFile(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodPost, "/api/manifests/"+seed.ManifestFiled+"/submit", nil)
	assertStatus(t, resp, http.StatusConflict)
	resp.Body.Close()
}

func TestSubmitManifestTwiceIsRefusedTheSecondTime(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodPost, "/api/manifests/"+seed.ManifestScrap+"/submit", nil)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	resp = do(t, ts, http.MethodPost, "/api/manifests/"+seed.ManifestScrap+"/submit", nil)
	assertStatus(t, resp, http.StatusConflict)
	resp.Body.Close()
}

func TestCarbonAddsUp(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodGet, "/api/carbon", nil)
	assertStatus(t, resp, http.StatusOK)
	var body struct {
		Packs []struct {
			PackID   string `json:"pack_id"`
			Reusable bool   `json:"reusable"`
			MassG    int64  `json:"mass_g"`
			AvoidedG int64  `json:"avoided_co2e_g"`
		} `json:"packs"`
		Total int64 `json:"total_avoided_co2e_g"`
	}
	decodeBody(t, resp, &body)
	if len(body.Packs) != 7 {
		t.Fatalf("packs = %d, want 7", len(body.Packs))
	}
	var total int64
	for _, p := range body.Packs {
		perKg := int64(2300)
		if p.Reusable {
			perKg = 6100
		}
		want := p.MassG * perKg / 1000
		if p.AvoidedG != want {
			t.Fatalf("%s avoids %d g, want %d", p.PackID, p.AvoidedG, want)
		}
		total += p.AvoidedG
	}
	if body.Total != total {
		t.Fatalf("total = %d, want %d", body.Total, total)
	}
}

func TestBandsBoard(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodGet, "/api/bands", nil)
	assertStatus(t, resp, http.StatusOK)
	var rows []struct {
		Floor int64  `json:"floor_per_10k"`
		Ceil  int64  `json:"ceil_per_10k"`
		Grade string `json:"grade"`
	}
	decodeBody(t, resp, &rows)
	if len(rows) != 5 {
		t.Fatalf("bands = %d, want 5", len(rows))
	}
	for i := range rows {
		if i > 0 && rows[i].Floor != rows[i-1].Ceil {
			t.Fatalf("band %d starts at %d but band %d stops at %d",
				i, rows[i].Floor, i-1, rows[i-1].Ceil)
		}
	}
}

func TestPartiesBoard(t *testing.T) {
	_, ts := newTestServer(t, 8)
	resp := do(t, ts, http.MethodGet, "/api/parties", nil)
	assertStatus(t, resp, http.StatusOK)
	var rows []struct {
		ID          string `json:"id"`
		Whitelisted bool   `json:"whitelisted"`
	}
	decodeBody(t, resp, &rows)
	if len(rows) != 5 {
		t.Fatalf("parties = %d, want 5", len(rows))
	}
	off := 0
	for _, r := range rows {
		if !r.Whitelisted {
			off++
		}
	}
	if off != 1 {
		t.Fatalf("%d parties are off the accepted list, want 1", off)
	}
}
