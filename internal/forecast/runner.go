package forecast

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"solarview/internal/baseload"
	"solarview/internal/model"
	"solarview/internal/profile"
	"solarview/internal/profile/builtin"
	"solarview/internal/solar"
	"solarview/internal/store"
)

// ErrNoData means the plant has no snapshot yet, so no forecast can be made.
var ErrNoData = errors.New("no data")

// PeriodicInterval is how often every plant is re-forecast regardless of new data.
const PeriodicInterval = 15 * time.Minute

// CoalesceDelay groups bursts of triggers into one run.
const CoalesceDelay = 2 * time.Second

// AlertProcessor is implemented by alert.Manager.
type AlertProcessor interface {
	ProcessForecast(ctx context.Context, plant model.PowerPlant, f model.Forecast) error
}

// Controller is implemented by control.Controller.
type Controller interface {
	Apply(ctx context.Context, plant model.PowerPlant, profiles []model.LoadProfile, step0 model.ForecastStep) error
}

// Runner loads inputs, runs the engine and saves results.
// See docs/spec/06-forecast.md § Runner.
type Runner struct {
	Store      *store.Store
	BaseLoad   *baseload.Cache
	Alerts     AlertProcessor
	Controller Controller
	Log        *slog.Logger
	Now        func() time.Time

	mu      sync.Mutex
	pending map[string]bool
	wake    chan struct{}

	plantLocksMu sync.Mutex
	plantLocks   map[string]*sync.Mutex

	powersMu sync.Mutex
	powers   map[string]cachedPower
}

type cachedPower struct {
	expr *profile.PowerExpr
	err  error
}

