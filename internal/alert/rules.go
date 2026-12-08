package alert

import (
	"time"

	"solarview/internal/model"
)

// DefaultRule applies when a plant has no rules.
var DefaultRule = model.AlertRule{MinSeverity: model.SeverityWarning}

// ValidateRules checks alert rules (instance existence is checked by the API).
func ValidateRules(rules []model.AlertRule) model.ValidationErrors {
	errs := model.ValidationErrors{}
	// TODO(M8): types known; min_severity valid; lead_time_hours 0 or 1-336.
	return errs
}

// Matches reports whether rule selects alert at time now.
func Matches(rule model.AlertRule, a model.Alert, now time.Time) bool {
	// TODO(M8): type match (empty = all), severity >= min, lead time for
	// forecast alerts.
	return false
}

// Targets returns the union of instance IDs from all matching rules.
// allAlertInstances is used for rules with empty plugin_instance_ids.
func Targets(a model.Alert, rules []model.AlertRule, allAlertInstances []string, now time.Time) []string {
	if len(rules) == 0 {
		rules = []model.AlertRule{DefaultRule}
	}
	// TODO(M8)
	return nil
}
