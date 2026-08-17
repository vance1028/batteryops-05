package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"batteryops/internal/domain"
	"batteryops/internal/store"
)

// Clock abstracts time so SLA logic is deterministic in tests.
type Clock interface {
	Now() time.Time
}

// SystemClock returns wall-clock time.
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }

// Config tunes service behaviour.
type Config struct {
	MaxDispatchAttempts int
}

// Service orchestrates inspection, work-order, grid-operation and inventory
// workflows on top of the store.
type Service struct {
	store       *store.Store
	clock       Clock
	notifier    Notifier
	maxAttempts int
}

// New constructs a service.
func New(s *store.Store, clock Clock, notifier Notifier, cfg Config) *Service {
	if cfg.MaxDispatchAttempts <= 0 {
		cfg.MaxDispatchAttempts = domain.MaxDispatchAttempts
	}
	if clock == nil {
		clock = SystemClock{}
	}
	if notifier == nil {
		notifier = LoggingNotifier{}
	}
	return &Service{store: s, clock: clock, notifier: notifier, maxAttempts: cfg.MaxDispatchAttempts}
}

func (svc *Service) now() time.Time { return svc.clock.Now() }

// --- read passthroughs ---

func (svc *Service) ListCabins() []domain.BatteryCabin     { return svc.store.ListCabins() }
func (svc *Service) ListTasks() []domain.InspectionTask    { return svc.store.ListTasks() }
func (svc *Service) ListWorkOrders() []domain.WorkOrder    { return svc.store.ListWorkOrders() }
func (svc *Service) ListGridOps() []domain.GridOperation   { return svc.store.ListGridOps() }
func (svc *Service) ListParts() []domain.SparePart         { return svc.store.ListParts() }
func (svc *Service) ListViolations() []domain.SLAViolation { return svc.store.ListViolations() }
func (svc *Service) GetTask(id string) (domain.InspectionTask, bool) {
	return svc.store.GetTask(id)
}
func (svc *Service) GetWorkOrder(id string) (domain.WorkOrder, bool) {
	return svc.store.GetWorkOrder(id)
}
func (svc *Service) GetGridOp(id string) (domain.GridOperation, bool) {
	return svc.store.GetGridOp(id)
}

// Restock replenishes a part in the ledger.
func (svc *Service) Restock(sku string, qty int) {
	_ = svc.store.Mutate(func(tx *store.Tx) error {
		tx.Inventory().Restock(sku, qty)
		return nil
	})
}

// SeedDailyTasks creates a pending inspection task for every idle cabin. This
// models the daily plan distribution to inspectors.
func (svc *Service) SeedDailyTasks() []domain.InspectionTask {
	now := svc.now()
	var created []domain.InspectionTask
	_ = svc.store.Mutate(func(tx *store.Tx) error {
		for _, c := range tx.AllCabins() {
			if c.State != domain.CabinStateIdle {
				continue
			}
			t := domain.InspectionTask{
				CabinID:   c.ID,
				State:     domain.InspectionPending,
				CreatedAt: now,
			}
			stored := tx.AddTask(t)
			created = append(created, *stored)
		}
		return nil
	})
	return created
}

// CreateInspection creates a task for a cabin. If the cabin is under repair the
// task is created suspended, implementing the "维修期间再次触发的巡检自动挂起"
// rule.
func (svc *Service) CreateInspection(cabinID string) (domain.InspectionTask, error) {
	now := svc.now()
	var result domain.InspectionTask
	err := svc.store.Mutate(func(tx *store.Tx) error {
		c, ok := tx.Cabin(cabinID)
		if !ok {
			return domain.ErrNotFound
		}
		state := domain.InspectionPending
		if c.IsRepairing() {
			state = domain.InspectionSuspended
		}
		t := domain.InspectionTask{
			CabinID:   cabinID,
			State:     state,
			CreatedAt: now,
		}
		if state == domain.InspectionSuspended {
			t.SuspendedAt = ptr(now)
		}
		stored := tx.AddTask(t)
		result = *stored
		return nil
	})
	return result, err
}

