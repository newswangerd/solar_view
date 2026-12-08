package alert

import (
	"context"
	"time"

	"solarview/internal/model"
)

// WorkerInterval is how often the delivery worker polls for due deliveries.
const WorkerInterval = 30 * time.Second

// dispatch creates any missing delivery rows and wakes the worker.
// See docs/spec/07-alerts-control.md § Dispatch and delivery.
func (m *Manager) dispatch(ctx context.Context) error {
	now := m.now()
	instances, err := m.Store.ListPluginInstances(ctx, model.PluginTypeAlert)
	if err != nil {
		return err
	}
	allAlertInstances := make([]string, 0, len(instances))
	for _, inst := range instances {
		if inst.Runnable() {
			allAlertInstances = append(allAlertInstances, inst.ID)
		}
	}

	active, err := m.Store.ListAlerts(ctx, "", model.AlertStateActive, 0)
	if err != nil {
		return err
	}
	resolved, err := m.Store.ListAlerts(ctx, "", model.AlertStateResolved, 200)
	if err != nil {
		return err
	}

	for _, a := range active {
		deliveries, err := m.Store.ListDeliveries(ctx, a.ID)
		if err != nil {
			return err
		}
		targets := m.targets(ctx, a, allAlertInstances, now)
		for _, instanceID := range targets {
			if hasDelivery(deliveries, instanceID, model.AlertStateActive, a.ActivatedAt) {
				continue
			}
			status := "pending"
			if wasRecentlySent(deliveries, instanceID, a.ActivatedAt) {
				status = "skipped"
			}
			if err := m.Store.InsertDeliveryIfMissing(ctx, model.AlertDelivery{
				AlertID:          a.ID,
				PluginInstanceID: instanceID,
				State:            model.AlertStateActive,
				Status:           status,
				ActivatedAt:      a.ActivatedAt,
				NextAttemptAt:    now,
			}); err != nil {
				return err
			}
		}
	}

	for _, a := range resolved {
		if a.Expired || (a.Severity != model.SeverityWarning && a.Severity != model.SeverityCritical) {
			continue
		}
		deliveries, err := m.Store.ListDeliveries(ctx, a.ID)
		if err != nil {
			return err
		}
		for _, d := range deliveries {
			if d.State != model.AlertStateActive || d.Status != "sent" || !d.ActivatedAt.Equal(a.ActivatedAt) {
				continue
			}
			if hasDelivery(deliveries, d.PluginInstanceID, model.AlertStateResolved, a.ActivatedAt) {
				continue
			}
			if err := m.Store.InsertDeliveryIfMissing(ctx, model.AlertDelivery{
				AlertID:          a.ID,
				PluginInstanceID: d.PluginInstanceID,
				State:            model.AlertStateResolved,
				Status:           "pending",
				ActivatedAt:      a.ActivatedAt,
				NextAttemptAt:    now,
			}); err != nil {
				return err
			}
		}
	}

	select {
	case m.wake <- struct{}{}:
	default:
	}
	return nil
}

func hasDelivery(deliveries []model.AlertDelivery, instanceID, state string, activatedAt time.Time) bool {
	for _, d := range deliveries {
		if d.PluginInstanceID == instanceID && d.State == state && d.ActivatedAt.Equal(activatedAt) {
			return true
		}
	}
	return false
}

func wasRecentlySent(deliveries []model.AlertDelivery, instanceID string, activatedAt time.Time) bool {
	cutoff := activatedAt.Add(-ResendInterval)
	for _, d := range deliveries {
		if d.PluginInstanceID != instanceID || d.State != model.AlertStateActive || d.Status != "sent" {
			continue
		}
		at := d.ActivatedAt
		if d.SentAt != nil {
			at = *d.SentAt
		}
		if !at.Before(cutoff) && at.Before(activatedAt) {
			return true
		}
	}
	return false
}

