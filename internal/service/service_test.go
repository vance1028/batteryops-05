package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"batteryops/internal/domain"
	"batteryops/internal/store"
)

// fakeClock is a controllable Clock for deterministic SLA tests.
type fakeClock struct{ t time.Time }

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)}
}

func (f *fakeClock) Now() time.Time          { return f.t }
func (f *fakeClock) advance(d time.Duration) { f.t = f.t.Add(d) }

// failingNotifier always errors so dispatch retry logic can be exercised.
type failingNotifier struct{ calls int }

func (n *failingNotifier) SendDispatch(ctx context.Context, orderID, leaderID string) error {
	n.calls++
	return errors.New("notify unavailable")
}

func testSeed() store.Seed {
	return store.Seed{
		Cabins: []domain.BatteryCabin{
			{ID: "c1", Name: "Cabin 1", StationID: "s1", AdjacentID: "c2", State: domain.CabinStateIdle},
			{ID: "c2", Name: "Cabin 2", StationID: "s1", AdjacentID: "c1", State: domain.CabinStateIdle},
		},
		Parts: []domain.SparePart{
			{SKU: "P1", Name: "Part 1", Stock: 5},
		},
	}
}

func newTestService(t *testing.T, clock *fakeClock, notifier Notifier) *Service {
	t.Helper()
	if notifier == nil {
		notifier = LoggingNotifier{}
	}
	return New(store.New(testSeed()), clock, notifier, Config{})
}

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInspectionHappyPathReturnsCabinToIdle(t *testing.T) {
	clock := newFakeClock()
	svc := newTestService(t, clock, nil)

	task, err := svc.CreateInspection("c1")
	mustOK(t, err)
	assertEqual(t, task.State, domain.InspectionPending)

	claimed, err := svc.ClaimOrReassign("c1", "insp-1")
	mustOK(t, err)
	assertEqual(t, claimed.InspectorID, "insp-1")

	started, err := svc.StartInspection(claimed.ID)
	mustOK(t, err)
	assertEqual(t, started.State, domain.InspectionInProgress)

	_, err = svc.SubmitReading(started.ID, domain.Reading{Temperature: 30, Voltage: 52, SOC: 80, RecordedAt: clock.Now()})
	mustOK(t, err)

	completed, err := svc.CompleteInspection(started.ID)
	mustOK(t, err)
	assertEqual(t, completed.State, domain.InspectionCompleted)

	// With no remaining active inspections the cabin returns to idle.
	cabin, ok := svc.store.GetCabin("c1")
	assertEqual(t, ok, true)
	assertEqual(t, cabin.State, domain.CabinStateIdle)
}

func TestClaimOrReassignToAdjacentCabin(t *testing.T) {
	clock := newFakeClock()
	svc := newTestService(t, clock, nil)

	_, err := svc.CreateInspection("c1")
	mustOK(t, err)
	_, err = svc.CreateInspection("c2")
	mustOK(t, err)

	// First inspector claims cabin c1.
	first, err := svc.ClaimOrReassign("c1", "insp-A")
	mustOK(t, err)
	assertEqual(t, first.CabinID, "c1")

	// Second inspector hitting the same cabin is reassigned to c2.
	second, err := svc.ClaimOrReassign("c1", "insp-B")
	mustOK(t, err)
	assertEqual(t, second.CabinID, "c2")
	assertEqual(t, second.InspectorID, "insp-B")
}

func TestReportAbnormalEscalatesAndSuspendsCabin(t *testing.T) {
	clock := newFakeClock()
	svc := newTestService(t, clock, nil)

	task := seedInProgressTask(t, svc, "c1", "insp-1")

	// An abnormal reading flags the task.
	_, err := svc.SubmitReading(task.ID, domain.Reading{Temperature: 50, Voltage: 50, SOC: 60, RecordedAt: clock.Now()})
	mustOK(t, err)

	wo, reported, err := svc.ReportAbnormal(task.ID, "overheating", false)
	mustOK(t, err)
	assertEqual(t, reported.State, domain.InspectionCompleted)
	assertEqual(t, wo.State, domain.WorkOrderCreated)
	assertEqual(t, wo.Priority, domain.PriorityNormal)

	// The cabin enters repair and the source task is linked to the work order.
	cabin, _ := svc.store.GetCabin("c1")
	assertEqual(t, cabin.State, domain.CabinStateRepairing)

	// Reporting again is idempotent: the same work order is returned.
	wo2, _, err := svc.ReportAbnormal(task.ID, "overheating again", false)
	mustOK(t, err)
	assertEqual(t, wo2.ID, wo.ID)
}

