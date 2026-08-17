package domain

import "time"

// GridOpType identifies the kind of grid operation.
type GridOpType string

const (
	GridOpBlackStart  GridOpType = "black_start"
	GridOpOffGrid     GridOpType = "off_grid"
	GridOpGridConnect GridOpType = "grid_connect"
)

// GridOpState is the lifecycle state of a grid operation.
type GridOpState string

const (
	GridOpInitiated        GridOpState = "initiated"
	GridOpPartialConfirmed GridOpState = "partial_confirmed"
	GridOpDoubleConfirmed  GridOpState = "double_confirmed"
	GridOpExecuted         GridOpState = "executed"
	GridOpAborted          GridOpState = "aborted"
)

// ConfirmRole identifies which duty station is confirming.
type ConfirmRole string

const (
	ConfirmRoleDispatch ConfirmRole = "dispatch"
	ConfirmRoleStation  ConfirmRole = "station"
)

// GridOperation models a black-start, off-grid, or grid-connection switch that
// requires dual confirmation before execution.
type GridOperation struct {
	ID                string      `json:"id"`
	Type              GridOpType  `json:"type"`
	CabinID           string      `json:"cabin_id"`
	InitiatedBy       string      `json:"initiated_by"`
	State             GridOpState `json:"state"`
	DispatchConfirmed bool        `json:"dispatch_confirmed"`
	StationConfirmed  bool        `json:"station_confirmed"`
	DispatchConfirmer string      `json:"dispatch_confirmer"`
	StationConfirmer  string      `json:"station_confirmer"`
	CreatedAt         time.Time   `json:"created_at"`
	ExecutedAt        *time.Time  `json:"executed_at,omitempty"`
	Version           int         `json:"version"`
}

// Confirm records a confirmation from one of the two required duty stations.
func (g *GridOperation) Confirm(role ConfirmRole, confirmerID string, now time.Time) error {
	if g.State == GridOpExecuted || g.State == GridOpAborted {
		return ErrInvalidState
	}
	switch role {
	case ConfirmRoleDispatch:
		if g.DispatchConfirmed {
			return nil
		}
		g.DispatchConfirmed = true
		g.DispatchConfirmer = confirmerID
	case ConfirmRoleStation:
		if g.StationConfirmed {
			return nil
		}
		g.StationConfirmed = true
		g.StationConfirmer = confirmerID
	default:
		return ErrInvalidState
	}
	if g.DispatchConfirmed && g.StationConfirmed {
		g.State = GridOpDoubleConfirmed
	} else {
		g.State = GridOpPartialConfirmed
	}
	g.Version++
	return nil
}

// Execute performs the switch, permitted only after dual confirmation.
func (g *GridOperation) Execute(now time.Time) error {
	if g.State == GridOpExecuted {
		return nil
	}
	if !g.DispatchConfirmed || !g.StationConfirmed {
		return ErrDoubleConfirm
	}
	g.State = GridOpExecuted
	g.ExecutedAt = ptrTime(now)
	g.Version++
	return nil
}

// Abort cancels a not-yet-executed operation.
func (g *GridOperation) Abort(now time.Time) error {
	if g.State == GridOpExecuted {
		return ErrInvalidState
	}
	g.State = GridOpAborted
	g.Version++
	return nil
}

// IsDoubleConfirmed reports whether both duty stations have confirmed.
func (g *GridOperation) IsDoubleConfirmed() bool {
	return g.DispatchConfirmed && g.StationConfirmed
}
