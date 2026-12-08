package ingest

import (
	"context"
	"time"

	"solarview/internal/model"
)

// AggregateMaxAge is how recent each inverter's snapshot must be to be combined.
const AggregateMaxAge = 5 * time.Minute

// aggregatePlant combines the latest inverter snapshots into a plant
// snapshot. See docs/spec/04-ingestion.md § Plant aggregation.
func (s *Scheduler) aggregatePlant(ctx context.Context, plantID string) error {
	// TODO(M5)
	return nil
}

// Combine merges inverter snapshots (pure, for testing). weights are the
// battery capacities in the same order as snaps.
func Combine(plantID string, snaps []model.InverterSnapshot, weights []float64) model.PlantSnapshot {
	// TODO(M5): ts = max; powers summed; SOC weighted (plain average if all
	// weights are 0); curtailed: any true → true, all false → false, else nil.
	return model.PlantSnapshot{PowerPlantID: plantID}
}
