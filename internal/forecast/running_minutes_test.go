package forecast

import (
	"testing"

	"solarview/internal/model"
)

func TestRunningMinutesForNewlyStartedProfile(t *testing.T) {
	plant := testPlant()
	p := loadProfile("A", 1, "data.profile.running_minutes > 0 ? 1000 : 2000", true)
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 5000), baseHours(0), 100, nil, nil)
	if f.Steps[0].Profiles["A"].PowerW != 2000 || !f.Steps[0].Profiles["A"].Running {
		t.Fatalf("step0 = %+v, want running 2000", f.Steps[0].Profiles["A"])
	}
	if f.Steps[1].Profiles["A"].PowerW != 1000 || !f.Steps[1].Profiles["A"].Running {
		t.Fatalf("step1 = %+v, want running 1000 (running_minutes should be 60)", f.Steps[1].Profiles["A"])
	}
}