// NewRunner creates a Runner.
func NewRunner(s *store.Store, bl *baseload.Cache, alerts AlertProcessor, ctrl Controller, log *slog.Logger) *Runner {
	return &Runner{
		Store: s, BaseLoad: bl, Alerts: alerts, Controller: ctrl, Log: log, Now: time.Now,
		pending:    map[string]bool{},
		wake:       make(chan struct{}, 1),
		plantLocks: map[string]*sync.Mutex{},
		powers:     map[string]cachedPower{},
	}
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

// Trigger schedules a forecast run for a plant. Never blocks.
func (r *Runner) Trigger(plantID string) {
	r.mu.Lock()
	r.pending[plantID] = true
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// InvalidatePlant drops cached data (base load, compiled power expressions) for a plant.
func (r *Runner) InvalidatePlant(plantID string) {
	if r.BaseLoad != nil {
		r.BaseLoad.Invalidate(plantID)
	}
	// Compiled expressions are keyed by profile ID + updated_at, so clearing
	// the whole cache is safe and simpler than a lookup per plant.
	r.powersMu.Lock()
	r.powers = map[string]cachedPower{}
	r.powersMu.Unlock()
}

// Start runs the worker until ctx is cancelled.
func (r *Runner) Start(ctx context.Context) {
	ticker := time.NewTicker(PeriodicInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if plants, err := r.Store.ListPlants(ctx); err == nil {
				for _, p := range plants {
					r.Trigger(p.ID)
				}
			}
		case <-r.wake:
			select {
			case <-ctx.Done():
				return
			case <-time.After(CoalesceDelay):
			}
			r.mu.Lock()
			ids := make([]string, 0, len(r.pending))
			for id := range r.pending {
				ids = append(ids, id)
			}
			r.pending = map[string]bool{}
			r.mu.Unlock()
			for _, id := range ids {
				if _, err := r.RunNow(ctx, id); err != nil && !errors.Is(err, ErrNoData) {
					r.Log.Error("forecast failed", "plant_id", id, "err", err)
				}
			}
		}
	}
}

// RunNow runs a forecast synchronously (used by the worker and the API).
func (r *Runner) RunNow(ctx context.Context, plantID string) (model.Forecast, error) {
	lock := r.plantLock(plantID)
	lock.Lock()
	defer lock.Unlock()
	return r.run(ctx, plantID)
}

func (r *Runner) run(ctx context.Context, plantID string) (model.Forecast, error) {
	started := time.Now()
	plant, err := r.Store.GetPlant(ctx, plantID)
	if err != nil {
		return model.Forecast{}, err
	}
	allProfiles, err := r.Store.ListProfiles(ctx, plantID)
	if err != nil {
		return model.Forecast{}, err
	}
	profiles := make([]model.LoadProfile, 0, len(allProfiles))
	for _, p := range allProfiles {
		if p.Enabled {
			profiles = append(profiles, p)
		}
	}

	snap, ok, err := r.Store.LatestPlantSnapshot(ctx, plantID)
	if err != nil {
		return model.Forecast{}, err
	}
	if !ok {
		return model.Forecast{}, ErrNoData
	}

	now := r.now()
	stepMinutes := plant.Forecast.StepMinutes
	if stepMinutes <= 0 {
		stepMinutes = 60
	}
	step := time.Duration(stepMinutes) * time.Minute
	t0 := now.Truncate(step)
	staleAfter := time.Duration(plant.Forecast.StaleAfterMinutes) * time.Minute
	if staleAfter <= 0 {
		staleAfter = 15 * time.Minute
	}
	stale := now.Sub(snap.Timestamp) > staleAfter

	horizon := time.Duration(plant.Forecast.HorizonHours) * time.Hour
	if horizon <= 0 {
		horizon = 168 * time.Hour
	}
	weather, err := r.Store.WeatherForRange(ctx, plantID, t0.Add(-48*time.Hour), t0.Add(horizon))
	if err != nil {
		return model.Forecast{}, fmt.Errorf("loading weather: %w", err)
	}
	initialSnow := solar.WarmUpSnow(plant, weather, t0)

	blResult, err := r.BaseLoad.Get(ctx, plant, profiles)
	if err != nil {
		r.Log.Error("computing base load; using defaults", "plant_id", plantID, "err", err)
		blResult.ComputedAt = now
		for h := range blResult.HourW {
			blResult.HourW[h] = plant.DefaultBaseLoadW
			blResult.Source[h] = baseload.SourceDefault
		}
	}

	powers := map[string]*profile.PowerExpr{}
	builtins := map[string]BuiltinProfile{}
	for _, p := range profiles {
		if p.Builtin != "" {
			inst, def, err := builtin.Instantiate(p.Builtin, p.Config)
			if err != nil {
				r.Log.Error("instantiating built-in profile",
					"plant_id", plantID, "profile_id", p.ID, "builtin", p.Builtin, "err", err)
				continue
			}
			builtins[p.ID] = BuiltinProfile{Instance: inst, Kind: def.Kind, Mandatory: def.Mandatory}
			continue
		}
		expr := r.compiledPower(plantID, p)
		if expr != nil {
			powers[p.ID] = expr
		}
	}

	initial, err := r.initialProfiles(ctx, profiles, t0, plant.Location())
	if err != nil {
		return model.Forecast{}, err
	}

	scenarioDelivered := make(map[string]float64)
	for _, p := range profiles {
		if p.Scenario == nil {
			continue
		}
		v, err := r.deliveredWh(ctx, p.ID, p.Scenario.StartAt.UTC(), t0)
		if err != nil {
			return model.Forecast{}, fmt.Errorf("computing scenario progress: %w", err)
		}
		scenarioDelivered[p.ID] = v
	}

	calibration := plant.CalibrationFactor
	if calibration == 0 {
		calibration = 1
	}
	f := Run(Input{
		Plant:               plant,
		Profiles:            profiles,
		Powers:              powers,
		Builtins:            builtins,
		ScenarioDeliveredWh: scenarioDelivered,
		Start:               t0,
		StartSOC:            snap.StateOfChargePct,
		Weather:             weather,
		BaseLoad:            blResult.HourW,
		InitialProfiles:     initial,
		InitialSnow:         initialSnow,
		Calibration:         calibration,
		GeneratedAt:         now,
		Stale:               stale,
	})

	// Greatest issued_at among the forecast weather rows used.
	var issued *time.Time
	for i := range weather {
		w := &weather[i]
		if w.Kind != model.WeatherKindForecast || !w.PeriodEnd.After(t0) {
			continue
		}
		if issued == nil || w.IssuedAt.After(*issued) {
			t := w.IssuedAt
			issued = &t
		}
	}
	f.WeatherIssuedAt = issued

	if err := r.Store.SaveForecast(ctx, f); err != nil {
		return model.Forecast{}, fmt.Errorf("saving forecast: %w", err)
	}
	if err := r.Store.UpsertPVPredictions(ctx, plantID, now, hourlyPredictions(f.Steps, now)); err != nil {
		r.Log.Error("saving PV predictions", "plant_id", plantID, "err", err)
	}
	if err := r.logDecisions(ctx, profiles, f, now); err != nil {
		r.Log.Error("logging profile decisions", "plant_id", plantID, "err", err)
	}
	if r.Alerts != nil {
		if err := r.Alerts.ProcessForecast(ctx, plant, f); err != nil {
			r.Log.Error("processing forecast alerts", "plant_id", plantID, "err", err)
		}
	}
	if r.Controller != nil && len(f.Steps) > 0 {
		if err := r.Controller.Apply(ctx, plant, profiles, f.Steps[0]); err != nil {
			r.Log.Error("applying load controllers", "plant_id", plantID, "err", err)
		}
	}
	r.Log.Info("forecast complete", "plant_id", plantID,
		"steps", len(f.Steps), "events", len(f.Events), "duration_ms", time.Since(started).Milliseconds())
	return f, nil
}

func (r *Runner) compiledPower(plantID string, p model.LoadProfile) *profile.PowerExpr {
	key := fmt.Sprintf("%s|%d", p.ID, p.UpdatedAt.UnixNano())
	r.powersMu.Lock()
	if c, ok := r.powers[key]; ok {
		r.powersMu.Unlock()
		return c.expr
	}
	r.powersMu.Unlock()

	expr, err := profile.CompilePower(p.PowerExpression)
	if err != nil {
		r.Log.Error("compiling power expression", "plant_id", plantID, "profile_id", p.ID, "err", err)
	}
	r.powersMu.Lock()
	r.powers[key] = cachedPower{expr: expr, err: err}
	r.powersMu.Unlock()
	return expr
}

func (r *Runner) initialProfiles(ctx context.Context, profiles []model.LoadProfile, t0 time.Time, loc *time.Location) (map[string]ProfileInit, error) {
	midnight := time.Date(t0.In(loc).Year(), t0.In(loc).Month(), t0.In(loc).Day(), 0, 0, 0, 0, loc)
	from := midnight.Add(-7 * 24 * time.Hour)
	out := make(map[string]ProfileInit, len(profiles))
	for _, p := range profiles {
		entries, err := r.Store.ProfileStates(ctx, p.ID, "", from, t0.Add(time.Millisecond))
		if err != nil {
			return nil, err
		}
		engineEntries, err := r.Store.ProfileStates(ctx, p.ID, "engine", from, t0.Add(time.Millisecond))
		if err != nil {
			return nil, err
		}
		var init ProfileInit
		if len(entries) > 0 {
			latest := entries[len(entries)-1]
			init.Running = latest.Running
			if latest.Running {
				init.LastPowerW = baseload.ResolvePower(latest, engineEntries)
			}
			for i := len(entries) - 1; i >= 0; i-- {
				if entries[i].Running && (i == 0 || !entries[i-1].Running) {
					t := entries[i].Time
					init.RunningSince = &t
					break
				}
			}
		}
		init.EnergyTodayWh = baseload.Integrate(entries, engineEntries, midnight, t0)
		out[p.ID] = init
	}
	return out, nil
}

// deliveredWh returns the energy the profile used in [from, to), from profile_state_log.
func (r *Runner) deliveredWh(ctx context.Context, profileID string, from, to time.Time) (float64, error) {
	if !to.After(from) {
		return 0, nil
	}
	rows, err := r.Store.ProfileStates(ctx, profileID, "", from.Add(-7*24*time.Hour), to.Add(time.Millisecond))
	if err != nil {
		return 0, err
	}
	engineRows, err := r.Store.ProfileStates(ctx, profileID, "engine", from.Add(-7*24*time.Hour), to.Add(time.Millisecond))
	if err != nil {
		return 0, err
	}
	return baseload.Integrate(rows, engineRows, from, to), nil
}

func (r *Runner) logDecisions(ctx context.Context, profiles []model.LoadProfile, f model.Forecast, now time.Time) error {
	if len(f.Steps) == 0 {
		return nil
	}
	step0 := f.Steps[0]
	for _, p := range profiles {
		decision, ok := step0.Profiles[p.ID]
		if !ok {
			continue
		}
		rows, err := r.Store.ProfileStates(ctx, p.ID, "engine", now.Add(-time.Millisecond), now.Add(time.Millisecond))
		if err != nil {
			return err
		}
		var latest *store.ProfileStateEntry
		if len(rows) > 0 {
			e := rows[len(rows)-1]
			latest = &e
		}
		changed := latest == nil || latest.Running != decision.Running
		if !changed {
			if latest.PowerW == nil || math.Abs(*latest.PowerW-decision.PowerW) > 1 {
				changed = true
			}
		}
		if !changed {
			continue
		}
		power := decision.PowerW
		if err := r.Store.InsertProfileState(ctx, store.ProfileStateEntry{
			ProfileID: p.ID,
			Time:      now,
			Source:    "engine",
			Running:   decision.Running,
			PowerW:    &power,
		}); err != nil {
			return err
		}
	}
	return nil
}

// hourlyPredictions averages step predictions into UTC hours for the
// accuracy endpoint. Only steps 1-25 hours ahead are kept.
func hourlyPredictions(steps []model.ForecastStep, generatedAt time.Time) map[time.Time]float64 {
	sums := map[time.Time]float64{}
	counts := map[time.Time]int{}
	for _, s := range steps {
		if s.Time.Before(generatedAt.Add(time.Hour)) || !s.Time.Before(generatedAt.Add(25*time.Hour)) {
			continue
		}
		hour := s.Time.UTC().Truncate(time.Hour)
		sums[hour] += s.PVPotentialW
		counts[hour]++
	}
	out := make(map[time.Time]float64, len(sums))
	for hour, sum := range sums {
		out[hour] = sum / float64(counts[hour])
	}
	return out
}

func (r *Runner) plantLock(id string) *sync.Mutex {
	r.plantLocksMu.Lock()
	defer r.plantLocksMu.Unlock()
	l, ok := r.plantLocks[id]
	if !ok {
		l = &sync.Mutex{}
		r.plantLocks[id] = l
	}
	return l
}
