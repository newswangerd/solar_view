package alert

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/internal/store"
)

type fakeSender struct {
	mu   sync.Mutex
	msgs []model.AlertMessage
	err  error
}

func (f *fakeSender) SendAlert(_ context.Context, _ model.PluginInstance, msg model.AlertMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.msgs = append(f.msgs, msg)
	return nil
}

func (f *fakeSender) messages() []model.AlertMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.AlertMessage(nil), f.msgs...)
}

func newTestManager(t *testing.T) (*Manager, *fakeSender, *store.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.CreatePlant(ctx, model.PowerPlant{ID: "p", Name: "Cabin", TimeZone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreatePluginInstance(ctx, model.PluginInstance{
		ID: "alert1", PluginName: "webhook-close", Type: model.PluginTypeAlert,
		Name: "Hooks", Config: []byte(`{}`), Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{}
	m := NewManager(st, sender, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	m.BaseURL = func() string { return "http://test" }
	return m, sender, st
}

func testPlant() model.PowerPlant {
	return model.PowerPlant{ID: "p", Name: "Cabin", TimeZone: "UTC"}
}

func forecastWith(events ...model.Event) model.Forecast {
	return model.Forecast{PowerPlantID: "p", GeneratedAt: time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC), Events: events}
}

func emptyForecast() model.Forecast {
	return model.Forecast{PowerPlantID: "p", GeneratedAt: time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)}
}

func batteryEvent(at time.Time) model.Event {
	return model.Event{
		Type: model.AlertBatteryEmpty, Severity: model.SeverityCritical, Time: at,
		LocalDay: at.Format("2006-01-02"), Message: "Battery predicted to reach reserve (10%)",
	}
}

func TestBatteryEmptyLifecycle(t *testing.T) {
	ctx := context.Background()
	m, sender, st := newTestManager(t)
	now := m.Now()
	event := batteryEvent(now.Add(2 * time.Hour))

	if err := m.ProcessForecast(ctx, testPlant(), forecastWith(event)); err != nil {
		t.Fatal(err)
	}
	alerts, err := st.ListAlerts(ctx, "p", model.AlertStateActive, 0)
	if err != nil || len(alerts) != 1 {
		t.Fatalf("active alerts = %+v err=%v", alerts, err)
	}
	deliveries, _ := st.ListDeliveries(ctx, alerts[0].ID)
	if len(deliveries) != 1 || deliveries[0].Status != "pending" {
		t.Fatalf("deliveries = %+v", deliveries)
	}
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	msgs := sender.messages()
	if len(msgs) != 1 || msgs[0].State != "active" || msgs[0].Type != model.AlertBatteryEmpty {
		t.Fatalf("messages = %+v", msgs)
	}
	if msgs[0].URL != "http://test/plants/p" || msgs[0].PowerPlant == nil || msgs[0].PowerPlant.Name != "Cabin" {
		t.Fatalf("message fields = %+v", msgs[0])
	}

	// Same forecast: no new delivery.
	if err := m.ProcessForecast(ctx, testPlant(), forecastWith(event)); err != nil {
		t.Fatal(err)
	}
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(sender.messages()); got != 1 {
		t.Fatalf("after repeat: %d messages, want 1", got)
	}

	// Event disappears: a resolved notification is sent.
	if err := m.ProcessForecast(ctx, testPlant(), emptyForecast()); err != nil {
		t.Fatal(err)
	}
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	msgs = sender.messages()
	if len(msgs) != 2 || msgs[1].State != model.AlertStateResolved {
		t.Fatalf("messages after resolve = %+v", msgs)
	}

	// Re-activation within an hour is throttled (skipped delivery).
	m.Now = func() time.Time { return now.Add(10 * time.Minute) }
	event2 := batteryEvent(now.Add(3 * time.Hour))
	if err := m.ProcessForecast(ctx, testPlant(), forecastWith(event2)); err != nil {
		t.Fatal(err)
	}
	alerts, _ = st.ListAlerts(ctx, "p", model.AlertStateActive, 0)
	deliveries, _ = st.ListDeliveries(ctx, alerts[0].ID)
	var skipped bool
	for _, d := range deliveries {
		if d.State == "active" && d.Status == "skipped" {
			skipped = true
		}
	}
	if !skipped {
		t.Fatalf("expected a skipped delivery, got %+v", deliveries)
	}
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(sender.messages()); got != 2 {
		t.Fatalf("skipped delivery sent: %d messages", got)
	}
}

func TestLeadTime(t *testing.T) {
	ctx := context.Background()
	m, sender, st := newTestManager(t)
	now := m.Now()
	plant := testPlant()
	plant.AlertRules = []model.AlertRule{{
		Types: []string{model.AlertBatteryEmpty}, MinSeverity: model.SeverityInfo,
		LeadTimeHours: 48, PluginInstanceIDs: []string{"alert1"},
	}}
	if err := st.UpdatePlant(ctx, plant); err != nil {
		t.Fatal(err)
	}

	far := model.Event{
		Type: model.AlertBatteryEmpty, Severity: model.SeverityCritical,
		Time: now.Add(72 * time.Hour), LocalDay: "2026-06-21", Message: "far",
	}
	if err := m.ProcessForecast(ctx, plant, forecastWith(far)); err != nil {
		t.Fatal(err)
	}
	alerts, _ := st.ListAlerts(ctx, "p", model.AlertStateActive, 0)
	if len(alerts) != 1 {
		t.Fatalf("alerts = %+v", alerts)
	}
	deliveries, _ := st.ListDeliveries(ctx, alerts[0].ID)
	if len(deliveries) != 0 {
		t.Fatalf("far event should not be delivered: %+v", deliveries)
	}

	near := far
	near.Time = now.Add(24 * time.Hour)
	near.Message = "near"
	if err := m.ProcessForecast(ctx, plant, forecastWith(near)); err != nil {
		t.Fatal(err)
	}
	deliveries, _ = st.ListDeliveries(ctx, alerts[0].ID)
	if len(deliveries) != 1 || deliveries[0].Status != "pending" {
		t.Fatalf("near event deliveries = %+v", deliveries)
	}
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(sender.messages()); got != 1 {
		t.Fatalf("messages = %d, want 1", got)
	}
}

func TestInfoAlertsNotSentByDefault(t *testing.T) {
	ctx := context.Background()
	m, sender, st := newTestManager(t)
	now := m.Now()
	ev := model.Event{
		Type: model.AlertCurtailment, Severity: model.SeverityInfo,
		Time: now.Add(time.Hour), LocalDay: "2026-06-21", Message: "wasted",
	}
	if err := m.ProcessForecast(ctx, testPlant(), forecastWith(ev)); err != nil {
		t.Fatal(err)
	}
	alerts, _ := st.ListAlerts(ctx, "p", model.AlertStateActive, 0)
	if len(alerts) != 1 {
		t.Fatalf("alerts = %+v", alerts)
	}
	deliveries, _ := st.ListDeliveries(ctx, alerts[0].ID)
	if len(deliveries) != 0 {
		t.Fatalf("info alert deliveries = %+v", deliveries)
	}
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(sender.messages()); got != 0 {
		t.Fatalf("info alert was sent: %+v", sender.messages())
	}
}

func TestDeliveryRetries(t *testing.T) {
	ctx := context.Background()
	m, sender, st := newTestManager(t)
	now := m.Now()
	sender.err = errors.New("webhook down")
	if err := m.ProcessForecast(ctx, testPlant(), forecastWith(batteryEvent(now.Add(time.Hour)))); err != nil {
		t.Fatal(err)
	}
	alerts, _ := st.ListAlerts(ctx, "p", model.AlertStateActive, 0)
	if len(alerts) != 1 {
		t.Fatal("no alert")
	}

	check := func(status string, attempts int) model.AlertDelivery {
		t.Helper()
		deliveries, _ := st.ListDeliveries(ctx, alerts[0].ID)
		if len(deliveries) != 1 || deliveries[0].Status != status || deliveries[0].Attempts != attempts {
			t.Fatalf("delivery = %+v, want %s/%d", deliveries, status, attempts)
		}
		return deliveries[0]
	}

	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	d := check("pending", 1)
	if d.NextAttemptAt.Sub(now) != 5*time.Second {
		t.Fatalf("next attempt = %v", d.NextAttemptAt)
	}

	m.Now = func() time.Time { return now.Add(5 * time.Second) }
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	d = check("pending", 2)
	if d.NextAttemptAt.Sub(now) != 35*time.Second {
		t.Fatalf("next attempt = %v", d.NextAttemptAt)
	}

	m.Now = func() time.Time { return now.Add(35 * time.Second) }
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	check("failed", 3)
}

func TestSystemAlertRaiseResolve(t *testing.T) {
	ctx := context.Background()
	m, sender, st := newTestManager(t)
	if err := m.Raise(ctx, "p", model.AlertStaleData, "snapshot", "No data from inverter", "5 minutes"); err != nil {
		t.Fatal(err)
	}
	alerts, _ := st.ListAlerts(ctx, "p", model.AlertStateActive, 0)
	if len(alerts) != 1 || alerts[0].Title != "No data from inverter" {
		t.Fatalf("alerts = %+v", alerts)
	}
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(sender.messages()); got != 1 {
		t.Fatalf("messages = %d", got)
	}
	if err := m.Resolve(ctx, "p", model.AlertStaleData, "snapshot"); err != nil {
		t.Fatal(err)
	}
	if err := m.deliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	msgs := sender.messages()
	if len(msgs) != 2 || msgs[1].State != model.AlertStateResolved {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestPluginErrorTargetsEveryPlant(t *testing.T) {
	ctx := context.Background()
	m, _, st := newTestManager(t)
	now := m.Now()
	_ = st.UpdatePlant(ctx, model.PowerPlant{ID: "p", Name: "Cabin", TimeZone: "UTC",
		AlertRules: []model.AlertRule{{Types: []string{model.AlertPluginError}, MinSeverity: model.SeverityWarning}}})
	// A second plant with a rule that excludes plugin errors.
	if err := st.CreatePlant(ctx, model.PowerPlant{ID: "p2", Name: "Other", TimeZone: "UTC",
		AlertRules: []model.AlertRule{{Types: []string{model.AlertBatteryEmpty}}}}); err != nil {
		t.Fatal(err)
	}
	pluginAlert := model.Alert{
		ID: "pe", Key: "|plugin_error|i|", PowerPlantID: "", Type: model.AlertPluginError,
		Severity: model.SeverityWarning, SubjectID: "i", State: model.AlertStateActive,
		Title: "Plugin failing", Message: "boom", FirstSeenAt: now, LastSeenAt: now, ActivatedAt: now,
	}
	if err := st.UpsertAlert(ctx, pluginAlert); err != nil {
		t.Fatal(err)
	}
	if err := m.dispatch(ctx); err != nil {
		t.Fatal(err)
	}
	deliveries, _ := st.ListDeliveries(ctx, "pe")
	if len(deliveries) != 1 || deliveries[0].PluginInstanceID != "alert1" {
		t.Fatalf("deliveries = %+v", deliveries)
	}
}
