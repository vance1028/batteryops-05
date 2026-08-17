package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"batteryops/internal/domain"
	"batteryops/internal/service"
	"batteryops/internal/store"
)

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	st := store.New(store.Seed{
		Cabins: []domain.BatteryCabin{
			{ID: "c1", Name: "Cabin 1", StationID: "s1", AdjacentID: "c2", State: domain.CabinStateIdle},
			{ID: "c2", Name: "Cabin 2", StationID: "s1", AdjacentID: "c1", State: domain.CabinStateIdle},
		},
		Parts: []domain.SparePart{
			{SKU: "P1", Name: "Part 1", Stock: 5},
		},
	})
	svc := service.New(st, service.SystemClock{}, service.LoggingNotifier{}, service.Config{})
	srv := New(svc)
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

// doKeyed performs a single request carrying an Idempotency-Key header.
func doKeyed(t *testing.T, ts *httptest.Server, method, path, key string, body any) *http.Response {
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
	req.Header.Set("Idempotency-Key", key)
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

func TestHealth(t *testing.T) {
	_, ts := newTestServer(t)
	resp := do(t, ts, http.MethodGet, "/health", nil)
	assertStatus(t, resp, http.StatusOK)
	var body map[string]string
	decodeBody(t, resp, &body)
	if body["status"] != "ok" {
		t.Fatalf("status field = %q, want ok", body["status"])
	}
}

func TestCreateInspectionAndList(t *testing.T) {
	_, ts := newTestServer(t)

	resp := do(t, ts, http.MethodPost, "/api/inspections", map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	var task domain.InspectionTask
	decodeBody(t, resp, &task)
	if task.ID == "" || task.CabinID != "c1" {
		t.Fatalf("task = %+v", task)
	}

	resp = do(t, ts, http.MethodGet, "/api/inspections", nil)
	assertStatus(t, resp, http.StatusOK)
	var tasks []domain.InspectionTask
	decodeBody(t, resp, &tasks)
	if len(tasks) != 1 {
		t.Fatalf("len(tasks) = %d, want 1", len(tasks))
	}
}

func TestCreateInspectionNotFound(t *testing.T) {
	_, ts := newTestServer(t)
	resp := do(t, ts, http.MethodPost, "/api/inspections", map[string]string{"cabin_id": "nope"})
	assertStatus(t, resp, http.StatusNotFound)
}

func TestInspectionClaimStartReadingReportComplete(t *testing.T) {
	_, ts := newTestServer(t)

	// Create two tasks so reassignment has a target cabin.
	resp := do(t, ts, http.MethodPost, "/api/inspections", map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	_ = do(t, ts, http.MethodPost, "/api/inspections", map[string]string{"cabin_id": "c2"})

	// Inspector A claims c1; inspector B hitting c1 is reassigned to c2.
	resp = do(t, ts, http.MethodPost, "/api/inspections/claim", map[string]string{"cabin_id": "c1", "inspector_id": "A"})
	assertStatus(t, resp, http.StatusOK)
	var first domain.InspectionTask
	decodeBody(t, resp, &first)
	assertEqual(t, first.CabinID, "c1")

	resp = do(t, ts, http.MethodPost, "/api/inspections/claim", map[string]string{"cabin_id": "c1", "inspector_id": "B"})
	assertStatus(t, resp, http.StatusOK)
	var second domain.InspectionTask
	decodeBody(t, resp, &second)
	assertEqual(t, second.CabinID, "c2")

	// Start the first task and submit a normal reading.
	resp = do(t, ts, http.MethodPost, "/api/inspections/"+first.ID+"/start", nil)
	assertStatus(t, resp, http.StatusOK)

	resp = do(t, ts, http.MethodPost, "/api/inspections/"+first.ID+"/readings", map[string]any{"temperature": 30, "voltage": 52, "soc": 80})
	assertStatus(t, resp, http.StatusOK)

	// Complete the inspection.
	resp = do(t, ts, http.MethodPost, "/api/inspections/"+first.ID+"/complete", nil)
	assertStatus(t, resp, http.StatusOK)
}

func TestAbnormalReportCreatesWorkOrder(t *testing.T) {
	_, ts := newTestServer(t)

	task := createStartedTask(t, ts, "c1")

	resp := do(t, ts, http.MethodPost, "/api/inspections/"+task.ID+"/readings", map[string]any{"temperature": 50, "voltage": 50, "soc": 60})
	assertStatus(t, resp, http.StatusOK)

	resp = do(t, ts, http.MethodPost, "/api/inspections/"+task.ID+"/report", map[string]any{"description": "overheating", "black_start": false})
	assertStatus(t, resp, http.StatusCreated)
	var wo domain.WorkOrder
	decodeBody(t, resp, &wo)
	if wo.ID == "" {
		t.Fatalf("work order not created: %+v", wo)
	}
}

func TestGridOpDualConfirmation(t *testing.T) {
	_, ts := newTestServer(t)

	resp := do(t, ts, http.MethodPost, "/api/gridops", map[string]any{"type": "black_start", "cabin_id": "c1", "initiated_by": "d1"})
	assertStatus(t, resp, http.StatusCreated)
	var g domain.GridOperation
	decodeBody(t, resp, &g)

	// Execute before confirmation -> 400.
	resp = do(t, ts, http.MethodPost, "/api/gridops/"+g.ID+"/execute", nil)
	assertStatus(t, resp, http.StatusBadRequest)

	// Both confirmations then execute.
	resp = do(t, ts, http.MethodPost, "/api/gridops/"+g.ID+"/confirm", map[string]any{"role": "dispatch", "confirmer_id": "d1"})
	assertStatus(t, resp, http.StatusOK)
	resp = do(t, ts, http.MethodPost, "/api/gridops/"+g.ID+"/confirm", map[string]any{"role": "station", "confirmer_id": "s1"})
	assertStatus(t, resp, http.StatusOK)
	resp = do(t, ts, http.MethodPost, "/api/gridops/"+g.ID+"/execute", nil)
	assertStatus(t, resp, http.StatusOK)
}

func TestRequisitionInsufficientStock(t *testing.T) {
	_, ts := newTestServer(t)
	wo := createWorkOrderInProgress(t, ts, "c1")

	resp := do(t, ts, http.MethodPost, "/api/workorders/"+wo.ID+"/parts", map[string]any{"parts": []domain.PartUsage{{SKU: "P1", Qty: 99}}})
	assertStatus(t, resp, http.StatusUnprocessableEntity)
}

func TestIdempotencyCachesCreateResponse(t *testing.T) {
	srv, ts := newTestServer(t)

	// First request with an idempotency key creates the inspection.
	resp := doKeyed(t, ts, http.MethodPost, "/api/inspections", "k-1", map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	var first domain.InspectionTask
	decodeBody(t, resp, &first)

	// A second request with the same key replays the cached response: same ID.
	resp2 := doKeyed(t, ts, http.MethodPost, "/api/inspections", "k-1", map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp2, http.StatusCreated)
	var second domain.InspectionTask
	decodeBody(t, resp2, &second)
	assertEqual(t, second.ID, first.ID)

	// Only one task was actually created server-side.
	if got, want := len(srv.svc.ListTasks()), 1; got != want {
		t.Fatalf("server tasks = %d, want %d", got, want)
	}
}

func TestRestockUpdatesParts(t *testing.T) {
	_, ts := newTestServer(t)
	resp := do(t, ts, http.MethodPost, "/api/parts/P1/restock", map[string]any{"qty": 10})
	assertStatus(t, resp, http.StatusOK)
	var parts []domain.SparePart
	decodeBody(t, resp, &parts)
	if parts[0].Stock != 15 {
		t.Fatalf("stock = %d, want 15", parts[0].Stock)
	}
}

// createStartedTask drives an inspection to the in-progress state and returns it.
func createStartedTask(t *testing.T, ts *httptest.Server, cabinID string) domain.InspectionTask {
	t.Helper()
	resp := do(t, ts, http.MethodPost, "/api/inspections", map[string]string{"cabin_id": cabinID})
	assertStatus(t, resp, http.StatusCreated)
	var task domain.InspectionTask
	decodeBody(t, resp, &task)

	resp = do(t, ts, http.MethodPost, "/api/inspections/claim", map[string]string{"cabin_id": cabinID, "inspector_id": "insp-1"})
	assertStatus(t, resp, http.StatusOK)
	decodeBody(t, resp, &task)

	resp = do(t, ts, http.MethodPost, "/api/inspections/"+task.ID+"/start", nil)
	assertStatus(t, resp, http.StatusOK)
	decodeBody(t, resp, &task)
	return task
}

// createWorkOrderInProgress drives a work order to the in-progress state.
func createWorkOrderInProgress(t *testing.T, ts *httptest.Server, cabinID string) domain.WorkOrder {
	t.Helper()
	task := createStartedTask(t, ts, cabinID)
	resp := do(t, ts, http.MethodPost, "/api/inspections/"+task.ID+"/readings", map[string]any{"temperature": 50, "voltage": 50, "soc": 60})
	assertStatus(t, resp, http.StatusOK)
	resp = do(t, ts, http.MethodPost, "/api/inspections/"+task.ID+"/report", map[string]any{"description": "overheating", "black_start": false})
	assertStatus(t, resp, http.StatusCreated)
	var wo domain.WorkOrder
	decodeBody(t, resp, &wo)

	resp = do(t, ts, http.MethodPost, "/api/workorders/"+wo.ID+"/dispatch", map[string]string{"leader_id": "leader-1"})
	assertStatus(t, resp, http.StatusOK)
	resp = do(t, ts, http.MethodPost, "/api/workorders/"+wo.ID+"/accept", map[string]string{"leader_id": "leader-1"})
	assertStatus(t, resp, http.StatusOK)
	resp = do(t, ts, http.MethodPost, "/api/workorders/"+wo.ID+"/assign", map[string]string{"engineer_id": "eng-1"})
	assertStatus(t, resp, http.StatusOK)
	decodeBody(t, resp, &wo)
	return wo
}

func assertEqual[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}