// ClaimInspection atomically claims a pending task for the cabin. On conflict
// (another inspector already claimed) it returns ErrAlreadyClaimed so the caller
// can reassign to an adjacent cabin via ClaimOrReassign.
func (svc *Service) ClaimInspection(cabinID, inspectorID string) (domain.InspectionTask, error) {
	now := svc.now()
	var result domain.InspectionTask
	err := svc.store.Mutate(func(tx *store.Tx) error {
		for _, t := range tx.TasksForCabin(cabinID) {
			if t.State == domain.InspectionPending {
				if err := t.Claim(inspectorID, now); err != nil {
					return err
				}
				tx.SetCabinState(cabinID, domain.CabinStateInspecting)
				result = *t
				return nil
			}
		}
		for _, t := range tx.TasksForCabin(cabinID) {
			if t.State == domain.InspectionClaimed || t.State == domain.InspectionInProgress {
				if t.InspectorID == inspectorID {
					result = *t
					return nil
				}
				return domain.ErrAlreadyClaimed
			}
		}
		return domain.ErrNotFound
	})
	return result, err
}

// ClaimOrReassign claims a cabin task; if it is already taken by another
// inspector the caller is reassigned to the adjacent cabin, implementing the
// "系统仅放行一人并将另一人自动转派相邻舱室" rule.
func (svc *Service) ClaimOrReassign(cabinID, inspectorID string) (domain.InspectionTask, error) {
	task, err := svc.ClaimInspection(cabinID, inspectorID)
	if err == nil {
		return task, nil
	}
	if !errors.Is(err, domain.ErrAlreadyClaimed) {
		return task, err
	}
	cabin, ok := svc.store.GetCabin(cabinID)
	if !ok || cabin.AdjacentID == "" {
		return task, domain.ErrUnassigned
	}
	adj, adjErr := svc.ClaimInspection(cabin.AdjacentID, inspectorID)
	if adjErr != nil {
		return adj, fmt.Errorf("reassign to %s: %w", cabin.AdjacentID, adjErr)
	}
	return adj, nil
}

