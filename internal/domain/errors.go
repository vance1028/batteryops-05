package domain

import "errors"

// Sentinel errors shared across the domain. Callers use errors.Is to map them
// to HTTP status codes and to drive concurrency and recovery decisions.
var (
	ErrNotFound          = errors.New("not found")
	ErrConflict          = errors.New("conflict")
	ErrInvalidState      = errors.New("invalid state transition")
	ErrInsufficientStock = errors.New("insufficient stock")
	ErrDoubleConfirm     = errors.New("double confirmation required")
	ErrAlreadyClaimed    = errors.New("already claimed")
	ErrSLAViolated       = errors.New("sla violated")
	ErrUnassigned        = errors.New("no adjacent cabin available for reassignment")
	ErrVersionMismatch   = errors.New("version mismatch")
)
