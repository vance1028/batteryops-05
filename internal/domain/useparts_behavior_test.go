package domain

import "testing"

// A repair can draw parts more than once, and the ledger deducts every draw. The
// order's own list of consumed parts is therefore an accumulating record: each
// requisition adds its lines to what is already there. Replacing the list instead
// of adding to it leaves the order claiming less than the ledger actually gave
// out, and additionally hands the order a slice the caller still owns.

func TestUsePartsAccumulatesAcrossRequisitions(t *testing.T) {
	w := &WorkOrder{ID: "wo-1", State: WorkOrderInProgress}

	w.UseParts([]PartUsage{{SKU: "A", Qty: 1}})
	if got := len(w.PartsUsed); got != 1 {
		t.Fatalf("after the first requisition parts_used = %d, want 1", got)
	}

	w.UseParts([]PartUsage{{SKU: "B", Qty: 2}})
	if got := len(w.PartsUsed); got != 2 {
		t.Fatalf("after the second requisition parts_used = %d, want 2 (%v)", got, w.PartsUsed)
	}

	w.UseParts([]PartUsage{{SKU: "C", Qty: 3}, {SKU: "D", Qty: 4}})
	if got := len(w.PartsUsed); got != 4 {
		t.Fatalf("after the third requisition parts_used = %d, want 4 (%v)", got, w.PartsUsed)
	}

	want := []PartUsage{{SKU: "A", Qty: 1}, {SKU: "B", Qty: 2}, {SKU: "C", Qty: 3}, {SKU: "D", Qty: 4}}
	for i := range want {
		if w.PartsUsed[i] != want[i] {
			t.Fatalf("parts_used[%d] = %+v, want %+v (whole list %v)", i, w.PartsUsed[i], want[i], w.PartsUsed)
		}
	}
}

// What the order recorded has to add up to what the ledger handed out.
func TestUsePartsMatchesWhatTheLedgerDeducted(t *testing.T) {
	ledger := NewInventoryLedger([]SparePart{{SKU: "A", Name: "A", Stock: 10}, {SKU: "B", Name: "B", Stock: 10}})
	w := &WorkOrder{ID: "wo-1", State: WorkOrderInProgress}

	draws := [][]PartUsage{
		{{SKU: "A", Qty: 2}},
		{{SKU: "B", Qty: 3}},
		{{SKU: "A", Qty: 1}, {SKU: "B", Qty: 1}},
	}
	for i, draw := range draws {
		if err := ledger.Reserve(draw); err != nil {
			t.Fatalf("draw %d: unexpected error %v", i+1, err)
		}
		w.UseParts(draw)
	}

	recorded := map[string]int{}
	for _, u := range w.PartsUsed {
		recorded[u.SKU] += u.Qty
	}
	deducted := map[string]int{"A": 10 - mustStock(t, ledger, "A"), "B": 10 - mustStock(t, ledger, "B")}
	for sku, qty := range deducted {
		if recorded[sku] != qty {
			t.Fatalf("order recorded %d of %s but the ledger gave out %d (parts_used %v)",
				recorded[sku], sku, qty, w.PartsUsed)
		}
	}
}

func mustStock(t *testing.T, l *InventoryLedger, sku string) int {
	t.Helper()
	p, ok := l.Get(sku)
	if !ok {
		t.Fatalf("no such sku %q", sku)
	}
	return p.Stock
}

// The order must not keep hold of the caller's slice: whoever handed the lines in
// is free to reuse that memory afterwards.
func TestUsePartsDoesNotKeepTheCallersSlice(t *testing.T) {
	w := &WorkOrder{ID: "wo-1", State: WorkOrderInProgress}
	lines := []PartUsage{{SKU: "A", Qty: 1}, {SKU: "B", Qty: 2}}
	w.UseParts(lines)

	// The caller reuses its own buffer, as it is entitled to.
	lines[0] = PartUsage{SKU: "REUSED", Qty: 99}
	lines[1] = PartUsage{SKU: "REUSED", Qty: 99}

	for i, u := range w.PartsUsed {
		if u.SKU == "REUSED" {
			t.Fatalf("parts_used[%d] followed the caller's slice: %+v (whole list %v)", i, u, w.PartsUsed)
		}
	}
}

// A single requisition is the case where replacing and adding agree, so this one
// passes either way. It is the control.
func TestUsePartsOnASingleRequisitionIsTheControl(t *testing.T) {
	w := &WorkOrder{ID: "wo-1", State: WorkOrderInProgress}
	w.UseParts([]PartUsage{{SKU: "A", Qty: 1}})
	if got := len(w.PartsUsed); got != 1 {
		t.Fatalf("parts_used = %d, want 1", got)
	}
	if w.PartsUsed[0] != (PartUsage{SKU: "A", Qty: 1}) {
		t.Fatalf("parts_used[0] = %+v", w.PartsUsed[0])
	}
	if w.Version == 0 {
		t.Fatalf("recording parts must bump the version")
	}
}

// Drawing nothing is a no-op and must not throw away what is already recorded.
func TestUsePartsWithNoLinesKeepsWhatIsThere(t *testing.T) {
	w := &WorkOrder{ID: "wo-1", State: WorkOrderInProgress}
	w.UseParts([]PartUsage{{SKU: "A", Qty: 1}})
	w.UseParts(nil)
	if got := len(w.PartsUsed); got != 1 {
		t.Fatalf("parts_used = %d, want 1 (%v)", got, w.PartsUsed)
	}
	w.UseParts([]PartUsage{})
	if got := len(w.PartsUsed); got != 1 {
		t.Fatalf("parts_used = %d, want 1 (%v)", got, w.PartsUsed)
	}
}
