package model

import "time"

// Alert types. See docs/spec/07-alerts-control.md.
const (
	AlertBatteryEmpty    = "battery_empty"
	AlertSOCBelowMinimum = "soc_below_minimum"
	AlertProfileBlocked  = "profile_blocked"
	AlertCurtailment     = "curtailment"
	AlertStaleData       = "stale_data"
	AlertPluginError     = "plugin_error"
)

// Severities, in increasing order.
const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// SeverityRank returns 0 for info, 1 for warning, 2 for critical, -1 if unknown.
func SeverityRank(s string) int {
	switch s {
	case SeverityInfo:
		return 0
	case SeverityWarning:
		return 1
	case SeverityCritical:
		return 2
	}
	return -1
}

// DefaultSeverity returns the default severity of an alert type.
func DefaultSeverity(alertType string) string {
	switch alertType {
	case AlertBatteryEmpty:
		return SeverityCritical
	case AlertSOCBelowMinimum, AlertStaleData, AlertPluginError:
		return SeverityWarning
	default:
		return SeverityInfo
	}
}

// IsForecastAlert reports whether the type comes from forecast events.
func IsForecastAlert(alertType string) bool {
	switch alertType {
	case AlertBatteryEmpty, AlertSOCBelowMinimum, AlertProfileBlocked, AlertCurtailment:
		return true
	}
	return false
}

// Alert states.
const (
	AlertStateActive   = "active"
	AlertStateResolved = "resolved"
)

// Alert is one row of the alerts table.
type Alert struct {
	ID           string     `json:"id"`
	Key          string     `json:"key"`
	PowerPlantID string     `json:"power_plant_id"` // "" for plugin_error
	Type         string     `json:"type"`
	Severity     string     `json:"severity"`
	SubjectID    string     `json:"subject_id"`
	LocalDay     string     `json:"local_day"`
	State        string     `json:"state"`
	Expired      bool       `json:"expired"`
	Title        string     `json:"title"`
	Message      string     `json:"message"`
	EventTime    *time.Time `json:"event_time"`
	FirstSeenAt  time.Time  `json:"first_seen_at"`
	LastSeenAt   time.Time  `json:"last_seen_at"`
	ActivatedAt  time.Time  `json:"activated_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`
}

// AlertRule selects which alerts are sent where.
type AlertRule struct {
	ID                string   `json:"id"`
	Types             []string `json:"types"`
	MinSeverity       string   `json:"min_severity"`
	LeadTimeHours     int      `json:"lead_time_hours"`
	PluginInstanceIDs []string `json:"plugin_instance_ids"`
}

// AlertDelivery is one row of alert_deliveries.
type AlertDelivery struct {
	AlertID          string     `json:"alert_id"`
	PluginInstanceID string     `json:"plugin_instance_id"`
	State            string     `json:"state"`  // active | resolved
	Status           string     `json:"status"` // pending | sent | failed | skipped
	ActivatedAt      time.Time  `json:"activated_at"`
	Attempts         int        `json:"attempts"`
	NextAttemptAt    time.Time  `json:"next_attempt_at"`
	LastError        string     `json:"last_error"`
	SentAt           *time.Time `json:"sent_at"`
}

// NamedRef is an {id, name} pair used in plugin payloads.
type NamedRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AlertMessage is the object passed to an alert plugin's send().
type AlertMessage struct {
	ID         string     `json:"id"`
	Type       string     `json:"type"`
	Severity   string     `json:"severity"`
	State      string     `json:"state"`
	PowerPlant *NamedRef  `json:"power_plant"`
	EventTime  *time.Time `json:"event_time"`
	Subject    *NamedRef  `json:"subject"`
	Title      string     `json:"title"`
	Message    string     `json:"message"`
	URL        string     `json:"url"`
	Test       bool       `json:"test"`
}
