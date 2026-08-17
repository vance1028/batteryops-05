package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"batteryops/internal/domain"
)

// An Idempotency-Key means "this is a retry of that one request". It therefore
// only identifies a request together with what was being requested: the same key
// on a different method or a different path is a different operation, and the
// cache has to be keyed on all three. A cache keyed on the header alone replays
// one endpoint's response for another endpoint's request.
//
// The wrapper also has to hand the handler somewhere to write. Every response it
// records goes through a recorder, so a recorder that is not actually there takes
// the request down with it - which is why these tests check the plain and the
// keyed request separately: the plain one never needs a recorder at all.

func TestIdemScopeKeepsEndpointsApart(t *testing.T) {
	srv, ts := newTestServer(t)

	// The same key, deliberately reused across two different endpoints.
	const key = "shared-key"

	resp := doKeyed(t, ts, http.MethodPost, "/api/inspections", key, map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	var task domain.InspectionTask
	decodeBody(t, resp, &task)
	if task.ID == "" || task.CabinID != "c1" {
		t.Fatalf("inspection = %+v", task)
	}

	// A grid operation is not a retry of that inspection, so it must be carried
	// out and answered on its own terms.
	resp = doKeyed(t, ts, http.MethodPost, "/api/gridops", key,
		map[string]any{"type": "black_start", "cabin_id": "c1", "initiated_by": "d1"})
	assertStatus(t, resp, http.StatusCreated)
	var op domain.GridOperation
	decodeBody(t, resp, &op)
	if op.ID == "" {
		t.Fatalf("no grid operation created; body replayed from another endpoint: %+v", op)
	}
	assertEqual(t, op.CabinID, "c1")
	assertEqual(t, op.State, domain.GridOpInitiated)

	// Server-side both operations must exist.
	if got := len(srv.svc.ListGridOps()); got != 1 {
		t.Fatalf("grid operations = %d, want 1", got)
	}
	if got := len(srv.svc.ListTasks()); got != 1 {
		t.Fatalf("inspections = %d, want 1", got)
	}
}

// Same method, same shape of endpoint, one key - and two different paths, because
// the two reports are about two different tasks. Only the path tells them apart.
func TestIdemScopeKeepsDifferentPathsApart(t *testing.T) {
	srv, ts := newTestServer(t)
	const key = "report-key"

	first := reportedWorkOrder(t, ts, "c1", key)
	second := reportedWorkOrder(t, ts, "c2", key)

	if second.ID == first.ID {
		t.Fatalf("the second report replayed the first: both came back as %s", first.ID)
	}
	if second.CabinID != "c2" {
		t.Fatalf("the second report is about cabin %s, want c2 (replayed from %s)",
			second.CabinID, first.CabinID)
	}
	if got := len(srv.svc.ListWorkOrders()); got != 2 {
		t.Fatalf("work orders = %d, want 2", got)
	}
}

// reportedWorkOrder drives one cabin to an abnormal report carrying key, and
// returns the work order the report answered with.
func reportedWorkOrder(t *testing.T, ts *httptest.Server, cabinID, key string) domain.WorkOrder {
	t.Helper()
	task := createStartedTask(t, ts, cabinID)
	resp := do(t, ts, http.MethodPost, "/api/inspections/"+task.ID+"/readings",
		map[string]any{"temperature": 50, "voltage": 50, "soc": 60})
	assertStatus(t, resp, http.StatusOK)
	resp = doKeyed(t, ts, http.MethodPost, "/api/inspections/"+task.ID+"/report", key,
		map[string]any{"description": "overheating", "black_start": false})
	assertStatus(t, resp, http.StatusCreated)
	var wo domain.WorkOrder
	decodeBody(t, resp, &wo)
	return wo
}

// A retry really is the same method, the same path and the same key, and that one
// must replay. This is the control: it passes whether or not the key is scoped.
func TestIdemScopeStillReplaysAGenuineRetry(t *testing.T) {
	srv, ts := newTestServer(t)
	const key = "same-key"

	resp := doKeyed(t, ts, http.MethodPost, "/api/inspections", key, map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	var first domain.InspectionTask
	decodeBody(t, resp, &first)

	resp = doKeyed(t, ts, http.MethodPost, "/api/inspections", key, map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	var replayed domain.InspectionTask
	decodeBody(t, resp, &replayed)
	assertEqual(t, replayed.ID, first.ID)
	if got := len(srv.svc.ListTasks()); got != 1 {
		t.Fatalf("inspections after a genuine retry = %d, want 1", got)
	}
}

// A request with no key at all never goes near the cache, and must behave exactly
// as it does without the wrapper. This is the control for the recorder half.
func TestIdemRecorderIsNotNeededWithoutAKey(t *testing.T) {
	srv, ts := newTestServer(t)
	resp := do(t, ts, http.MethodPost, "/api/inspections", map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	var task domain.InspectionTask
	decodeBody(t, resp, &task)
	if task.ID == "" {
		t.Fatalf("inspection = %+v", task)
	}
	if got := len(srv.svc.ListTasks()); got != 1 {
		t.Fatalf("inspections = %d, want 1", got)
	}
}

func TestIdemRecorderRecordsTheFirstKeyedRequest(t *testing.T) {
	srv, ts := newTestServer(t)

	// Every endpoint that takes a key has to survive carrying one.
	resp := doKeyed(t, ts, http.MethodPost, "/api/inspections", "k-a", map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	var task domain.InspectionTask
	decodeBody(t, resp, &task)
	if task.ID == "" {
		t.Fatalf("keyed inspection = %+v", task)
	}

	resp = doKeyed(t, ts, http.MethodPost, "/api/gridops", "k-b",
		map[string]any{"type": "off_grid", "cabin_id": "c2", "initiated_by": "d2"})
	assertStatus(t, resp, http.StatusCreated)
	var op domain.GridOperation
	decodeBody(t, resp, &op)
	if op.ID == "" {
		t.Fatalf("keyed grid operation = %+v", op)
	}

	if got := len(srv.svc.ListTasks()); got != 1 {
		t.Fatalf("inspections = %d, want 1", got)
	}
	if got := len(srv.svc.ListGridOps()); got != 1 {
		t.Fatalf("grid operations = %d, want 1", got)
	}
}

func TestIdemRecorderCarriesTheStatusAndTheBodyBack(t *testing.T) {
	_, ts := newTestServer(t)

	// A keyed request that fails must report its own failure, not a blank
	// response: the recorder has to carry the status and the body out.
	resp := doKeyed(t, ts, http.MethodPost, "/api/inspections", "k-missing", map[string]string{"cabin_id": "nope"})
	assertStatus(t, resp, http.StatusNotFound)
	var body errorResponse
	decodeBody(t, resp, &body)
	if body.Error == "" {
		t.Fatalf("a keyed failure came back with an empty body")
	}

	// And the retry replays exactly that.
	resp = doKeyed(t, ts, http.MethodPost, "/api/inspections", "k-missing", map[string]string{"cabin_id": "nope"})
	assertStatus(t, resp, http.StatusNotFound)
	var again errorResponse
	decodeBody(t, resp, &again)
	assertEqual(t, again.Error, body.Error)
}

func TestIdemRecorderSetsTheContentTypeItRecorded(t *testing.T) {
	_, ts := newTestServer(t)
	resp := doKeyed(t, ts, http.MethodPost, "/api/inspections", "k-hdr", map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	defer resp.Body.Close()
	if got := resp.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}

	resp = doKeyed(t, ts, http.MethodPost, "/api/inspections", "k-hdr", map[string]string{"cabin_id": "c1"})
	assertStatus(t, resp, http.StatusCreated)
	defer resp.Body.Close()
	if got := resp.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("replayed Content-Type = %q, want application/json", got)
	}
}
