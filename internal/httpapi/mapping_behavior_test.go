package httpapi

import (
	"net/http"
	"testing"

	"batteryops/internal/domain"
)

// The status a client is told comes from asking the failure, in this package's own
// order, which reason it is. That order is only meaningful if a failure carries one
// reason: a failure that counts as several is answered by whichever of them this
// switch happens to test first, so the client's status stops following the request
// and starts following the order of the cases below.

func TestMappingAnUnknownPartNumberIsABadRequest(t *testing.T) {
	_, ts := newTestServer(t)
	wo := createWorkOrderInProgress(t, ts, "c1")

	// The first line names a part that does not exist; the second asks for more
	// than there is. The first problem is the badly formed one.
	resp := do(t, ts, http.MethodPost, "/api/workorders/"+wo.ID+"/parts", map[string]any{
		"parts": []domain.PartUsage{{SKU: "NOPE", Qty: 1}, {SKU: "P1", Qty: 99}},
	})
	assertStatus(t, resp, http.StatusBadRequest)
	var body errorResponse
	decodeBody(t, resp, &body)
	if body.Error == "" {
		t.Fatalf("the refusal came back with an empty body")
	}
}

func TestMappingAShortfallIsUnprocessable(t *testing.T) {
	_, ts := newTestServer(t)
	wo := createWorkOrderInProgress(t, ts, "c1")

	// Reversed: now the shortfall comes first, so that is the reason.
	resp := do(t, ts, http.MethodPost, "/api/workorders/"+wo.ID+"/parts", map[string]any{
		"parts": []domain.PartUsage{{SKU: "P1", Qty: 99}, {SKU: "NOPE", Qty: 1}},
	})
	assertStatus(t, resp, http.StatusUnprocessableEntity)
}

// The order of the lines has to be what decides, and nothing else.
func TestMappingFollowsTheOrderOfTheLines(t *testing.T) {
	cases := []struct {
		what  string
		parts []domain.PartUsage
		want  int
	}{
		{"unknown first", []domain.PartUsage{{SKU: "NOPE", Qty: 1}, {SKU: "P1", Qty: 99}}, http.StatusBadRequest},
		{"shortfall first", []domain.PartUsage{{SKU: "P1", Qty: 99}, {SKU: "NOPE", Qty: 1}}, http.StatusUnprocessableEntity},
		{"unknown only", []domain.PartUsage{{SKU: "NOPE", Qty: 1}}, http.StatusBadRequest},
		{"shortfall only", []domain.PartUsage{{SKU: "P1", Qty: 99}}, http.StatusUnprocessableEntity},
		{"a good line then an unknown one", []domain.PartUsage{{SKU: "P1", Qty: 1}, {SKU: "NOPE", Qty: 1}}, http.StatusBadRequest},
	}
	for _, one := range cases {
		_, ts := newTestServer(t)
		wo := createWorkOrderInProgress(t, ts, "c1")
		resp := do(t, ts, http.MethodPost, "/api/workorders/"+wo.ID+"/parts",
			map[string]any{"parts": one.parts})
		if resp.StatusCode != one.want {
			t.Fatalf("%s: status = %d, want %d", one.what, resp.StatusCode, one.want)
		}
		resp.Body.Close()
	}
}

// A refused requisition must leave the ledger exactly as it was, whichever way it
// was refused. This one passes either way and is the control.
func TestMappingARefusedRequisitionDeductsNothing(t *testing.T) {
	_, ts := newTestServer(t)
	wo := createWorkOrderInProgress(t, ts, "c1")

	resp := do(t, ts, http.MethodPost, "/api/workorders/"+wo.ID+"/parts", map[string]any{
		"parts": []domain.PartUsage{{SKU: "NOPE", Qty: 1}, {SKU: "P1", Qty: 99}},
	})
	resp.Body.Close()

	resp = do(t, ts, http.MethodGet, "/api/parts", nil)
	assertStatus(t, resp, http.StatusOK)
	var parts []domain.SparePart
	decodeBody(t, resp, &parts)
	for _, p := range parts {
		if p.SKU == "P1" && p.Stock != 5 {
			t.Fatalf("stock = %d, want 5", p.Stock)
		}
	}
}