// StartInspection moves a claimed task into progress.
func (svc *Service) StartInspection(taskID string) (domain.InspectionTask, error) {
	now := svc.now()
	var result domain.InspectionTask
	err := svc.store.Mutate(func(tx *store.Tx) error {
		t, ok := tx.Task(taskID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := t.Start(now); err != nil {
			return err
		}
		result = *t
		return nil
	})
	return result, err
}

// SubmitReading records a measurement. If the reading is abnormal the task is
// flagged; the inspector must still call ReportAbnormal within the SLA.
func (svc *Service) SubmitReading(taskID string, r domain.Reading) (domain.InspectionTask, error) {
	if r.RecordedAt.IsZero() {
		r.RecordedAt = svc.now()
	}
	var result domain.InspectionTask
	err := svc.store.Mutate(func(tx *store.Tx) error {
		t, ok := tx.Task(taskID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := t.AddReading(r); err != nil {
			return err
		}
		result = *t
		return nil
	})
	return result, err
}

// ReportAbnormal escalates an abnormal inspection to a work order. It is
// idempotent: reporting the same task twice returns the existing work order.
// When blackStart is true the order carries the 2-hour response SLA.
func (svc *Service) ReportAbnormal(taskID, description string, blackStart bool) (domain.WorkOrder, domain.InspectionTask, error) {
	now := svc.now()
	var wo domain.WorkOrder
	var task domain.InspectionTask
	err := svc.store.Mutate(func(tx *store.Tx) error {
		t, ok := tx.Task(taskID)
		if !ok {
			return domain.ErrNotFound
		}
		// idempotent: already reported
		if t.WorkOrderID != "" {
			if w, ok := tx.WorkOrder(t.WorkOrderID); ok {
				wo = *w
				task = *t
				return nil
			}
		}
		if t.State != domain.InspectionClaimed && t.State != domain.InspectionInProgress {
			return domain.ErrInvalidState
		}
		if !t.Abnormal {
			t.Abnormal = true
			if t.AbnormalAt == nil {
				t.AbnormalAt = ptr(now)
			}
		}
		t.MarkReported(now)
		if t.State == domain.InspectionClaimed {
			_ = t.Start(now)
		}
		_ = t.Complete(now)
		priority := domain.PriorityNormal
		due := time.Time{}
		if blackStart {
			priority = domain.PriorityBlackStart
			due = now.Add(domain.BlackStartResponseSLA)
		}
		w := domain.WorkOrder{
			CabinID:       t.CabinID,
			SourceTaskID:  t.ID,
			Description:   description,
			Priority:      priority,
			State:         domain.WorkOrderCreated,
			CreatedAt:     now,
			ResponseDueAt: due,
		}
		stored := tx.AddWorkOrder(w)
		t.WorkOrderID = stored.ID
		t.Version++
		tx.SetCabinState(t.CabinID, domain.CabinStateRepairing)
		wo = *stored
		task = *t
		return nil
	})
	return wo, task, err
}

// DispatchWorkOrder notifies the shift leader and tracks the attempt. On
// notification failure the order is moved to a retryable failed state.
func (svc *Service) DispatchWorkOrder(ctx context.Context, orderID, leaderID string) (domain.WorkOrder, error) {
	now := svc.now()
	var wo domain.WorkOrder
	if err := svc.store.Mutate(func(tx *store.Tx) error {
		w, ok := tx.WorkOrder(orderID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := w.Dispatch(now, leaderID); err != nil {
			return err
		}
		wo = *w
		return nil
	}); err != nil {
		return wo, err
	}
	if err := svc.notifier.SendDispatch(ctx, orderID, leaderID); err != nil {
		_ = svc.store.Mutate(func(tx *store.Tx) error {
			w, ok := tx.WorkOrder(orderID)
			if !ok {
				return nil
			}
			w.MarkDispatchFailed(err.Error())
			wo = *w
			return nil
		})
		return wo, fmt.Errorf("dispatch notification failed: %w", err)
	}
	return wo, nil
}

// AcceptWorkOrder records the shift leader's acceptance.
func (svc *Service) AcceptWorkOrder(orderID, leaderID string) (domain.WorkOrder, error) {
	now := svc.now()
	var wo domain.WorkOrder
	err := svc.store.Mutate(func(tx *store.Tx) error {
		w, ok := tx.WorkOrder(orderID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := w.Accept(now, leaderID); err != nil {
			return err
		}
		wo = *w
		return nil
	})
	return wo, err
}

// AssignEngineer commits a repair engineer and moves the order into progress.
func (svc *Service) AssignEngineer(orderID, engineerID string) (domain.WorkOrder, error) {
	var wo domain.WorkOrder
	err := svc.store.Mutate(func(tx *store.Tx) error {
		w, ok := tx.WorkOrder(orderID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := w.AssignEngineer(engineerID); err != nil {
			return err
		}
		wo = *w
		return nil
	})
	return wo, err
}

// RequisitionParts reserves spare parts against the ledger and attaches them to
// the order. Reservation is atomic and rejects when stock is insufficient.
func (svc *Service) RequisitionParts(orderID string, parts []domain.PartUsage) (domain.WorkOrder, error) {
	var wo domain.WorkOrder
	err := svc.store.Mutate(func(tx *store.Tx) error {
		w, ok := tx.WorkOrder(orderID)
		if !ok {
			return domain.ErrNotFound
		}
		if w.State != domain.WorkOrderAccepted && w.State != domain.WorkOrderInProgress {
			return domain.ErrInvalidState
		}
		if err := tx.Inventory().Reserve(parts); err != nil {
			return err
		}
		w.UseParts(parts)
		wo = *w
		return nil
	})
	return wo, err
}

// CompleteWorkOrder finalises the repair, transitions the cabin back to
// inspecting, and resumes any inspections that were suspended while the cabin
// was under repair, forming the closed-loop record.
func (svc *Service) CompleteWorkOrder(orderID string) (domain.WorkOrder, []domain.InspectionTask, error) {
	now := svc.now()
	var wo domain.WorkOrder
	var resumed []domain.InspectionTask
	err := svc.store.Mutate(func(tx *store.Tx) error {
		w, ok := tx.WorkOrder(orderID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := w.Complete(now); err != nil {
			return err
		}
		wo = *w
		tx.SetCabinState(w.CabinID, domain.CabinStateIdle)
		for _, t := range tx.TasksForCabin(w.CabinID) {
			if t.State == domain.InspectionSuspended {
				if err := t.Resume(now); err == nil {
					resumed = append(resumed, *t)
				}
			}
		}
		if len(resumed) > 0 {
			tx.SetCabinState(w.CabinID, domain.CabinStateInspecting)
		}
		return nil
	})
	return wo, resumed, err
}

// CompleteInspection finishes a normal inspection and returns the cabin to idle
// when no other inspection remains active.
func (svc *Service) CompleteInspection(taskID string) (domain.InspectionTask, error) {
	now := svc.now()
	var task domain.InspectionTask
	err := svc.store.Mutate(func(tx *store.Tx) error {
		t, ok := tx.Task(taskID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := t.Complete(now); err != nil {
			return err
		}
		task = *t
		anyActive := false
		for _, other := range tx.TasksForCabin(t.CabinID) {
			if other.ID != t.ID && (other.State == domain.InspectionInProgress || other.State == domain.InspectionClaimed) {
				anyActive = true
				break
			}
		}
		if !anyActive {
			tx.SetCabinState(t.CabinID, domain.CabinStateIdle)
		}
		return nil
	})
	return task, err
}

// InitiateGridOp creates a new grid operation initiated by the dispatch duty
// officer.
func (svc *Service) InitiateGridOp(opType domain.GridOpType, cabinID, initiatedBy string) (domain.GridOperation, error) {
	now := svc.now()
	var g domain.GridOperation
	err := svc.store.Mutate(func(tx *store.Tx) error {
		gp := domain.GridOperation{
			Type:        opType,
			CabinID:     cabinID,
			InitiatedBy: initiatedBy,
			State:       domain.GridOpInitiated,
			CreatedAt:   now,
		}
		stored := tx.AddGridOp(gp)
		g = *stored
		return nil
	})
	return g, err
}

// ConfirmGridOp records a confirmation from one duty station.
func (svc *Service) ConfirmGridOp(opID string, role domain.ConfirmRole, confirmerID string) (domain.GridOperation, error) {
	now := svc.now()
	var g domain.GridOperation
	err := svc.store.Mutate(func(tx *store.Tx) error {
		gp, ok := tx.GridOp(opID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := gp.Confirm(role, confirmerID, now); err != nil {
			return err
		}
		g = *gp
		return nil
	})
	return g, err
}

// ExecuteGridOp executes the switch, permitted only after dual confirmation.
func (svc *Service) ExecuteGridOp(opID string) (domain.GridOperation, error) {
	now := svc.now()
	var g domain.GridOperation
	err := svc.store.Mutate(func(tx *store.Tx) error {
		gp, ok := tx.GridOp(opID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := gp.Execute(now); err != nil {
			return err
		}
		g = *gp
		return nil
	})
	return g, err
}

// AbortGridOp cancels a not-yet-executed operation.
func (svc *Service) AbortGridOp(opID string) (domain.GridOperation, error) {
	now := svc.now()
	var g domain.GridOperation
	err := svc.store.Mutate(func(tx *store.Tx) error {
		gp, ok := tx.GridOp(opID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := gp.Abort(now); err != nil {
			return err
		}
		g = *gp
		return nil
	})
	return g, err
}

// RetryFailedDispatches re-dispatches orders whose notification failed, up to
// the configured attempt limit. Used by the background worker.
func (svc *Service) RetryFailedDispatches(ctx context.Context) []domain.WorkOrder {
	var pending []domain.WorkOrder
	_ = svc.store.View(func(tx *store.Tx) error {
		for _, w := range tx.AllWorkOrders() {
			if w.CanRetryDispatch(svc.maxAttempts) {
				pending = append(pending, *w)
			}
		}
		return nil
	})
	var retried []domain.WorkOrder
	for _, w := range pending {
		updated, err := svc.DispatchWorkOrder(ctx, w.ID, w.DispatchedTo)
		if err == nil {
			retried = append(retried, updated)
		}
	}
	return retried
}

// CheckSLA scans for SLA breaches (overdue abnormal reports and overdue
// black-start responses) and records violations, deduplicating per entity.
func (svc *Service) CheckSLA() []domain.SLAViolation {
	now := svc.now()
	var found []domain.SLAViolation
	_ = svc.store.Mutate(func(tx *store.Tx) error {
		recorded := make(map[string]bool, len(tx.Violations()))
		for _, v := range tx.Violations() {
			recorded[v.EntityID] = true
		}
		for _, t := range tx.AllTasks() {
			if t.ReportOverdue(now) && !recorded[t.ID] {
				v := domain.SLAViolation{
					EntityID:   t.ID,
					EntityType: "inspection",
					Reason:     "abnormal reading not reported within 30 minutes",
					DetectedAt: now,
				}
				tx.RecordViolation(v)
				found = append(found, v)
			}
		}
		for _, w := range tx.AllWorkOrders() {
			if w.ResponseOverdue(now) && !recorded[w.ID] {
				v := domain.SLAViolation{
					EntityID:   w.ID,
					EntityType: "workorder",
					Reason:     "black-start response exceeded 2 hours",
					DetectedAt: now,
				}
				tx.RecordViolation(v)
				found = append(found, v)
			}
		}
		return nil
	})
	return found
}

func ptr(t time.Time) *time.Time {
	return &t
}
