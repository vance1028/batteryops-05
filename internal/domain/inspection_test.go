package domain

import (
	"testing"
	"time"
)

func TestInspectionLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	task := InspectionTask{State: InspectionPending}

	mustOK(t, task.Claim("insp-1", now))
	assertEqual(t, task.State, InspectionClaimed)
	assertEqual(t, task.InspectorID, "insp-1")
	if task.ClaimedAt == nil {
		t.Fatal("ClaimedAt not set")
	}

	// Claiming again from the claimed state is not allowed.
	mustErr(t, task.Claim("insp-2", now))

	mustOK(t, task.Start(now))
	assertEqual(t, task.State, InspectionInProgress)

	// A normal reading within thresholds does not flag the task.
	mustOK(t, task.AddReading(Reading{Temperature: 30, Voltage: 52.4, SOC: 80, RecordedAt: now}))
	assertEqual(t, task.Abnormal, false)
	assertEqual(t, len(task.Readings), 1)

	mustOK(t, task.Complete(now))
	assertEqual(t, task.State, InspectionCompleted)
	if task.CompletedAt == nil {
		t.Fatal("CompletedAt not set")
	}

	// Completing twice is an invalid transition.
	mustErr(t, task.Complete(now))
}

func TestInspectionAbnormalFlagsAndSLA(t *testing.T) {
	abnormalAt := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	task := InspectionTask{State: InspectionInProgress}

	// A reading above HighTempCelsius (45) flags the abnormal condition.
	mustOK(t, task.AddReading(Reading{Temperature: HighTempCelsius + 1, Voltage: 50, SOC: 70, RecordedAt: abnormalAt}))
	assertEqual(t, task.Abnormal, true)
	if task.AbnormalAt == nil || !task.AbnormalAt.Equal(abnormalAt) {
		t.Fatalf("AbnormalAt = %v, want %v", task.AbnormalAt, abnormalAt)
	}

	// The report deadline is the first abnormal reading + 30 minutes.
	wantDeadline := abnormalAt.Add(HighTempReportSLA)
	assertEqual(t, task.ReportSLADeadline(), wantDeadline)

	// One minute before the deadline: not overdue.
	assertEqual(t, task.ReportOverdue(wantDeadline.Add(-time.Minute)), false)

	// One minute after the deadline, still unreported: overdue.
	assertEqual(t, task.ReportOverdue(wantDeadline.Add(time.Minute)), true)

	// Reporting on time clears the overdue condition.
	task.MarkReported(wantDeadline.Add(-time.Second))
	assertEqual(t, task.ReportOverdue(wantDeadline.Add(time.Hour)), false)
}

func TestInspectionSuspendResume(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)

	inProgress := InspectionTask{State: InspectionInProgress}
	mustOK(t, inProgress.Suspend(now))
	assertEqual(t, inProgress.State, InspectionSuspended)

	// Suspending an already-suspended task is a no-op.
	mustOK(t, inProgress.Suspend(now))

	mustOK(t, inProgress.Resume(now))
	assertEqual(t, inProgress.State, InspectionInProgress)

	// Resuming a non-suspended task fails.
	mustErr(t, inProgress.Resume(now))

	// A completed task cannot be suspended.
	completed := InspectionTask{State: InspectionCompleted}
	mustErr(t, completed.Suspend(now))
}

func TestInspectionAddReadingGuardsState(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)

	// A pending task cannot accept readings.
	pending := InspectionTask{State: InspectionPending}
	mustErr(t, pending.AddReading(Reading{Temperature: 40, RecordedAt: now}))

	// A claimed task may accept readings.
	claimed := InspectionTask{State: InspectionClaimed}
	mustOK(t, claimed.AddReading(Reading{Temperature: 40, RecordedAt: now}))

	// A completed task cannot.
	completed := InspectionTask{State: InspectionCompleted}
	mustErr(t, completed.AddReading(Reading{Temperature: 40, RecordedAt: now}))
}