func TestRepairClosedLoopResumesSuspendedInspection(t *testing.T) {
	clock := newFakeClock()
	svc := newTestService(t, clock, nil)

	task := seedInProgressTask(t, svc, "c1", "insp-1")
	_, err := svc.SubmitReading(task.ID, domain.Reading{Temperature: 50, Voltage: 50, SOC: 60, RecordedAt: clock.Now()})
	mustOK(t, err)

	wo, _, err := svc.ReportAbnormal(task.ID, "overheating", true)
	mustOK(t, err)
	assertEqual(t, wo.IsBlackStart(), true)

	// A new inspection triggered while the cabin is under repair is suspended.
	suspended, err := svc.CreateInspection("c1")
	mustOK(t, err)
	assertEqual(t, suspended.State, domain.InspectionSuspended)

	// Drive the work order through dispatch -> accept -> assign -> complete.
	_, err = svc.DispatchWorkOrder(context.Background(), wo.ID, "leader-1")
	mustOK(t, err)
	_, err = svc.AcceptWorkOrder(wo.ID, "leader-1")
	mustOK(t, err)
	_, err = svc.AssignEngineer(wo.ID, "eng-1")
	mustOK(t, err)

	completed, resumed, err := svc.CompleteWorkOrder(wo.ID)
	mustOK(t, err)
	assertEqual(t, completed.State, domain.WorkOrderCompleted)

	// The suspended inspection is resumed and the cabin goes back to inspecting.
	assertEqual(t, len(resumed), 1)
	assertEqual(t, resumed[0].ID, suspended.ID)
	assertEqual(t, resumed[0].State, domain.InspectionInProgress)

	cabin, _ := svc.store.GetCabin("c1")
	assertEqual(t, cabin.State, domain.CabinStateInspecting)
}

func TestRequisitionPartsInsufficientStockLeavesLedgerUntouched(t *testing.T) {
	clock := newFakeClock()
	svc := newTestService(t, clock, nil)

	wo := createInProgressWorkOrder(t, svc, "c1")

	// Request more than available stock: rejected atomically.
	_, err := svc.RequisitionParts(wo.ID, []domain.PartUsage{{SKU: "P1", Qty: 99}})
	if !errors.Is(err, domain.ErrInsufficientStock) {
		t.Fatalf("err = %v, want ErrInsufficientStock", err)
	}

	parts := svc.store.ListParts()
	assertEqual(t, parts[0].Stock, 5)

	// A valid requisition deducts stock and attaches the parts.
	updated, err := svc.RequisitionParts(wo.ID, []domain.PartUsage{{SKU: "P1", Qty: 2}})
	mustOK(t, err)
	assertEqual(t, len(updated.PartsUsed), 1)
	assertEqual(t, svc.store.ListParts()[0].Stock, 3)
}

func TestGridOpRequiresDualConfirmation(t *testing.T) {
	clock := newFakeClock()
	svc := newTestService(t, clock, nil)

	g, err := svc.InitiateGridOp(domain.GridOpBlackStart, "c1", "dispatch-1")
	mustOK(t, err)

	// Cannot execute before dual confirmation.
	if _, err := svc.ExecuteGridOp(g.ID); !errors.Is(err, domain.ErrDoubleConfirm) {
		t.Fatalf("err = %v, want ErrDoubleConfirm", err)
	}

	_, err = svc.ConfirmGridOp(g.ID, domain.ConfirmRoleDispatch, "dispatch-1")
	mustOK(t, err)
	_, err = svc.ConfirmGridOp(g.ID, domain.ConfirmRoleStation, "station-1")
	mustOK(t, err)

	executed, err := svc.ExecuteGridOp(g.ID)
	mustOK(t, err)
	assertEqual(t, executed.State, domain.GridOpExecuted)
}

func TestCheckSLARecordsAndDeduplicatesViolations(t *testing.T) {
	clock := newFakeClock()
	svc := newTestService(t, clock, nil)

	// Abnormal reading left unreported past the 30-minute SLA.
	task := seedInProgressTask(t, svc, "c1", "insp-1")
	_, err := svc.SubmitReading(task.ID, domain.Reading{Temperature: 50, Voltage: 50, SOC: 60, RecordedAt: clock.Now()})
	mustOK(t, err)
	clock.advance(domain.HighTempReportSLA + time.Minute)

	found := svc.CheckSLA()
	assertEqual(t, len(found), 1)
	assertEqual(t, found[0].EntityID, task.ID)

	// A second pass must not duplicate the violation.
	found = svc.CheckSLA()
	assertEqual(t, len(found), 0)
	assertEqual(t, len(svc.ListViolations()), 1)
}

