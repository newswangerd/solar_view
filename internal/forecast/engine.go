// Package forecast contains the pure forecast engine (engine.go, events.go)
// and the runner that loads data and saves results (runner.go).
// See docs/spec/06-forecast.md.
package forecast

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"solarview/internal/model"
	"solarview/internal/profile"
	"solarview/internal/profile/builtin"
	"solarview/internal/solar"
)

// ProfileInit is a profile's state at the start of the forecast.
type ProfileInit struct {
	Running       bool
	RunningSince  *time.Time
	EnergyTodayWh float64
	LastPowerW    float64 // average W in the step before t0 (exposed as profile.power)
}

// BuiltinProfile is a configured built-in profile plus its definition flags.
type BuiltinProfile struct {
	Instance  builtin.Instance
	Kind      builtin.Kind
	Mandatory bool
}

// Input is everything the engine needs. The engine does no I/O.
type Input struct {
	Plant           model.PowerPlant
	Profiles        []model.LoadProfile           // enabled profiles plus disabled profiles referenced by scenario profile runs, priority descending
	Powers          map[string]*profile.PowerExpr // by profile ID, regular (non-built-in) profiles
	Builtins        map[string]BuiltinProfile     // by profile ID, only for built-in profiles
	ScenarioLoads   []ResolvedLoad                // scenario loads resolved to absolute times
	Start           time.Time                     // t0, already truncated to the step
	StartSOC        float64
	Weather         []model.WeatherSnapshot    // sorted by PeriodStart
	BaseLoad        [24]float64                // by local hour
	InitialProfiles map[string]ProfileInit     // by profile ID
	InitialSnow     map[string]solar.SnowState // by array ID
	Calibration     float64
	GeneratedAt     time.Time
	Stale           bool
}