func (m *Manager) targets(ctx context.Context, a model.Alert, allAlertInstances []string, now time.Time) []string {
	if a.Type != model.AlertPluginError {
		plant, err := m.Store.GetPlant(ctx, a.PowerPlantID)
		if err != nil {
			return Targets(a, nil, allAlertInstances, now)
		}
		return Targets(a, plant.AlertRules, allAlertInstances, now)
	}
	// plugin_error alerts are matched against every plant's rules.
	plants, err := m.Store.ListPlants(ctx)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, p := range plants {
		for _, id := range Targets(a, p.AlertRules, allAlertInstances, now) {
			seen[id] = true
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	return out
}

// RunWorker sends due deliveries until ctx is cancelled.
func (m *Manager) RunWorker(ctx context.Context) {
	ticker := time.NewTicker(WorkerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		}
		if err := m.deliverDue(ctx); err != nil {
			m.Log.Error("alert delivery", "err", err)
		}
	}
}

// deliverDue sends pending deliveries whose next_attempt_at has passed.
func (m *Manager) deliverDue(ctx context.Context) error {
	if m.Sender == nil {
		return nil
	}
	now := m.now()
	due, err := m.Store.DueDeliveries(ctx, now)
	if err != nil {
		return err
	}
	for _, d := range due {
		a, err := m.Store.GetAlert(ctx, d.AlertID)
		if err != nil {
			continue
		}
		inst, err := m.Store.GetPluginInstance(ctx, d.PluginInstanceID)
		if err != nil {
			d.Status = "failed"
			d.LastError = "alert plugin instance no longer exists"
			d.Attempts++
			_ = m.Store.UpdateDelivery(ctx, d)
			continue
		}
		msg := m.messageFor(ctx, a, inst, d.State)
		sendErr := m.Sender.SendAlert(ctx, inst, msg)
		if sendErr == nil {
			d.Status = "sent"
			d.SentAt = timePtr(m.now())
			d.LastError = ""
			if err := m.Store.UpdateDelivery(ctx, d); err != nil {
				m.Log.Error("updating sent delivery", "alert_id", d.AlertID, "err", err)
			}
			continue
		}
		d.Attempts++
		errMsg := sendErr.Error()
		if len(errMsg) > 500 {
			errMsg = errMsg[:500]
		}
		d.LastError = errMsg
		if d.Attempts >= MaxAttempts {
			d.Status = "failed"
		} else {
			d.NextAttemptAt = m.now().Add(RetryDelays[d.Attempts-1])
		}
		if err := m.Store.UpdateDelivery(ctx, d); err != nil {
			m.Log.Error("updating failed delivery", "alert_id", d.AlertID, "err", err)
		}
	}
	return nil
}

func (m *Manager) messageFor(ctx context.Context, a model.Alert, inst model.PluginInstance, state string) model.AlertMessage {
	base := "http://localhost:8080"
	if m.BaseURL != nil {
		if v := m.BaseURL(); v != "" {
			base = v
		}
	}
	msg := model.AlertMessage{
		ID:        a.ID,
		Type:      a.Type,
		Severity:  a.Severity,
		State:     state,
		EventTime: a.EventTime,
		Title:     a.Title,
		Message:   a.Message,
		Test:      false,
	}
	if a.PowerPlantID != "" {
		if plant, err := m.Store.GetPlant(ctx, a.PowerPlantID); err == nil {
			msg.PowerPlant = &model.NamedRef{ID: plant.ID, Name: plant.Name}
		} else {
			msg.PowerPlant = &model.NamedRef{ID: a.PowerPlantID}
		}
		msg.URL = base + "/plants/" + a.PowerPlantID
	} else {
		msg.URL = base + "/alerts"
	}
	if a.SubjectID != "" {
		if a.Type == model.AlertPluginError {
			if subjectInst, err := m.Store.GetPluginInstance(ctx, a.SubjectID); err == nil {
				msg.Subject = &model.NamedRef{ID: subjectInst.ID, Name: subjectInst.Name}
			} else {
				msg.Subject = &model.NamedRef{ID: a.SubjectID}
			}
		} else if p, err := m.Store.GetProfile(ctx, a.SubjectID); err == nil {
			msg.Subject = &model.NamedRef{ID: p.ID, Name: p.Name}
		} else {
			msg.Subject = &model.NamedRef{ID: a.SubjectID}
		}
	}
	return msg
}
