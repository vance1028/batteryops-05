package domain

import "time"

// InspectionState is the lifecycle state of an inspection task.
type InspectionState string

const (
	InspectionPending    InspectionState = "pending"
	InspectionClaimed    InspectionState = "claimed"
	InspectionInProgress InspectionState = "in_progress"
	InspectionSuspended  InspectionState = "suspended"
	InspectionCompleted  InspectionState = "completed"
)

// Reading limits that drive escalation rules.
const (
	HighTempCelsius   = 45.0
	HighTempReportSLA = 30 * time.Minute
)

// Reading is a single measurement captured by an inspector at the cabin.
type Reading struct {
	Temperature float64   `json:"temperature"` // degrees Celsius
	Voltage     float64   `json:"voltage"`     // volts
	SOC         float64   `json:"soc"`         // state of charge, percent
	RecordedAt  time.Time `json:"recorded_at"`
}

// IsAbnormal reports whether the reading breaches the high-temperature rule.
func (r Reading) IsAbnormal() bool {
	return r.Temperature > HighTempCelsius
}

// InspectionTask is a unit of daily inspection work against one cabin.
type InspectionTask struct {
	ID          string          `json:"id"`
	CabinID     string          `json:"cabin_id"`
	InspectorID string          `json:"inspector_id"`
	State       InspectionState `json:"state"`
	Readings    []Reading       `json:"readings"`
	WorkOrderID string          `json:"work_order_id,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	ClaimedAt   *time.Time      `json:"claimed_at,omitempty"`
	CompletedAt *time.Time      `json:"completed_at,omitempty"`
	SuspendedAt *time.Time      `json:"suspended_at,omitempty"`
	ResumedAt   *time.Time      `json:"resumed_at,omitempty"`
	Abnormal    bool            `json:"abnormal"`
	AbnormalAt  *time.Time      `json:"abnormal_at,omitempty"`
	ReportedAt  *time.Time      `json:"reported_at,omitempty"`
	Version     int             `json:"version"`
}

// Claim atomically assigns the task to an inspector.
func (t *InspectionTask) Claim(inspectorID string, now time.Time) error {
	if t.State != InspectionPending {
		return ErrInvalidState
	}
	t.State = InspectionClaimed
	t.InspectorID = inspectorID
	t.ClaimedAt = ptrTime(now)
	t.Version++
	return nil
}

// Start moves a claimed task into progress.
func (t *InspectionTask) Start(now time.Time) error {
	if t.State != InspectionClaimed {
		return ErrInvalidState
	}
	t.State = InspectionInProgress
	t.Version++
	return nil
}

// Suspend parks an in-flight inspection while the cabin is under repair.
func (t *InspectionTask) Suspend(now time.Time) error {
	switch t.State {
	case InspectionClaimed, InspectionInProgress:
		t.State = InspectionSuspended
		t.SuspendedAt = ptrTime(now)
		t.Version++
		return nil
	case InspectionSuspended:
		return nil
	}
	return ErrInvalidState
}

// Resume lifts a suspension so re-inspection can proceed.
func (t *InspectionTask) Resume(now time.Time) error {
	if t.State != InspectionSuspended {
		return ErrInvalidState
	}
	t.State = InspectionInProgress
	t.ResumedAt = ptrTime(now)
	t.Version++
	return nil
}

// AddReading records a measurement and flags abnormal temperature.
func (t *InspectionTask) AddReading(r Reading) error {
	if t.State != InspectionInProgress && t.State != InspectionClaimed {
		return ErrInvalidState
	}
	t.Readings = append(t.Readings, r)
	if r.IsAbnormal() {
		t.Abnormal = true
		if t.AbnormalAt == nil {
			t.AbnormalAt = ptrTime(r.RecordedAt)
		}
	}
	t.Version++
	return nil
}

// MarkReported records that the inspector escalated the abnormal reading.
func (t *InspectionTask) MarkReported(now time.Time) {
	t.ReportedAt = ptrTime(now)
	t.Version++
}

// Complete finalises a normal inspection.
func (t *InspectionTask) Complete(now time.Time) error {
	if t.State != InspectionInProgress {
		return ErrInvalidState
	}
	t.State = InspectionCompleted
	t.CompletedAt = ptrTime(now)
	t.Version++
	return nil
}

// ReportSLADeadline returns the time by which an abnormal reading must be
// reported, derived from the first abnormal reading timestamp.
func (t *InspectionTask) ReportSLADeadline() time.Time {
	if t.AbnormalAt == nil {
		return time.Time{}
	}
	return t.AbnormalAt.Add(HighTempReportSLA)
}

// ReportOverdue reports whether the abnormal reading has not been reported
// within the mandated SLA window.
func (t *InspectionTask) ReportOverdue(now time.Time) bool {
	if t.AbnormalAt == nil {
		return false
	}
	if t.ReportedAt != nil {
		return t.ReportedAt.After(t.ReportSLADeadline())
	}
	return now.After(t.ReportSLADeadline())
}

func ptrTime(t time.Time) *time.Time {
	return &t
}
