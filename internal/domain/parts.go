package domain

import "errors"

// ErrUnknownSKU is returned when a part SKU is not present in the ledger.
var ErrUnknownSKU = errors.New("unknown sku")

// SparePart is a stocked replacement component.
type SparePart struct {
	SKU   string `json:"sku"`
	Name  string `json:"name"`
	Stock int    `json:"stock"`
}

// InventoryLedger is the write-off ledger for spare parts. Reserve implements
// the "备件申领必须先核销库存台账" rule: stock is checked and deducted atomically.
type InventoryLedger struct {
	Parts map[string]*SparePart
}

// NewInventoryLedger builds a ledger from an initial part list.
func NewInventoryLedger(initial []SparePart) *InventoryLedger {
	m := make(map[string]*SparePart, len(initial))
	for i := range initial {
		p := initial[i]
		m[p.SKU] = &p
	}
	return &InventoryLedger{Parts: m}
}

// Reserve validates then deducts stock for all usages atomically. If any line
// cannot be satisfied nothing is deducted.
func (l *InventoryLedger) Reserve(usages []PartUsage) error {
	for _, u := range usages {
		if u.Qty <= 0 {
			return ErrInvalidState
		}
		p, ok := l.Parts[u.SKU]
		if !ok {
			return ErrUnknownSKU
		}
		if p.Stock < u.Qty {
			return ErrInsufficientStock
		}
	}
	for _, u := range usages {
		l.Parts[u.SKU].Stock -= u.Qty
	}
	return nil
}

// Restock replenishes a part.
func (l *InventoryLedger) Restock(sku string, qty int) {
	if p, ok := l.Parts[sku]; ok {
		p.Stock += qty
	}
}

// Get returns a copy of a part.
func (l *InventoryLedger) Get(sku string) (SparePart, bool) {
	p, ok := l.Parts[sku]
	if !ok {
		return SparePart{}, false
	}
	return *p, true
}

// Snapshot returns copies of all parts.
func (l *InventoryLedger) Snapshot() []SparePart {
	out := make([]SparePart, 0, len(l.Parts))
	for _, p := range l.Parts {
		out = append(out, *p)
	}
	return out
}
