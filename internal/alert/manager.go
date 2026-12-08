// Package alert manages the alert lifecycle, rules and delivery.
// See docs/spec/07-alerts-control.md.
package alert

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/store"
)

// ResendInterval throttles re-sending a re-activated alert.
const ResendInterval = time.Hour

// RetryDelays are the waits after the 1st and 2nd failed delivery attempts.
var RetryDelays = []time.Duration{5 * time.Second, 30 * time.Second, 120 * time.Second}

// MaxAttempts is the number of delivery attempts before giving up.
const MaxAttempts = 3

// Sender sends an alert through a plugin instance. *plugin.Host implements it;
// tests use a fake.
type Sender interface {
	SendAlert(ctx context.Context, inst model.PluginInstance, msg model.AlertMessage) error
}

// Manager raises, resolves and dispatches alerts.
type Manager struct {
	Store   *store.Store
	Sender  Sender
	Log     *slog.Logger
	Now     func() time.Time
	BaseURL func() string // e.g. "http://localhost:8080"

	wake chan struct{}
}

// NewManager creates a Manager.
func NewManager(s *store.Store, sender Sender, log *slog.Logger) *Manager {
	return &Manager{Store: s, Sender: sender, Log: log, Now: time.Now, wake: make(chan struct{}, 1)}
}

