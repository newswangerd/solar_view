package forecast

import (
	"sort"

	"solarview/internal/model"
)

// LocalTimeFormat formats times in event messages, e.g. "Tue 15:04".
const LocalTimeFormat = "Mon 15:04"

// eventCollector de-duplicates events within one forecast:
// soc_below_minimum and profile_blocked once per (profile, local day),
// battery_empty once per episode, curtailment once per local day.
// See docs/spec/06-forecast.md § Events.
type eventCollector struct {
	seen   map[string]bool
	events []model.Event
}

func newEventCollector() *eventCollector {
	return &eventCollector{seen: map[string]bool{}}
}

// addOnce adds e unless an event with the same dedupKey was already added.
func (c *eventCollector) addOnce(dedupKey string, e model.Event) {
	if c.seen[dedupKey] {
		return
	}
	c.seen[dedupKey] = true
	if e.Severity == "" {
		e.Severity = model.DefaultSeverity(e.Type)
	}
	c.events = append(c.events, e)
}

// sorted returns events sorted by Time, then Type.
func (c *eventCollector) sorted() []model.Event {
	sort.SliceStable(c.events, func(i, j int) bool {
		if !c.events[i].Time.Equal(c.events[j].Time) {
			return c.events[i].Time.Before(c.events[j].Time)
		}
		return c.events[i].Type < c.events[j].Type
	})
	if c.events == nil {
		return []model.Event{}
	}
	return c.events
}
