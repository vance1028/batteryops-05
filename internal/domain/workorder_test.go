package domain

import (
	"testing"
	"time"
)

func newBlackStartOrder() *WorkOrder {
	due := time.Date(2026, 8, 16, 12, 0, 0, 0, time.UTC)
	return &WorkOrder{
		Priority:      PriorityBlackStart,
		State:         WorkOrderCreated,
		CreatedAt:     due.Add(-2 * time.Hour),
		ResponseDueAt: due,
	}
}

func TestWorkOrderLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	w := &WorkOrder{State: WorkOrderCreated}

	// Dispatching moves the order out of the created state and counts the attempt.
	mustOK(t, w.Dispatch(now, "leader-1"))
	assertEqual(t, w.State, WorkOrderDispatched)
	assertEqual(t, w.DispatchedTo, "leader-1")
	assertEqual(t, w.DispatchAttempts, 1)

	// Dispatching again from the dispatched state is not allowed.
	mustErr(t, w.Dispatch(now, "leader-1"))

	mustOK(t, w.Accept(now, "leader-1"))
	assertEqual(t, w.State, WorkOrderAccepted)
	assertEqual(t, w.ShiftLeaderID, "leader-1")
	if w.RespondedAt == nil {
		t.Fatal("RespondedAt not set")
	}

	mustOK(t, w.AssignEngineer("eng-1"))
	assertEqual(t, w.State, WorkOrderInProgress)
	assertEqual(t, w.EngineerID, "eng-1")

	w.UseParts([]PartUsage{{SKU: "P1", Qty: 2}})
	assertEqual(t, len(w.PartsUsed), 1)

	mustOK(t, w.Complete(now))
	assertEqual(t, w.State, WorkOrderCompleted)
	if w.CompletedAt == nil {
		t.Fatal("CompletedAt not set")
	}

	// Completing twice is not allowed.
	mustErr(t, w.Complete(now))
}

func TestWorkOrderDispatchRetry(t *testing.T) {
	w := &WorkOrder{State: WorkOrderCreated}
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)

	// A fresh order is not retryable: it has not failed yet.
	assertEqual(t, w.CanRetryDispatch(MaxDispatchAttempts), false)

	mustOK(t, w.Dispatch(now, "leader-1"))
	w.MarkDispatchFailed("network down")
	assertEqual(t, w.State, WorkOrderFailed)
	assertEqual(t, w.LastDispatchErr, "network down")

	// After one failed attempt it can still be retried.
	assertEqual(t, w.CanRetryDispatch(MaxDispatchAttempts), true)

	// Exhaust the retry budget.
	for w.DispatchAttempts < MaxDispatchAttempts {
		_ = w.Dispatch(now, "leader-1")
		w.MarkDispatchFailed("still down")
	}
	assertEqual(t, w.CanRetryDispatch(MaxDispatchAttempts), false)
}

func TestWorkOrderResponseSLA(t *testing.T) {
	w := newBlackStartOrder()
	assertEqual(t, w.IsBlackStart(), true)

	// Before the due time and unacknowledged: not yet overdue.
	assertEqual(t, w.ResponseOverdue(w.ResponseDueAt.Add(-time.Minute)), false)

	// After the due time and still unacknowledged: overdue.
	assertEqual(t, w.ResponseOverdue(w.ResponseDueAt.Add(time.Minute)), true)

	// Once dispatched and acknowledged, the order is no longer overdue.
	mustOK(t, w.Dispatch(w.ResponseDueAt.Add(-time.Hour), "leader-1"))
	mustOK(t, w.Accept(w.ResponseDueAt.Add(-time.Hour), "leader-1"))
	assertEqual(t, w.ResponseOverdue(w.ResponseDueAt.Add(time.Hour)), false)
}

func TestWorkOrderAcceptFromWrongStateFails(t *testing.T) {
	w := &WorkOrder{State: WorkOrderCreated}
	mustErr(t, w.Accept(time.Now(), "leader-1"))
}