// Key builds an alert identity key.
func Key(plantID, alertType, subjectID, localDay string) string {
	return plantID + "|" + alertType + "|" + subjectID + "|" + localDay
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

// ProcessForecast syncs forecast alerts with the forecast's events.
// Implements forecast.AlertProcessor.
func (m *Manager) ProcessForecast(ctx context.Context, plant model.PowerPlant, f model.Forecast) error {
	now := m.now()
	loc := plant.Location()
	today := now.In(loc).Format("2006-01-02")

	profiles, err := m.Store.ListProfiles(ctx, plant.ID)
	if err != nil {
		return err
	}
	profileNames := map[string]string{}
	for _, p := range profiles {
		profileNames[p.ID] = p.Name
	}

	desired := map[string]model.Event{}
	for _, ev := range f.Events {
		key := Key(plant.ID, ev.Type, ev.ProfileID, ev.LocalDay)
		if cur, ok := desired[key]; !ok || ev.Time.Before(cur.Time) {
			desired[key] = ev
		}
	}

	currentAlerts, err := m.Store.ListAlerts(ctx, plant.ID, model.AlertStateActive, 0)
	if err != nil {
		return err
	}
	current := make([]model.Alert, 0, len(currentAlerts))
	for _, a := range currentAlerts {
		if model.IsForecastAlert(a.Type) {
			current = append(current, a)
		}
	}

	keys := make([]string, 0, len(desired))
	for k := range desired {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		ev := desired[key]
		existing, ok, err := m.Store.GetAlertByKey(ctx, key)
		if err != nil {
			return err
		}
		severity := ev.Severity
		if severity == "" {
			severity = model.DefaultSeverity(ev.Type)
		}
		title := alertTitle(ev, plant, profileNames)
		if !ok {
			a := model.Alert{
				ID:           model.NewID(),
				Key:          key,
				PowerPlantID: plant.ID,
				Type:         ev.Type,
				Severity:     severity,
				SubjectID:    ev.ProfileID,
				LocalDay:     ev.LocalDay,
				State:        model.AlertStateActive,
				Title:        title,
				Message:      ev.Message,
				EventTime:    timePtr(ev.Time),
				FirstSeenAt:  now,
				LastSeenAt:   now,
				ActivatedAt:  now,
			}
			if err := m.Store.UpsertAlert(ctx, a); err != nil {
				return err
			}
			continue
		}
		existing.Severity = severity
		existing.Title = title
		existing.Message = ev.Message
		existing.EventTime = timePtr(ev.Time)
		existing.LastSeenAt = now
		if existing.State == model.AlertStateResolved {
			existing.State = model.AlertStateActive
			existing.ActivatedAt = now
			existing.ResolvedAt = nil
			existing.Expired = false
		}
		if err := m.Store.UpsertAlert(ctx, existing); err != nil {
			return err
		}
	}

	// Resolve alerts that disappeared, and expire ones whose day is past.
	for _, a := range current {
		if _, stillDesired := desired[a.Key]; !stillDesired {
			futureEvent := a.EventTime != nil && a.EventTime.After(now)
			if futureEvent || a.LocalDay >= today {
				a.State = model.AlertStateResolved
				a.ResolvedAt = timePtr(now)
				if err := m.Store.UpsertAlert(ctx, a); err != nil {
					return err
				}
				continue
			}
		}
		if a.LocalDay != "" && a.LocalDay < today {
			a.State = model.AlertStateResolved
			a.ResolvedAt = timePtr(now)
			a.Expired = true
			if err := m.Store.UpsertAlert(ctx, a); err != nil {
				return err
			}
		}
	}
	return m.dispatch(ctx)
}

// Raise raises (or refreshes) a system alert.
func (m *Manager) Raise(ctx context.Context, plantID, alertType, subjectID, title, message string) error {
	now := m.now()
	key := Key(plantID, alertType, subjectID, "")
	existing, ok, err := m.Store.GetAlertByKey(ctx, key)
	if err != nil {
		return err
	}
	if !ok {
		a := model.Alert{
			ID:           model.NewID(),
			Key:          key,
			PowerPlantID: plantID,
			Type:         alertType,
			Severity:     model.DefaultSeverity(alertType),
			SubjectID:    subjectID,
			State:        model.AlertStateActive,
			Title:        title,
			Message:      message,
			FirstSeenAt:  now,
			LastSeenAt:   now,
			ActivatedAt:  now,
		}
		if err := m.Store.UpsertAlert(ctx, a); err != nil {
			return err
		}
		return m.dispatch(ctx)
	}
	existing.Severity = model.DefaultSeverity(alertType)
	existing.Title = title
	existing.Message = message
	existing.LastSeenAt = now
	existing.Expired = false
	if existing.State == model.AlertStateResolved {
		existing.State = model.AlertStateActive
		existing.ActivatedAt = now
		existing.ResolvedAt = nil
	}
	if err := m.Store.UpsertAlert(ctx, existing); err != nil {
		return err
	}
	return m.dispatch(ctx)
}

// Resolve resolves a system alert if it is active.
func (m *Manager) Resolve(ctx context.Context, plantID, alertType, subjectID string) error {
	key := Key(plantID, alertType, subjectID, "")
	a, ok, err := m.Store.GetAlertByKey(ctx, key)
	if err != nil {
		return err
	}
	if !ok || a.State != model.AlertStateActive {
		return nil
	}
	a.State = model.AlertStateResolved
	a.ResolvedAt = timePtr(m.now())
	if err := m.Store.UpsertAlert(ctx, a); err != nil {
		return err
	}
	return m.dispatch(ctx)
}

// RaisePluginError implements plugin.AlertRaiser.
func (m *Manager) RaisePluginError(ctx context.Context, inst model.PluginInstance, message string) {
	if err := m.Raise(ctx, "", model.AlertPluginError, inst.ID,
		`Plugin "`+inst.Name+`" failing`, message); err != nil {
		m.Log.Error("raising plugin_error", "instance_id", inst.ID, "err", err)
	}
}

// ResolvePluginError implements plugin.AlertRaiser.
func (m *Manager) ResolvePluginError(ctx context.Context, inst model.PluginInstance) {
	if err := m.Resolve(ctx, "", model.AlertPluginError, inst.ID); err != nil {
		m.Log.Error("resolving plugin_error", "instance_id", inst.ID, "err", err)
	}
}

func alertTitle(ev model.Event, plant model.PowerPlant, profileNames map[string]string) string {
	loc := plant.Location()
	t := ev.Time.In(loc)
	profile := profileNames[ev.ProfileID]
	if profile == "" {
		profile = "Profile"
	}
	switch ev.Type {
	case model.AlertBatteryEmpty:
		return "Battery predicted empty " + t.Format("Mon 15:04")
	case model.AlertSOCBelowMinimum:
		return profile + " won't run " + t.Format("Mon")
	case model.AlertProfileBlocked:
		return profile + " blocked " + t.Format("Mon")
	case model.AlertCurtailment:
		return "Unused solar " + t.Format("Mon")
	default:
		return ev.Type
	}
}

func timePtr(t time.Time) *time.Time { return &t }

var _ plugin.AlertRaiser = (*Manager)(nil)
