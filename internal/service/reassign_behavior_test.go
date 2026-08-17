package service

import (
	"fmt"
	"testing"
	"time"

	"batteryops/internal/domain"
	"batteryops/internal/store"
)

// The store is guarded by a single sync.RWMutex: View takes the read lock and
// Mutate takes the write lock. A goroutine that already holds the read lock and
// then asks for the write lock is not upgrading anything - Go's RWMutex has no
// upgrade path, so that goroutine waits for itself and never comes back, and the
// read lock it is still holding keeps every later writer out too. These tests
// therefore assert both halves: the reassignment answers, and the store is still
// usable afterwards.

// patience is how long one call gets before the test calls it stuck.
const patience = 2 * time.Second

// took runs work on another goroutine and waits for it here, so that an
// assertion is only ever made from the test's own goroutine. A crash on the
// other goroutine is carried back rather than taking the test binary down.
//
// Each call waits on its own rather than short-circuiting once something has
// already hung: every test here builds its own store, so a call that never
// returns says nothing about the next test, and the two controls below have to be
// able to pass while the others do not.
func took[T any](t *testing.T, what string, work func() T) T {
	t.Helper()
	var zero T
	done := make(chan T, 1)
	died := make(chan string, 1)
	go func() {
		defer func() {
			if it := recover(); it != nil {
				died <- fmt.Sprintf("%v", it)
			}
		}()
		done <- work()
	}()
	select {
	case got := <-done:
		return got
	case it := <-died:
		t.Fatalf("%s: panicked: %s", what, it)
		return zero
	case <-time.After(patience):
		t.Fatalf("%s: still had not returned after %s", what, patience)
		return zero
	}
}

// claimed is what one claim attempt produced.
type claimed struct {
	task domain.InspectionTask
	err  error
}

// claim runs one claim with the watchdog watching.
func claim(t *testing.T, svc *Service, cabinID, inspectorID string) claimed {
	t.Helper()
	what := fmt.Sprintf("ClaimOrReassign(%s, %s)", cabinID, inspectorID)
	return took(t, what, func() claimed {
		task, err := svc.ClaimOrReassign(cabinID, inspectorID)
		return claimed{task: task, err: err}
	})
}

func TestReassignHandsTheSecondInspectorTheAdjacentCabin(t *testing.T) {
	svc := newTestService(t, newFakeClock(), nil)
	_, err := svc.CreateInspection("c1")
	mustOK(t, err)
	_, err = svc.CreateInspection("c2")
	mustOK(t, err)

	first := claim(t, svc, "c1", "insp-A")
	mustOK(t, first.err)
	assertEqual(t, first.task.CabinID, "c1")

	second := claim(t, svc, "c1", "insp-B")
	mustOK(t, second.err)
	assertEqual(t, second.task.CabinID, "c2")
	assertEqual(t, second.task.InspectorID, "insp-B")
}

func TestReassignWorksWhicheverCabinIsContested(t *testing.T) {
	for _, pair := range [][2]string{{"c1", "c2"}, {"c2", "c1"}} {
		svc := newTestService(t, newFakeClock(), nil)
		_, err := svc.CreateInspection("c1")
		mustOK(t, err)
		_, err = svc.CreateInspection("c2")
		mustOK(t, err)

		first := claim(t, svc, pair[0], "insp-A")
		mustOK(t, first.err)
		assertEqual(t, first.task.CabinID, pair[0])

		second := claim(t, svc, pair[0], "insp-B")
		mustOK(t, second.err)
		if got := second.task.CabinID; got != pair[1] {
			t.Fatalf("contested %s: reassigned to %s, want %s", pair[0], got, pair[1])
		}
	}
}

// The sharpest assertion for a lock that was taken and never given back: after a
// reassignment the store still has to serve reads and writes.
func TestReassignLeavesTheStoreUsableAfterwards(t *testing.T) {
	svc := newTestService(t, newFakeClock(), nil)
	_, err := svc.CreateInspection("c1")
	mustOK(t, err)
	_, err = svc.CreateInspection("c2")
	mustOK(t, err)

	mustOK(t, claim(t, svc, "c1", "insp-A").err)
	mustOK(t, claim(t, svc, "c1", "insp-B").err)

	// A read.
	cabins := took(t, "ListCabins after reassignment", func() []domain.BatteryCabin {
		return svc.ListCabins()
	})
	assertEqual(t, len(cabins), 2)

	// And a write.
	created := took(t, "CreateInspection after reassignment", func() claimed {
		task, err := svc.CreateInspection("c1")
		return claimed{task: task, err: err}
	})
	mustOK(t, created.err)
	if created.task.ID == "" {
		t.Fatalf("no task created after the reassignment: %+v", created.task)
	}
}

// A reassignment that has to give up must give up promptly rather than hang: the
// contested cabin has no neighbour to move the caller to.
func TestReassignWithNoNeighbourReportsUnassigned(t *testing.T) {
	svc := New(store.New(store.Seed{
		Cabins: []domain.BatteryCabin{
			{ID: "solo", Name: "Lone Cabin", StationID: "s9", State: domain.CabinStateIdle},
		},
		Parts: []domain.SparePart{{SKU: "P1", Name: "Part 1", Stock: 1}},
	}), newFakeClock(), nil, Config{})

	_, err := svc.CreateInspection("solo")
	mustOK(t, err)
	mustOK(t, claim(t, svc, "solo", "insp-A").err)

	second := claim(t, svc, "solo", "insp-B")
	if second.err == nil {
		t.Fatalf("a cabin with no neighbour must not hand out a second claim: %+v", second.task)
	}
	// Whichever way it is reported, the store must still answer afterwards.
	cabins := took(t, "ListCabins after a refused reassignment", func() []domain.BatteryCabin {
		return svc.ListCabins()
	})
	assertEqual(t, len(cabins), 1)
}

// This one passes on both sides: with no conflict there is no reassignment, so
// the path under test is never entered. It is the control.
func TestReassignIsNotEnteredWithoutAConflict(t *testing.T) {
	svc := newTestService(t, newFakeClock(), nil)
	_, err := svc.CreateInspection("c1")
	mustOK(t, err)

	first := claim(t, svc, "c1", "insp-A")
	mustOK(t, first.err)
	assertEqual(t, first.task.CabinID, "c1")

	// The same inspector claiming again gets the same task back, still no
	// reassignment.
	again := claim(t, svc, "c1", "insp-A")
	mustOK(t, again.err)
	assertEqual(t, again.task.CabinID, "c1")
	assertEqual(t, again.task.ID, first.task.ID)
}