// Run simulates the plant over the forecast horizon.
// Follow docs/spec/06-forecast.md § Engine "Per step, in this exact order".
func Run(in Input) model.Forecast {
	f := model.Forecast{
		PowerPlantID: in.Plant.ID,
		GeneratedAt:  in.GeneratedAt,
		Stale:        in.Stale,
		StartSOCPct:  in.StartSOC,
		Steps:        []model.ForecastStep{},
		Events:       []model.Event{},
		Scenarios:    []model.ScenarioLoadResult{},
	}
	// DEFENSIVE: every caller passes these maps, but a nil map would panic on
	// write, so make sure they exist.
	if in.Powers == nil {
		in.Powers = map[string]*profile.PowerExpr{}
	}
	if in.Builtins == nil {
		in.Builtins = map[string]BuiltinProfile{}
	}
	if in.InitialProfiles == nil {
		in.InitialProfiles = map[string]ProfileInit{}
	}
	if in.InitialSnow == nil {
		in.InitialSnow = map[string]solar.SnowState{}
	}

	plant := in.Plant
	loc := plant.Location()
	stepMinutes := plant.Forecast.StepMinutes
	if stepMinutes <= 0 {
		stepMinutes = 60
	}
	step := time.Duration(stepMinutes) * time.Minute
	dt := step.Hours()
	calibration := in.Calibration
	if calibration == 0 {
		calibration = 1
	}
	horizonHours := plant.Forecast.HorizonHours
	if horizonHours <= 0 {
		horizonHours = 168
	}
	n := horizonHours * 60 / stepMinutes

	states := make(map[string]*profileState, len(in.Profiles))
	for _, p := range in.Profiles {
		init := in.InitialProfiles[p.ID]
		st := &profileState{
			Running:       init.Running,
			RunningSince:  init.RunningSince,
			EnergyTodayWh: init.EnergyTodayWh,
			LastPowerW:    init.LastPowerW,
		}
		states[p.ID] = st
	}

	snow := make(map[string]solar.SnowState, len(plant.Arrays))
	for id, st := range in.InitialSnow {
		snow[id] = st
	}
	for _, a := range plant.Arrays {
		if _, ok := snow[a.ID]; !ok {
			snow[a.ID] = solar.SnowState{}
		}
	}

	localDay := in.Start.In(loc).Format("2006-01-02")
	soc := clamp(in.StartSOC, 0, 100)
	emptyEpisode := false
	events := newEventCollector()
	curtailedByDay := map[string]float64{}
	pvByDay := map[string]float64{}
	firstCurtail := map[string]time.Time{}

	runs := make(map[string]*runState, len(in.ScenarioLoads))
	runFor := make([]*runState, len(in.ScenarioLoads))
	for i, l := range in.ScenarioLoads {
		if l.Kind != model.ScenarioLoadProfile {
			continue
		}
		if _, ok := runs[l.ProfileID]; ok {
			continue // first load for a profile wins; later ones are ignored
		}
		rs := &runState{load: l}
		runs[l.ProfileID] = rs
		runFor[i] = rs
	}
	fixedDelivered := make([]float64, len(in.ScenarioLoads))

	for i := 0; i < n; i++ {
		start := in.Start.Add(time.Duration(i) * step)
		mid := start.Add(step / 2)
		local := start.In(loc)
		day := local.Format("2006-01-02")
		if day != localDay {
			for _, st := range states {
				st.EnergyTodayWh = 0
			}
			localDay = day
		}

		w := WeatherAt(in.Weather, mid)
		if w == nil {
			f.TruncatedReason = "weather_missing"
			break
		}

		// Snow state, using the unshaded POA for melt.
		for _, a := range plant.Arrays {
			st := snow[a.ID]
			ao := solar.ArrayPower(solar.ArrayInput{
				Array:       a,
				Weather:     w.Values,
				Time:        mid,
				Lat:         plant.Latitude,
				Lon:         plant.Longitude,
				SnowCovered: false,
			}, plant.SystemLossesPct, 1)
			st.Step(w.Values, a.TiltDeg, ao.POAUnshaded, dt, w.PeriodHours())
			snow[a.ID] = st
		}
		snowCovered := make(map[string]bool, len(plant.Arrays))
		anySnow := false
		for _, a := range plant.Arrays {
			covered := snow[a.ID].Covered
			snowCovered[a.ID] = covered
			if covered {
				anySnow = true
			}
		}

		pvOut := solar.PlantPower(solar.PlantInput{
			Plant:       plant,
			Weather:     w.Values,
			Time:        mid,
			SnowCovered: snowCovered,
			Calibration: calibration,
		})
		pv := pvOut.PowerW

		battery := plant.Battery
		idle := plant.Inverter.IdleW
		batteryEnergy := battery.CapacityWh * math.Max(0, soc-battery.ReservePct) / 100

		buildData := func(p model.LoadProfile, st *profileState, loadPowerW, baseLoadW float64) profile.Data {
			wd := w.Values
			d := profile.Data{
				Time:            start.UTC(),
				LocalTime:       local,
				Hour:            local.Hour(),
				Minute:          local.Minute(),
				Weekday:         int(local.Weekday()),
				Month:           int(local.Month()),
				StepHours:       dt,
				StepMinutes:     float64(stepMinutes),
				PVPower:         pv,
				BaseLoad:        baseLoadW,
				LoadPower:       loadPowerW,
				SurplusPower:    pv - loadPowerW,
				StateOfCharge:   soc,
				BatteryEnergy:   batteryEnergy,
				BatteryCapacity: battery.CapacityWh,
			}
			d.Weather = profile.WeatherEnv{
				GHI:         wd.GHI,
				Temperature: wd.Temperature,
				WindSpeed:   wd.WindSpeed,
				SnowDepth:   wd.SnowDepth,
			}
			if wd.DNI != nil {
				d.Weather.DNI = *wd.DNI
			}
			if wd.DHI != nil {
				d.Weather.DHI = *wd.DHI
			}
			if wd.CloudCover != nil {
				d.Weather.CloudCover = *wd.CloudCover
			}
			if wd.Precipitation != nil {
				d.Weather.Precipitation = *wd.Precipitation
			}
			if wd.Snowfall != nil {
				d.Weather.Snowfall = *wd.Snowfall
			}
			if st != nil {
				d.Profile.Running = st.Running
				d.Profile.PowerW = st.LastPowerW
				d.Profile.EnergyToday = st.EnergyTodayWh
				if st.Running && st.RunningSince != nil {
					d.Profile.RunningMinutes = math.Max(0, start.Sub(*st.RunningSince).Minutes())
				}
			}
			return d
		}

		decisions := make(map[string]model.ProfileStep, len(in.Profiles))
		allocated := 0.0

		// Base load: a base-load built-in replaces the learned/default value.
		base := 0.0
		hasBaseBuiltin := false
		for _, p := range in.Profiles {
			b, ok := in.Builtins[p.ID]
			if !ok || b.Kind != builtin.KindBaseLoad {
				continue
			}
			hasBaseBuiltin = true
			st := states[p.ID]
			data := buildData(p, st, idle, 0)
			wW := math.Max(0, b.Instance.PowerW(profile.NewEnv(p.Config, data)))
			base += wW
			decisions[p.ID] = model.ProfileStep{
				Running:       true,
				PowerW:        wW,
				Reason:        model.ReasonMandatory,
				EnergyTodayWh: st.EnergyTodayWh,
			}
		}
		if !hasBaseBuiltin {
			base = in.BaseLoad[local.Hour()]
		}

		// A profile is in its scenario run when the run has started by the end
		// of this step and its target isn't reached yet. Computed once per step.
		inRun := make(map[string]bool, len(runs))
		for _, p := range in.Profiles {
			run, ok := runs[p.ID]
			if !ok {
				continue
			}
			if run.load.Start.Before(start.Add(step)) &&
				run.load.DeliveredWh+run.deliveredWh < run.load.TargetWh-ScenarioDoneToleranceWh {
				inRun[p.ID] = true
			}
		}

		type demandResult struct {
			w   float64
			err error
		}
		demandCache := map[string]demandResult{}
		demand := func(p model.LoadProfile) (float64, error) {
			if r, ok := demandCache[p.ID]; ok {
				return r.w, r.err
			}
			st := states[p.ID]
			data := buildData(p, st, base+idle+allocated, base)
			env := profile.NewEnv(p.Config, data)
			var wW float64
			var err error
			if b, ok := in.Builtins[p.ID]; ok {
				wW = math.Max(0, b.Instance.PowerW(env))
			} else if pe, ok := in.Powers[p.ID]; ok {
				wW, err = pe.Eval(env)
			} else {
				err = errors.New("power expression is not compiled")
			}
			if err == nil {
				if inRun[p.ID] {
					run := runs[p.ID]
					remain := run.load.TargetWh - run.load.DeliveredWh - run.deliveredWh
					if remain < 0 {
						remain = 0
					}
					wW = math.Min(wW, remain/dt)
				} else if p.MaxEnergy != nil {
					remain := p.MaxEnergy.AmountWh - st.EnergyTodayWh
					if remain < 0 {
						remain = 0
					}
					wW = math.Min(wW, remain/dt)
				}
			}
			demandCache[p.ID] = demandResult{w: wW, err: err}
			return wW, err
		}

		energyReached := func(p model.LoadProfile) bool {
			if inRun[p.ID] {
				return false
			}
			return p.MaxEnergy != nil && states[p.ID].EnergyTodayWh >= p.MaxEnergy.AmountWh
		}
		fits := func(wW float64) bool {
			if base+allocated+wW > plant.Inverter.MaxOutputW {
				return false
			}
			if (base+idle+allocated+wW)-pv > battery.MaxDischargeW {
				return false
			}
			return true
		}

		decided := map[string]bool{}
		// Pass -1: idle scenario-only profiles (disabled, not in their run).
		for _, p := range in.Profiles {
			if !p.Enabled && !inRun[p.ID] {
				decisions[p.ID] = model.ProfileStep{
					Reason:        model.ReasonScenarioInactive,
					EnergyTodayWh: states[p.ID].EnergyTodayWh,
				}
				decided[p.ID] = true
			}
		}

		// Pass 0: mandatory load built-ins.
		for _, p := range in.Profiles {
			b, ok := in.Builtins[p.ID]
			if !ok || !b.Mandatory || b.Kind != builtin.KindLoad {
				continue
			}
			st := states[p.ID]
			data := buildData(p, st, base+idle+allocated, base)
			wW := math.Max(0, b.Instance.PowerW(profile.NewEnv(p.Config, data)))
			allocated += wW
			decisions[p.ID] = model.ProfileStep{
				Running:       wW > 0,
				PowerW:        wW,
				Reason:        model.ReasonMandatory,
				EnergyTodayWh: st.EnergyTodayWh,
			}
			decided[p.ID] = true
		}

		// Pass S: scenario fixed loads. They always run and take power first.
		scenarioW := 0.0
		for i, l := range in.ScenarioLoads {
			if l.Kind != model.ScenarioLoadFixed {
				continue
			}
			overlap := overlapHours(start, step, l.Start, l.End)
			if overlap <= 0 {
				continue
			}
			wW := l.PowerW * overlap / dt
			scenarioW += wW
			allocated += wW
			fixedDelivered[i] += wW * dt
		}

		// Pass 1: keep running non-flexible profiles.
		for _, p := range in.Profiles {
			if decided[p.ID] {
				continue
			}
			if _, isBase := in.Builtins[p.ID]; isBase {
				if in.Builtins[p.ID].Kind == builtin.KindBaseLoad {
					decided[p.ID] = true
					continue
				}
			}
			st := states[p.ID]
			if p.Flexible || !st.Running {
				continue
			}
			if profile.InWindows(p.Hours, local) && !energyReached(p) && soc >= p.MinStateOfChargePct {
				wW, err := demand(p)
				switch {
				case err != nil:
					decisions[p.ID] = model.ProfileStep{Reason: model.ReasonExpressionErr, EnergyTodayWh: st.EnergyTodayWh}
					decided[p.ID] = true
				case wW == 0:
					decisions[p.ID] = model.ProfileStep{Reason: model.ReasonNoDemand, EnergyTodayWh: st.EnergyTodayWh}
					decided[p.ID] = true
				default:
					allocated += wW
					decisions[p.ID] = model.ProfileStep{
						Running:       true,
						PowerW:        wW,
						Reason:        model.ReasonKeptRunning,
						EnergyTodayWh: st.EnergyTodayWh,
					}
					decided[p.ID] = true
				}
			}
		}

		// Pass 2: all other profiles, from highest to lowest priority.
		for _, p := range in.Profiles {
			if decided[p.ID] {
				continue
			}
			st := states[p.ID]
			decision := model.ProfileStep{EnergyTodayWh: st.EnergyTodayWh}
			switch {
			case !profile.InWindows(p.Hours, local):
				decision.Reason = model.ReasonOutsideHours
			case energyReached(p):
				decision.Reason = model.ReasonEnergyLimit
			default:
				wW, err := demand(p)
				switch {
				case err != nil:
					decision.Reason = model.ReasonExpressionErr
				case wW <= 0:
					decision.Reason = model.ReasonNoDemand
				case soc < p.MinStateOfChargePct:
					decision.Reason = model.ReasonBelowMinSOC
					decision.DemandW = wW
					eventTime := start.UTC()
					events.addOnce("soc:"+p.ID+":"+day, model.Event{
						Type:      model.AlertSOCBelowMinimum,
						Time:      eventTime,
						LocalDay:  day,
						ProfileID: p.ID,
						Message: fmt.Sprintf("%q can't run at %s: state of charge %.0f%% is below its minimum %.0f%%",
							p.Name, local.Format(LocalTimeFormat), math.Round(soc), math.Round(p.MinStateOfChargePct)),
					})
				case !fits(wW):
					decision.Reason = model.ReasonBlocked
					decision.DemandW = wW
					eventTime := start.UTC()
					events.addOnce("blocked:"+p.ID+":"+day, model.Event{
						Type:      model.AlertProfileBlocked,
						Time:      eventTime,
						LocalDay:  day,
						ProfileID: p.ID,
						Message: fmt.Sprintf("%q blocked at %s: not enough power after higher priority loads",
							p.Name, local.Format(LocalTimeFormat)),
					})
				default:
					decision.Running = true
					decision.PowerW = wW
					decision.Reason = model.ReasonRunning
					allocated += wW
				}
			}
			decisions[p.ID] = decision
			decided[p.ID] = true
		}

		// Battery.
		demandTotal := base + idle + allocated
		net := pv - demandTotal
		eff := battery.RoundTripEfficiencyPct / 100
		if eff <= 0 {
			eff = 1
		}
		var batteryW, curtailedW, unmetW, socEnd float64
		if net >= 0 {
			roomWh := battery.CapacityWh * (100 - soc) / 100
			chargeW := math.Min(net, math.Min(battery.MaxChargeW, roomWh/(dt*eff)))
			curtailedW = net - chargeW
			socEnd = soc + chargeW*dt*eff/battery.CapacityWh*100
			batteryW = -chargeW
		} else {
			need := -net
			dischargeW := math.Min(need, math.Min(battery.MaxDischargeW, batteryEnergy/dt))
			unmetW = need - dischargeW
			socEnd = soc - dischargeW*dt/battery.CapacityWh*100
			batteryW = dischargeW
			curtailedW = 0
		}
		socEnd = clamp(socEnd, 0, 100)
		pvUsed := pv - curtailedW

		// Update profile state and attach today's energy to the decisions.
		for _, p := range in.Profiles {
			d, ok := decisions[p.ID]
			if !ok {
				d = model.ProfileStep{Reason: model.ReasonNoDemand}
			}
			st := states[p.ID]
			if d.Running {
				if !st.Running {
					since := start.UTC()
					st.RunningSince = &since
				}
				st.EnergyTodayWh += d.PowerW * dt
			} else {
				st.RunningSince = nil
			}
			st.Running = d.Running
			st.LastPowerW = d.PowerW
			d.EnergyTodayWh = st.EnergyTodayWh
			decisions[p.ID] = d

			if inRun[p.ID] && d.Running {
				run := runs[p.ID]
				run.deliveredWh += d.PowerW * dt
				if run.load.DeliveredWh+run.deliveredWh >= run.load.TargetWh-ScenarioDoneToleranceWh && run.completedAt == nil {
					t := start.Add(step).UTC()
					run.completedAt = &t
				}
			}
		}

		isEmpty := unmetW > 1 || (net < 0 && socEnd <= battery.ReservePct+0.1)
		if isEmpty && !emptyEpisode {
			events.addOnce("battery_empty:"+start.Format(time.RFC3339), model.Event{
				Type:     model.AlertBatteryEmpty,
				Time:     start.UTC(),
				LocalDay: day,
				Message: fmt.Sprintf("Battery predicted to reach reserve (%s%%) at %s",
					formatNumber(battery.ReservePct), local.Format(LocalTimeFormat)),
			})
			emptyEpisode = true
		}
		if emptyEpisode && socEnd > battery.ReservePct+1 {
			emptyEpisode = false
		}

		curtailedByDay[day] += curtailedW * dt
		pvByDay[day] += pv * dt
		if curtailedW > 0 {
			if _, ok := firstCurtail[day]; !ok {
				firstCurtail[day] = start.UTC()
			}
		}

		f.Steps = append(f.Steps, model.ForecastStep{
			Time:                start.UTC(),
			StepHours:           dt,
			Weather:             w.Values,
			PVPotentialW:        pv,
			PVPotentialP10W:     pvOut.P10W,
			PVPotentialP90W:     pvOut.P90W,
			PVPowerW:            pvUsed,
			CurtailedW:          curtailedW,
			BaseLoadW:           base,
			IdleW:               idle,
			ScenarioLoadW:       scenarioW,
			ProfileLoadW:        allocated - scenarioW,
			LoadPowerW:          base + allocated,
			BatteryPowerW:       batteryW,
			UnmetW:              unmetW,
			StateOfChargePct:    soc,
			StateOfChargeEndPct: socEnd,
			BatteryEnergyWh:     batteryEnergy,
			SnowCovered:         anySnow,
			Profiles:            decisions,
		})
		soc = socEnd
	}

	// Curtailment events, after the loop, one per local day.
	days := make([]string, 0, len(curtailedByDay))
	for day := range curtailedByDay {
		days = append(days, day)
	}
	sort.Strings(days)
	for _, day := range days {
		wasted := curtailedByDay[day]
		threshold := math.Max(1000, 0.1*pvByDay[day])
		if wasted < threshold || wasted <= 0 {
			continue
		}
		t := firstCurtail[day]
		if t.IsZero() {
			continue
		}
		events.addOnce("curtailment:"+day, model.Event{
			Type:     model.AlertCurtailment,
			Time:     t,
			LocalDay: day,
			Message: fmt.Sprintf("About %.1f kWh of solar will be wasted on %s",
				wasted/1000, t.In(loc).Format("Mon")),
		})
	}

	f.Events = events.sorted()

	lastEnd := in.Start
	if len(f.Steps) > 0 {
		lastEnd = f.Steps[len(f.Steps)-1].Time.Add(step)
	}
	f.Scenarios = make([]model.ScenarioLoadResult, 0, len(in.ScenarioLoads))
	for i, l := range in.ScenarioLoads {
		r := model.ScenarioLoadResult{
			ScenarioID: l.ScenarioID,
			LoadIndex:  l.LoadIndex,
			Name:       l.Name,
			Kind:       l.Kind,
			ProfileID:  l.ProfileID,
			StartTime:  l.Start.UTC(),
		}
		if l.Kind == model.ScenarioLoadFixed {
			end := l.End
			r.EndTime = &end
			r.EnergyWh = l.PowerW * l.End.Sub(l.Start).Hours()
			r.DeliveredWh = fixedDelivered[i]
			r.Completed = len(f.Steps) > 0 && !l.End.After(lastEnd)
		} else {
			r.EnergyWh = l.TargetWh
			run := runFor[i]
			if run == nil {
				// A later load for the same profile is ignored.
				r.DeliveredWh = l.DeliveredWh
			} else {
				r.DeliveredWh = l.DeliveredWh + run.deliveredWh
				r.Completed = r.DeliveredWh >= l.TargetWh-ScenarioDoneToleranceWh
				switch {
				case run.completedAt != nil:
					t := *run.completedAt
					r.EndTime = &t
				case l.DeliveredWh >= l.TargetWh-ScenarioDoneToleranceWh:
					t := in.Start.UTC()
					r.EndTime = &t
				}
			}
		}
		f.Scenarios = append(f.Scenarios, r)
	}
	return f
}

// runState tracks a scenario profile run during one forecast.
type runState struct {
	load        ResolvedLoad
	deliveredWh float64
	completedAt *time.Time
}

// overlapHours is the number of hours in [start, start+step) that also fall in [a, b).
func overlapHours(start time.Time, step time.Duration, a, b time.Time) float64 {
	s := start
	if a.After(s) {
		s = a
	}
	e := start.Add(step)
	if b.Before(e) {
		e = b
	}
	if !e.After(s) {
		return 0
	}
	return e.Sub(s).Hours()
}

type profileState struct {
	Running       bool
	RunningSince  *time.Time
	EnergyTodayWh float64
	LastPowerW    float64
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func formatNumber(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// WeatherAt returns the snapshot whose [PeriodStart, PeriodEnd) contains t,
// or nil. list must be sorted by PeriodStart.
func WeatherAt(list []model.WeatherSnapshot, t time.Time) *model.WeatherSnapshot {
	i := sort.Search(len(list), func(i int) bool { return list[i].PeriodEnd.After(t) })
	if i < len(list) && !list[i].PeriodStart.After(t) {
		return &list[i]
	}
	return nil
}
