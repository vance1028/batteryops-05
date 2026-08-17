package store

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"batteryops/internal/domain"
)

// Seed is the initial data loaded into a fresh store.
type Seed struct {
	Cabins []domain.BatteryCabin
	Parts  []domain.SparePart
}

// Store is a thread-safe in-memory persistence layer. All mutating business
// operations run inside Mutate, which holds the write lock for the whole
// transaction, giving the service atomic read-modify-write semantics.
type Store struct {
	mu         sync.RWMutex
	cabins     map[string]*domain.BatteryCabin
	tasks      map[string]*domain.InspectionTask
	workOrders map[string]*domain.WorkOrder
	gridOps    map[string]*domain.GridOperation
	inventory  *domain.InventoryLedger
	violations []domain.SLAViolation
	seq        atomic.Int64
}

// New constructs a store from seed data.
func New(seed Seed) *Store {
	s := &Store{
		cabins:     make(map[string]*domain.BatteryCabin),
		tasks:      make(map[string]*domain.InspectionTask),
		workOrders: make(map[string]*domain.WorkOrder),
		gridOps:    make(map[string]*domain.GridOperation),
		inventory:  domain.NewInventoryLedger(seed.Parts),
	}
	for i := range seed.Cabins {
		c := seed.Cabins[i]
		if c.CreatedAt.IsZero() {
			c.CreatedAt = time.Now()
		}
		s.cabins[c.ID] = &c
	}
	return s
}

func (s *Store) nextID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, s.seq.Add(1))
}

// Tx is a transaction handle giving access to stored entities while the store
// lock is held. Pointer returns reference the live stored objects, so mutations
// persist for the duration of the transaction.
type Tx struct {
	store *Store
}

