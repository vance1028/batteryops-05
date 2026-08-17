package domain

import "time"

// CabinState represents the operational state of an energy-storage battery cabin.
type CabinState string

const (
	CabinStateIdle       CabinState = "idle"
	CabinStateInspecting CabinState = "inspecting"
	CabinStateRepairing  CabinState = "repairing"
)

// BatteryCabin is a physical battery container that inspectors examine and
// repair engineers service.
type BatteryCabin struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	StationID  string     `json:"station_id"`
	AdjacentID string     `json:"adjacent_id"`
	State      CabinState `json:"state"`
	Version    int        `json:"version"`
	CreatedAt  time.Time  `json:"created_at"`
}

// CanInspect reports whether a fresh inspection may be claimed for the cabin.
func (c BatteryCabin) CanInspect() bool {
	return c.State == CabinStateIdle || c.State == CabinStateInspecting
}

// IsRepairing reports whether the cabin is under repair, in which case newly
// triggered inspections must be created in the suspended state.
func (c BatteryCabin) IsRepairing() bool {
	return c.State == CabinStateRepairing
}
