// Package control switches real loads through load controller plugins and
// detects manual overrides. See docs/spec/07-alerts-control.md § Load control.
package control

import (
	"context"
	"log/slog"
	"math"
	"time"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/store"
)

// OverrideGrace is how long after apply a mismatching read is ignored.
const OverrideGrace = 2 * time.Minute

// Triggerer re-runs a plant's forecast (implemented by forecast.Runner).
type Triggerer interface {
	Trigger(plantID string)
}

// Controller applies forecast decisions to load controllers.
type Controller struct {
	Store  *store.Store
	Host   *plugin.Host
	Runner Triggerer // set after construction (the runner depends on Controller)
	Log    *slog.Logger
	Now    func() time.Time
}

func (c *Controller) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

// Apply switches controlled profiles to match step0.
// Implements forecast.Controller.
func (c *Controller) Apply(ctx context.Context, plant model.PowerPlant, profiles []model.LoadProfile, step0 model.ForecastStep) error {
	for _, p := range profiles {
		if p.LoadControllerInstanceID == "" {
			continue
		}
		inst, err := c.Store.GetPluginInstance(ctx, p.LoadControllerInstanceID)
		if err != nil || !inst.Runnable() {
			continue
		}
		want := false
		if d, ok := step0.Profiles[p.ID]; ok {
			want = d.Running
		}
		cs, exists, err := c.Store.GetControlState(ctx, p.ID)
		if err != nil {
			return err
		}
		clearedOverride := false
		if exists && cs.ManualOverride {
			atOverride := false
			if cs.AppliedRunningAtOverride != nil {
				atOverride = *cs.AppliedRunningAtOverride
			}
			if want != atOverride {
				cs.ManualOverride = false
				cs.AppliedRunningAtOverride = nil
				clearedOverride = true
			} else {
				continue
			}
		}
		if !exists || cs.AppliedRunning != want {
			now := c.now()
			if applyErr := c.Host.ApplyController(ctx, inst, p, want); applyErr != nil {
				msg := applyErr.Error()
				if len(msg) > 500 {
					msg = msg[:500]
				}
				// Keep applied_running different from want so the next run retries.
				if !exists {
					cs.AppliedRunning = !want
					cs.AppliedAt = now
				}
				cs.ProfileID = p.ID
				cs.LastError = msg
				cs.ManualOverride = false
				cs.AppliedRunningAtOverride = nil
				if err := c.Store.UpsertControlState(ctx, cs); err != nil {
					return err
				}
				c.Log.Error("applying load controller", "plant_id", plant.ID,
					"profile_id", p.ID, "instance_id", inst.ID, "err", applyErr)
				continue
			}
			cs.ProfileID = p.ID
			cs.AppliedRunning = want
			cs.AppliedAt = now
			cs.ManualOverride = false
			cs.AppliedRunningAtOverride = nil
			cs.LastError = ""
			if err := c.Store.UpsertControlState(ctx, cs); err != nil {
				return err
			}
			clearedOverride = false
			if !c.Host.ControllerSupportsRead(inst) {
				if err := c.Store.InsertProfileState(ctx, store.ProfileStateEntry{
					ProfileID: p.ID,
					Time:      now,
					Source:    "controller",
					Running:   want,
				}); err != nil {
					return err
				}
			}
			continue
		}
		if clearedOverride {
			if err := c.Store.UpsertControlState(ctx, cs); err != nil {
				return err
			}
		}
	}
	return nil
}

// Poll reads controller state for every controlled profile and detects
// manual overrides. Called by the ingest scheduler every 60 s.
func (c *Controller) Poll(ctx context.Context) error {
	plants, err := c.Store.ListPlants(ctx)
	if err != nil {
		return err
	}
	for _, plant := range plants {
		profiles, err := c.Store.ListProfiles(ctx, plant.ID)
		if err != nil {
			return err
		}
		for _, p := range profiles {
			if p.LoadControllerInstanceID == "" {
				continue
			}
			inst, err := c.Store.GetPluginInstance(ctx, p.LoadControllerInstanceID)
			if err != nil || !inst.Runnable() {
				continue
			}
			if !c.Host.ControllerSupportsRead(inst) {
				continue
			}
			reading, supported, err := c.Host.ReadController(ctx, inst, p)
			if err != nil || !supported || reading == nil {
				continue
			}
			now := c.now()
			latest, err := c.Store.ProfileStates(ctx, p.ID, "controller", now.Add(-time.Millisecond), now.Add(time.Millisecond))
			if err != nil {
				return err
			}
			changed := false
			var last store.ProfileStateEntry
			haveLast := len(latest) > 0
			if haveLast {
				last = latest[len(latest)-1]
			}
			if !haveLast || last.Running != reading.Running || !powerEqual(last.PowerW, reading.PowerW) {
				if err := c.Store.InsertProfileState(ctx, store.ProfileStateEntry{
					ProfileID: p.ID,
					Time:      now,
					Source:    "controller",
					Running:   reading.Running,
					PowerW:    reading.PowerW,
				}); err != nil {
					return err
				}
				changed = true
			}

			cs, exists, err := c.Store.GetControlState(ctx, p.ID)
			if err != nil {
				return err
			}
			if exists && !cs.ManualOverride && reading.Running != cs.AppliedRunning &&
				now.Sub(cs.AppliedAt) > OverrideGrace {
				v := cs.AppliedRunning
				cs.ManualOverride = true
				cs.AppliedRunningAtOverride = &v
				if err := c.Store.UpsertControlState(ctx, cs); err != nil {
					return err
				}
				c.Log.Info("manual override detected", "plant_id", plant.ID,
					"profile_id", p.ID, "instance_id", inst.ID)
				changed = true
			}
			if changed && c.Runner != nil {
				c.Runner.Trigger(plant.ID)
			}
		}
	}
	return nil
}

func powerEqual(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return math.Abs(*a-*b) <= 1
}

// Resume clears a manual override and re-triggers the forecast.
func (c *Controller) Resume(ctx context.Context, profile model.LoadProfile) error {
	cs, exists, err := c.Store.GetControlState(ctx, profile.ID)
	if err != nil {
		return err
	}
	if !exists {
		cs = store.ControlState{ProfileID: profile.ID, AppliedAt: c.now()}
	}
	if cs.ManualOverride {
		// Force the next Apply to call the controller again: the physical load
		// may no longer match the last applied state.
		cs.AppliedRunning = !cs.AppliedRunning
	}
	cs.ManualOverride = false
	cs.AppliedRunningAtOverride = nil
	if err := c.Store.UpsertControlState(ctx, cs); err != nil {
		return err
	}
	if c.Runner != nil {
		c.Runner.Trigger(profile.PowerPlantID)
	}
	return nil
}

// SwitchOff turns a profile's load off (best effort) before the profile is
// deleted or its controller removed, then deletes its control state.
func (c *Controller) SwitchOff(ctx context.Context, profile model.LoadProfile) {
	if profile.LoadControllerInstanceID != "" {
		inst, err := c.Store.GetPluginInstance(ctx, profile.LoadControllerInstanceID)
		if err == nil && inst.Runnable() {
			_ = c.Host.ApplyController(ctx, inst, profile, false)
		}
	}
	if err := c.Store.DeleteControlState(ctx, profile.ID); err != nil {
		c.Log.Error("deleting control state", "profile_id", profile.ID, "err", err)
	}
}
