package alert

import (
	"fmt"
	"sort"
	"time"

	"solarview/internal/model"
)

// DefaultRule applies when a plant has no rules.
var DefaultRule = model.AlertRule{MinSeverity: model.SeverityWarning}

// ValidateRules checks alert rules (instance existence is checked by the API).
func ValidateRules(rules []model.AlertRule) model.ValidationErrors {
	errs := model.ValidationErrors{}
	for i, rule := range rules {
		for _, t := range rule.Types {
			if !model.KnownAlertType(t) {
				errs.Add(pathf("alert_rules[%d].types", i), "unknown alert type "+t)
			}
		}
		if rule.MinSeverity != "" && model.SeverityRank(rule.MinSeverity) < 0 {
			errs.Add(pathf("alert_rules[%d].min_severity", i), "must be info, warning or critical")
		}
		if rule.LeadTimeHours < 0 || rule.LeadTimeHours > 336 {
			errs.Add(pathf("alert_rules[%d].lead_time_hours", i), "must be 0 or between 1 and 336")
		}
	}
	return errs
}

// Matches reports whether rule selects alert at time now.
func Matches(rule model.AlertRule, a model.Alert, now time.Time) bool {
	if len(rule.Types) > 0 {
		found := false
		for _, t := range rule.Types {
			if t == a.Type {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	min := rule.MinSeverity
	if min == "" {
		min = model.SeverityWarning
	}
	if model.SeverityRank(a.Severity) < model.SeverityRank(min) {
		return false
	}
	if model.IsForecastAlert(a.Type) && rule.LeadTimeHours > 0 {
		if a.EventTime == nil || a.EventTime.Sub(now) > time.Duration(rule.LeadTimeHours)*time.Hour {
			return false
		}
	}
	return true
}

// Targets returns the union of instance IDs from all matching rules.
// allAlertInstances is used for rules with empty plugin_instance_ids.
func Targets(a model.Alert, rules []model.AlertRule, allAlertInstances []string, now time.Time) []string {
	if len(rules) == 0 {
		rules = []model.AlertRule{DefaultRule}
	}
	seen := map[string]bool{}
	for _, rule := range rules {
		if !Matches(rule, a, now) {
			continue
		}
		if len(rule.PluginInstanceIDs) == 0 {
			for _, id := range allAlertInstances {
				seen[id] = true
			}
			continue
		}
		for _, id := range rule.PluginInstanceIDs {
			seen[id] = true
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func pathf(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}
