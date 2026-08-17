package domain

import "time"

// WorkOrderState is the lifecycle state of a maintenance work order.
type WorkOrderState string

const (
	WorkOrderCreated    WorkOrderState = "created"
	WorkOrderDispatched WorkOrderState = "dispatched"
	WorkOrderAccepted   WorkOrderState = "accepted"
	WorkOrderInProgress WorkOrderState = "in_progress"
	WorkOrderCompleted  WorkOrderState = "completed"
	WorkOrderFailed     WorkOrderState = "dispatch_failed"
)

// WorkOrderPriority distinguishes normal defects from black-start-critical ones.
type WorkOrderPriority string

const (
	PriorityNormal     WorkOrderPriority = "normal"
	PriorityBlackStart WorkOrderPriority = "black_start"
)

// SLA and retry tuning constants.
const (
	BlackStartResponseSLA = 2 * time.Hour
	MaxDispatchAttempts   = 3
)

// PartUsage captures a spare part line item consumed by a repair.
type PartUsage struct {
	SKU string `json:"sku"`
	Qty int    `json:"qty"`
}

// WorkOrder is a maintenance order generated from an abnormal inspection
// report and routed to the operations shift leader.
type WorkOrder struct {
	ID               string            `json:"id"`
	CabinID          string            `json:"cabin_id"`
	SourceTaskID     string            `json:"source_task_id"`
	Description      string            `json:"description"`
	Priority         WorkOrderPriority `json:"priority"`
	State            WorkOrderState    `json:"state"`
	ShiftLeaderID    string            `json:"shift_leader_id"`
	EngineerID       string            `json:"engineer_id"`
	PartsUsed        []PartUsage       `json:"parts_used"`
	CreatedAt        time.Time         `json:"created_at"`
	ResponseDueAt    time.Time         `json:"response_due_at"`
	RespondedAt      *time.Time        `json:"responded_at,omitempty"`
	CompletedAt      *time.Time        `json:"completed_at,omitempty"`
	DispatchAttempts int               `json:"dispatch_attempts"`
	DispatchedTo     string            `json:"dispatched_to"`
	LastDispatchErr  string            `json:"last_dispatch_error,omitempty"`
	Version          int               `json:"version"`
}

// Dispatch records an attempt to notify the shift leader.
func (w *WorkOrder) Dispatch(now time.Time, leaderID string) error {
	if w.State != WorkOrderCreated && w.State != WorkOrderFailed {
		return ErrInvalidState
	}
	w.State = WorkOrderDispatched
	w.DispatchedTo = leaderID
	w.DispatchAttempts++
	w.Version++
	return nil
}

// MarkDispatchFailed records a failed notification attempt and reverts to a
// retryable state.
func (w *WorkOrder) MarkDispatchFailed(reason string) {
	w.State = WorkOrderFailed
	w.LastDispatchErr = reason
	w.Version++
}

// Accept records the shift leader acknowledging the order within its SLA.
func (w *WorkOrder) Accept(now time.Time, leaderID string) error {
	if w.State != WorkOrderDispatched {
		return ErrInvalidState
	}
	w.State = WorkOrderAccepted
	w.ShiftLeaderID = leaderID
	w.RespondedAt = ptrTime(now)
	w.Version++
	return nil
}

// AssignEngineer commits a repair engineer and starts the work.
func (w *WorkOrder) AssignEngineer(engineerID string) error {
	if w.State != WorkOrderAccepted {
		return ErrInvalidState
	}
	w.EngineerID = engineerID
	w.State = WorkOrderInProgress
	w.Version++
	return nil
}

// UseParts records consumed spare parts.
func (w *WorkOrder) UseParts(parts []PartUsage) {
	w.PartsUsed = append(w.PartsUsed, parts...)
	w.Version++
}

// Complete finalises the repair.
func (w *WorkOrder) Complete(now time.Time) error {
	if w.State != WorkOrderInProgress {
		return ErrInvalidState
	}
	w.State = WorkOrderCompleted
	w.CompletedAt = ptrTime(now)
	w.Version++
	return nil
}

// IsBlackStart reports whether the order carries the black-start SLA.
func (w *WorkOrder) IsBlackStart() bool {
	return w.Priority == PriorityBlackStart
}

// ResponseOverdue reports whether the order has breached its response SLA.
func (w *WorkOrder) ResponseOverdue(now time.Time) bool {
	if w.RespondedAt != nil || w.ResponseDueAt.IsZero() {
		return false
	}
	return now.After(w.ResponseDueAt)
}

// CanRetryDispatch reports whether the order may be re-dispatched.
func (w *WorkOrder) CanRetryDispatch(maxAttempts int) bool {
	return w.State == WorkOrderFailed && w.DispatchAttempts < maxAttempts
}

// SLAViolation is a recorded breach of an operational SLA.
type SLAViolation struct {
	ID         string    `json:"id"`
	EntityID   string    `json:"entity_id"`
	EntityType string    `json:"entity_type"`
	Reason     string    `json:"reason"`
	DetectedAt time.Time `json:"detected_at"`
}
