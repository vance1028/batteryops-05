package domain

import "testing"

func TestInventoryReserveSuccess(t *testing.T) {
	l := NewInventoryLedger([]SparePart{
		{SKU: "A", Name: "Alpha", Stock: 5},
		{SKU: "B", Name: "Beta", Stock: 10},
	})

	mustOK(t, l.Reserve([]PartUsage{{SKU: "A", Qty: 2}, {SKU: "B", Qty: 3}}))

	a, _ := l.Get("A")
	b, _ := l.Get("B")
	assertEqual(t, a.Stock, 3)
	assertEqual(t, b.Stock, 7)
}

func TestInventoryReserveAtomicOnInsufficientStock(t *testing.T) {
	l := NewInventoryLedger([]SparePart{
		{SKU: "A", Name: "Alpha", Stock: 5},
		{SKU: "B", Name: "Beta", Stock: 1},
	})

	// B cannot satisfy 3 units, so the whole reservation is rejected and
	// nothing is deducted.
	err := l.Reserve([]PartUsage{{SKU: "A", Qty: 2}, {SKU: "B", Qty: 3}})
	if err == nil {
		t.Fatal("expected insufficient stock error")
	}
	a, _ := l.Get("A")
	b, _ := l.Get("B")
	assertEqual(t, a.Stock, 5)
	assertEqual(t, b.Stock, 1)
}

func TestInventoryReserveUnknownSKU(t *testing.T) {
	l := NewInventoryLedger([]SparePart{{SKU: "A", Name: "Alpha", Stock: 5}})
	if err := l.Reserve([]PartUsage{{SKU: "ZZZ", Qty: 1}}); err != ErrUnknownSKU {
		t.Fatalf("err = %v, want ErrUnknownSKU", err)
	}
}

func TestInventoryReserveRejectsNonPositiveQty(t *testing.T) {
	l := NewInventoryLedger([]SparePart{{SKU: "A", Name: "Alpha", Stock: 5}})
	if err := l.Reserve([]PartUsage{{SKU: "A", Qty: 0}}); err != ErrInvalidState {
		t.Fatalf("err = %v, want ErrInvalidState", err)
	}
}

func TestInventoryRestockAndSnapshot(t *testing.T) {
	l := NewInventoryLedger([]SparePart{{SKU: "A", Name: "Alpha", Stock: 5}})
	l.Restock("A", 3)
	a, _ := l.Get("A")
	assertEqual(t, a.Stock, 8)

	// Restocking an unknown SKU is a no-op.
	l.Restock("ZZZ", 3)
	assertEqual(t, len(l.Snapshot()), 1)
}
