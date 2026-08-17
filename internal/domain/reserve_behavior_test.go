package domain

import (
	"errors"
	"testing"
)

// Reserve refuses the whole requisition as soon as a line cannot be satisfied,
// and what it reports is that line's reason. Callers map the reason onto a status
// by asking, in their own order, which sentinel the failure is: an unknown part
// number is a badly formed request, a shortfall is a well-formed request that
// cannot be met right now. So a requisition that is wrong in two different ways
// must still report one reason - the first one - or the caller's ordering, not the
// requisition's, decides what the client is told.

func newTestLedger() *InventoryLedger {
	return NewInventoryLedger([]SparePart{
		{SKU: "A", Name: "Part A", Stock: 5},
		{SKU: "B", Name: "Part B", Stock: 1},
	})
}

// sentinelsMatching lists which of the reasons a failure counts as.
func sentinelsMatching(err error) []string {
	var out []string
	for _, one := range []struct {
		name string
		err  error
	}{
		{"ErrInvalidState", ErrInvalidState},
		{"ErrUnknownSKU", ErrUnknownSKU},
		{"ErrInsufficientStock", ErrInsufficientStock},
	} {
		if errors.Is(err, one.err) {
			out = append(out, one.name)
		}
	}
	return out
}

func TestReserveReportsTheFirstOffendingLine(t *testing.T) {
	cases := []struct {
		what   string
		usages []PartUsage
		want   string
	}{
		{
			what:   "an unknown part number before a shortfall",
			usages: []PartUsage{{SKU: "NOPE", Qty: 1}, {SKU: "B", Qty: 99}},
			want:   "ErrUnknownSKU",
		},
		{
			what:   "a shortfall before an unknown part number",
			usages: []PartUsage{{SKU: "B", Qty: 99}, {SKU: "NOPE", Qty: 1}},
			want:   "ErrInsufficientStock",
		},
		{
			what:   "a nonsensical quantity before an unknown part number",
			usages: []PartUsage{{SKU: "A", Qty: 0}, {SKU: "NOPE", Qty: 1}},
			want:   "ErrInvalidState",
		},
		{
			what:   "an unknown part number before a nonsensical quantity",
			usages: []PartUsage{{SKU: "NOPE", Qty: 1}, {SKU: "A", Qty: -1}},
			want:   "ErrUnknownSKU",
		},
		{
			what:   "two shortfalls",
			usages: []PartUsage{{SKU: "B", Qty: 99}, {SKU: "A", Qty: 99}},
			want:   "ErrInsufficientStock",
		},
	}
	for _, one := range cases {
		err := newTestLedger().Reserve(one.usages)
		if err == nil {
			t.Fatalf("%s: reserved successfully, want a refusal", one.what)
		}
		got := sentinelsMatching(err)
		if len(got) != 1 {
			t.Fatalf("%s: the refusal counts as %v, want exactly one reason (%v)",
				one.what, got, err)
		}
		if got[0] != one.want {
			t.Fatalf("%s: the refusal counts as %s, want %s (%v)", one.what, got[0], one.want, err)
		}
	}
}

// Whichever way it is wrong, the ledger must be untouched.
func TestReserveDeductsNothingWhenItRefuses(t *testing.T) {
	for _, usages := range [][]PartUsage{
		{{SKU: "NOPE", Qty: 1}, {SKU: "B", Qty: 99}},
		{{SKU: "A", Qty: 2}, {SKU: "B", Qty: 99}},
		{{SKU: "A", Qty: 0}},
	} {
		l := newTestLedger()
		if err := l.Reserve(usages); err == nil {
			t.Fatalf("%v: reserved successfully, want a refusal", usages)
		}
		a, _ := l.Get("A")
		b, _ := l.Get("B")
		if a.Stock != 5 || b.Stock != 1 {
			t.Fatalf("%v: stock moved to A=%d B=%d, want A=5 B=1", usages, a.Stock, b.Stock)
		}
	}
}

// A requisition that is wrong in only one way reports that one way, and this is
// the control: it reads the same whether the reasons are reported one at a time or
// all at once.
func TestReserveOnASingleFaultIsTheControl(t *testing.T) {
	cases := []struct {
		usages []PartUsage
		want   string
	}{
		{[]PartUsage{{SKU: "NOPE", Qty: 1}}, "ErrUnknownSKU"},
		{[]PartUsage{{SKU: "B", Qty: 99}}, "ErrInsufficientStock"},
		{[]PartUsage{{SKU: "A", Qty: 0}}, "ErrInvalidState"},
		{[]PartUsage{{SKU: "A", Qty: 1}, {SKU: "B", Qty: 99}}, "ErrInsufficientStock"},
	}
	for _, one := range cases {
		err := newTestLedger().Reserve(one.usages)
		if err == nil {
			t.Fatalf("%v: reserved successfully, want a refusal", one.usages)
		}
		got := sentinelsMatching(err)
		if len(got) != 1 || got[0] != one.want {
			t.Fatalf("%v: the refusal counts as %v, want exactly [%s] (%v)",
				one.usages, got, one.want, err)
		}
	}
}

// And a requisition that can be met is met in full.
func TestReserveDeductsEveryLineItAccepts(t *testing.T) {
	l := newTestLedger()
	if err := l.Reserve([]PartUsage{{SKU: "A", Qty: 2}, {SKU: "B", Qty: 1}}); err != nil {
		t.Fatalf("unexpected refusal: %v", err)
	}
	a, _ := l.Get("A")
	b, _ := l.Get("B")
	if a.Stock != 3 || b.Stock != 0 {
		t.Fatalf("stock = A%d B%d, want A3 B0", a.Stock, b.Stock)
	}
}