func TestCheckSLABlackStartResponseOverdue(t *testing.T) {
	clock := newFakeClock()
	svc := newTestService(t, clock, nil)

	task := seedInProgressTask(t, svc, "c1", "insp-1")
	_, err := svc.SubmitReading(task.ID, domain.Reading{Temperature: 50, Voltage: 50, SOC: 60, RecordedAt: clock.Now()})
	mustOK(t, err)

	wo, _, err := svc.ReportAbnormal(task.ID, "overheating", true)
	mustOK(t, err)
	// Advance past the 2-hour response SLA without acceptance.
	clock.advance(domain.BlackStartResponseSLA + time.Minute)

	found := svc.CheckSLA()
	var woViolation *domain.SLAViolation
	for i := range found {
		if found[i].EntityID == wo.ID {
			woViolation = &found[i]
		}
	}
	if woViolation == nil {
		t.Fatalf("expected a work-order SLA violation, got %v", found)
	}
}

func TestRetryFailedDispatchesHonoursAttemptLimit(t *testing.T) {
	clock := newFakeClock()
	notifier := &failingNotifier{}
	svc := newTestService(t, clock, notifier)

	task := seedInProgressTask(t, svc, "c1", "insp-1")
	_, err := svc.SubmitReading(task.ID, domain.Reading{Temperature: 50, Voltage: 50, SOC: 60, RecordedAt: clock.Now()})
	mustOK(t, err)
	wo, _, err := svc.ReportAbnormal(task.ID, "overheating", false)
	mustOK(t, err)

	// Initial dispatch fails immediately.
	_, err = svc.DispatchWorkOrder(context.Background(), wo.ID, "leader-1")
	if err == nil {
		t.Fatal("expected dispatch to fail")
	}
	stored, _ := svc.store.GetWorkOrder(wo.ID)
	assertEqual(t, stored.State, domain.WorkOrderFailed)
	assertEqual(t, stored.DispatchAttempts, 1)

	// Retries keep failing until the attempt budget is exhausted.
	svc.RetryFailedDispatches(context.Background())
	stored, _ = svc.store.GetWorkOrder(wo.ID)
	assertEqual(t, stored.DispatchAttempts, 2)

	svc.RetryFailedDispatches(context.Background())
	stored, _ = svc.store.GetWorkOrder(wo.ID)
	assertEqual(t, stored.DispatchAttempts, domain.MaxDispatchAttempts)

	// Once the budget is exhausted, retries no longer re-dispatch.
	before := notifier.calls
	retried := svc.RetryFailedDispatches(context.Background())
	assertEqual(t, len(retried), 0)
	assertEqual(t, notifier.calls, before)
}

// seedInProgressTask creates and starts an in-progress inspection task.
func seedInProgressTask(t *testing.T, svc *Service, cabinID, inspectorID string) domain.InspectionTask {
	t.Helper()
	_, err := svc.CreateInspection(cabinID)
	mustOK(t, err)
	claimed, err := svc.ClaimOrReassign(cabinID, inspectorID)
	mustOK(t, err)
	started, err := svc.StartInspection(claimed.ID)
	mustOK(t, err)
	return started
}

// createInProgressWorkOrder builds a work order up to the in_progress state.
func createInProgressWorkOrder(t *testing.T, svc *Service, cabinID string) domain.WorkOrder {
	t.Helper()
	task := seedInProgressTask(t, svc, cabinID, "insp-1")
	_, err := svc.SubmitReading(task.ID, domain.Reading{Temperature: 50, Voltage: 50, SOC: 60, RecordedAt: svc.now()})
	mustOK(t, err)
	wo, _, err := svc.ReportAbnormal(task.ID, "overheating", false)
	mustOK(t, err)
	_, err = svc.DispatchWorkOrder(context.Background(), wo.ID, "leader-1")
	mustOK(t, err)
	_, err = svc.AcceptWorkOrder(wo.ID, "leader-1")
	mustOK(t, err)
	_, err = svc.AssignEngineer(wo.ID, "eng-1")
	mustOK(t, err)
	stored, _ := svc.store.GetWorkOrder(wo.ID)
	return stored
}

func assertEqual[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}