// Mutate runs fn under the write lock.
func (s *Store) Mutate(fn func(*Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn(&Tx{store: s})
}

// View runs fn under the read lock.
func (s *Store) View(fn func(*Tx) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return fn(&Tx{store: s})
}

func (t *Tx) nextID(prefix string) string {
	return t.store.nextID(prefix)
}

// Cabin returns a pointer to the stored cabin.
func (t *Tx) Cabin(id string) (*domain.BatteryCabin, bool) {
	c, ok := t.store.cabins[id]
	return c, ok
}

// Task returns a pointer to the stored task.
func (t *Tx) Task(id string) (*domain.InspectionTask, bool) {
	tk, ok := t.store.tasks[id]
	return tk, ok
}

// WorkOrder returns a pointer to the stored work order.
func (t *Tx) WorkOrder(id string) (*domain.WorkOrder, bool) {
	w, ok := t.store.workOrders[id]
	return w, ok
}

// GridOp returns a pointer to the stored grid operation.
func (t *Tx) GridOp(id string) (*domain.GridOperation, bool) {
	g, ok := t.store.gridOps[id]
	return g, ok
}

// Inventory returns the ledger (mutation allowed inside Mutate).
func (t *Tx) Inventory() *domain.InventoryLedger {
	return t.store.inventory
}

// AllCabins returns all cabins.
func (t *Tx) AllCabins() []*domain.BatteryCabin {
	out := make([]*domain.BatteryCabin, 0, len(t.store.cabins))
	for _, c := range t.store.cabins {
		out = append(out, c)
	}
	return out
}

// TasksForCabin returns all tasks for a cabin.
func (t *Tx) TasksForCabin(cabinID string) []*domain.InspectionTask {
	var out []*domain.InspectionTask
	for _, tk := range t.store.tasks {
		if tk.CabinID == cabinID {
			out = append(out, tk)
		}
	}
	return out
}

// AllTasks returns all tasks.
func (t *Tx) AllTasks() []*domain.InspectionTask {
	out := make([]*domain.InspectionTask, 0, len(t.store.tasks))
	for _, tk := range t.store.tasks {
		out = append(out, tk)
	}
	return out
}

// AllWorkOrders returns all work orders.
func (t *Tx) AllWorkOrders() []*domain.WorkOrder {
	out := make([]*domain.WorkOrder, 0, len(t.store.workOrders))
	for _, w := range t.store.workOrders {
		out = append(out, w)
	}
	return out
}

// AllGridOps returns all grid operations.
func (t *Tx) AllGridOps() []*domain.GridOperation {
	out := make([]*domain.GridOperation, 0, len(t.store.gridOps))
	for _, g := range t.store.gridOps {
		out = append(out, g)
	}
	return out
}

// Violations returns the recorded SLA violations.
func (t *Tx) Violations() []domain.SLAViolation {
	return t.store.violations
}

// AddTask stores a task, assigning an ID if empty. Returns the stored pointer.
func (t *Tx) AddTask(task domain.InspectionTask) *domain.InspectionTask {
	if task.ID == "" {
		task.ID = t.nextID("insp")
	}
	tp := task
	t.store.tasks[tp.ID] = &tp
	return t.store.tasks[tp.ID]
}

// AddWorkOrder stores a work order, assigning an ID if empty.
func (t *Tx) AddWorkOrder(w domain.WorkOrder) *domain.WorkOrder {
	if w.ID == "" {
		w.ID = t.nextID("wo")
	}
	wp := w
	t.store.workOrders[wp.ID] = &wp
	return t.store.workOrders[wp.ID]
}

// AddGridOp stores a grid operation, assigning an ID if empty.
func (t *Tx) AddGridOp(g domain.GridOperation) *domain.GridOperation {
	if g.ID == "" {
		g.ID = t.nextID("grid")
	}
	gp := g
	t.store.gridOps[gp.ID] = &gp
	return t.store.gridOps[gp.ID]
}

// SetCabinState transitions a cabin's state.
func (t *Tx) SetCabinState(id string, state domain.CabinState) {
	if c, ok := t.store.cabins[id]; ok {
		c.State = state
		c.Version++
	}
}

// RecordViolation appends an SLA violation, assigning an ID if empty.
func (t *Tx) RecordViolation(v domain.SLAViolation) {
	if v.ID == "" {
		v.ID = t.nextID("sla")
	}
	t.store.violations = append(t.store.violations, v)
}

// --- read convenience methods (lock internally, return copies) ---

func (s *Store) GetCabin(id string) (domain.BatteryCabin, bool) {
	var c domain.BatteryCabin
	var ok bool
	_ = s.View(func(tx *Tx) error {
		if p, exist := tx.Cabin(id); exist {
			c, ok = *p, true
		}
		return nil
	})
	return c, ok
}

func (s *Store) ListCabins() []domain.BatteryCabin {
	var out []domain.BatteryCabin
	_ = s.View(func(tx *Tx) error {
		for _, c := range tx.AllCabins() {
			out = append(out, *c)
		}
		return nil
	})
	return out
}

func (s *Store) GetTask(id string) (domain.InspectionTask, bool) {
	var t domain.InspectionTask
	var ok bool
	_ = s.View(func(tx *Tx) error {
		if p, exist := tx.Task(id); exist {
			t, ok = *p, true
		}
		return nil
	})
	return t, ok
}

func (s *Store) ListTasks() []domain.InspectionTask {
	var out []domain.InspectionTask
	_ = s.View(func(tx *Tx) error {
		for _, tk := range tx.AllTasks() {
			out = append(out, *tk)
		}
		return nil
	})
	return out
}

func (s *Store) GetWorkOrder(id string) (domain.WorkOrder, bool) {
	var w domain.WorkOrder
	var ok bool
	_ = s.View(func(tx *Tx) error {
		if p, exist := tx.WorkOrder(id); exist {
			w, ok = *p, true
		}
		return nil
	})
	return w, ok
}

func (s *Store) ListWorkOrders() []domain.WorkOrder {
	var out []domain.WorkOrder
	_ = s.View(func(tx *Tx) error {
		for _, w := range tx.AllWorkOrders() {
			out = append(out, *w)
		}
		return nil
	})
	return out
}

func (s *Store) GetGridOp(id string) (domain.GridOperation, bool) {
	var g domain.GridOperation
	var ok bool
	_ = s.View(func(tx *Tx) error {
		if p, exist := tx.GridOp(id); exist {
			g, ok = *p, true
		}
		return nil
	})
	return g, ok
}

func (s *Store) ListGridOps() []domain.GridOperation {
	var out []domain.GridOperation
	_ = s.View(func(tx *Tx) error {
		for _, g := range tx.AllGridOps() {
			out = append(out, *g)
		}
		return nil
	})
	return out
}

func (s *Store) ListParts() []domain.SparePart {
	var out []domain.SparePart
	_ = s.View(func(tx *Tx) error {
		out = tx.Inventory().Snapshot()
		return nil
	})
	return out
}

func (s *Store) ListViolations() []domain.SLAViolation {
	var out []domain.SLAViolation
	_ = s.View(func(tx *Tx) error {
		out = append(out, tx.Violations()...)
		return nil
	})
	return out
}
