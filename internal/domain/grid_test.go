package domain

import (
	"testing"
	"time"
)

func newGridOp() *GridOperation {
	return &GridOperation{
		Type:  GridOpBlackStart,
		State: GridOpInitiated,
	}
}

func TestGridOpDualConfirmation(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	g := newGridOp()

	// Executing before either confirmation is rejected.
	mustErr(t, g.Execute(now))
	assertEqual(t, g.IsDoubleConfirmed(), false)

	// First confirmation -> partial.
	mustOK(t, g.Confirm(ConfirmRoleDispatch, "dispatch-1", now))
	assertEqual(t, g.State, GridOpPartialConfirmed)
	assertEqual(t, g.IsDoubleConfirmed(), false)

	// Still cannot execute with a single confirmation.
	mustErr(t, g.Execute(now))

	// Second confirmation -> double confirmed.
	mustOK(t, g.Confirm(ConfirmRoleStation, "station-1", now))
	assertEqual(t, g.State, GridOpDoubleConfirmed)
	assertEqual(t, g.IsDoubleConfirmed(), true)

	// Now execution succeeds.
	mustOK(t, g.Execute(now))
	assertEqual(t, g.State, GridOpExecuted)
	if g.ExecutedAt == nil {
		t.Fatal("ExecutedAt not set")
	}

	// Confirming after execution is rejected.
	mustErr(t, g.Confirm(ConfirmRoleDispatch, "dispatch-2", now))
}

func TestGridOpAbort(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	g := newGridOp()

	mustOK(t, g.Abort(now))
	assertEqual(t, g.State, GridOpAborted)

	// An aborted operation cannot be executed.
	mustErr(t, g.Execute(now))

	// An executed operation cannot be aborted.
	executed := newGridOp()
	mustOK(t, executed.Confirm(ConfirmRoleDispatch, "d", now))
	mustOK(t, executed.Confirm(ConfirmRoleStation, "s", now))
	mustOK(t, executed.Execute(now))
	mustErr(t, executed.Abort(now))
}

func TestGridOpConfirmIdempotent(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	g := newGridOp()

	// Confirming the same role twice keeps a single confirmer and stays partial.
	mustOK(t, g.Confirm(ConfirmRoleDispatch, "dispatch-1", now))
	mustOK(t, g.Confirm(ConfirmRoleDispatch, "dispatch-1", now))
	assertEqual(t, g.DispatchConfirmer, "dispatch-1")
	assertEqual(t, g.State, GridOpPartialConfirmed)
}

func TestGridOpUnknownRoleRejected(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	g := newGridOp()
	mustErr(t, g.Confirm(ConfirmRole("bogus"), "x", now))
}
