// Package store is the data access layer, built on GORM with a pure-Go
// SQLite driver (github.com/glebarez/sqlite, no cgo). See docs/spec/02-data.md.
//
// Rules:
//   - Every method takes ctx first and starts its query with s.db.WithContext(ctx).
//   - Use the GORM query builder (Where/Order/Limit/Find/First/Create/Save/
//     Updates/Delete, clause.OnConflict for upserts). Raw SQL (Raw/Exec) is
//     allowed only where the spec says so (the hourly rollup).
//   - Record types (records.go) never leave this package; convert to/from
//     internal/model types.
//   - Times are stored as Unix milliseconds; use ms() and fromMS().
//   - gorm.ErrRecordNotFound is mapped to ErrNotFound (use notFound(err)).
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"solarview/internal/model"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// errNotImplemented marks boilerplate methods that still need implementing.
var errNotImplemented = errors.New("store: not implemented")

// Store wraps the GORM database handle.
type Store struct {
	db *gorm.DB
}

// Open opens (creating if needed) the database at path, sets pragmas and
// runs migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	dsn := "file:" + path +
		"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)" +
		"&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                 logger.Default.LogMode(logger.Silent),
		SkipDefaultTransaction: true,
		NowFunc:                func() time.Time { return time.Now().UTC() },
	})
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1) // one writer avoids SQLITE_BUSY
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("connecting to database: %w", err)
	}
	s := &Store{db: db.WithContext(ctx)}
	if err := s.migrate(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	s.db = db // don't keep Open's ctx on the long-lived handle
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// DB exposes the GORM handle for tests and one-off queries.
func (s *Store) DB() *gorm.DB { return s.db }

// notFound maps gorm.ErrRecordNotFound to ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}

func ms(t time.Time) int64     { return t.UnixMilli() }
func fromMS(v int64) time.Time { return time.UnixMilli(v).UTC() }

// ---------------------------------------------------------------------------
// Users and sessions (M2)
// ---------------------------------------------------------------------------

// HasUser reports whether setup has been completed.
func (s *Store) HasUser(ctx context.Context) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&userRecord{}).Count(&n).Error
	return n > 0, err
}

// CreateUser inserts the single user row. Fails if one exists.
func (s *Store) CreateUser(ctx context.Context, passwordHash string) error { return errNotImplemented }

// PasswordHash returns the stored hash.
func (s *Store) PasswordHash(ctx context.Context) (string, error) { return "", errNotImplemented }

// SetPasswordHash replaces the stored hash.
func (s *Store) SetPasswordHash(ctx context.Context, hash string) error { return errNotImplemented }

// CreateSession stores a session token hash.
func (s *Store) CreateSession(ctx context.Context, tokenHash string, expiresAt time.Time) error {
	return errNotImplemented
}

// SessionExpiry returns a session's expiry, or ErrNotFound.
func (s *Store) SessionExpiry(ctx context.Context, tokenHash string) (time.Time, error) {
	return time.Time{}, errNotImplemented
}

// ExtendSession updates a session's expiry.
func (s *Store) ExtendSession(ctx context.Context, tokenHash string, expiresAt time.Time) error {
	return errNotImplemented
}

// DeleteSession removes one session.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error { return errNotImplemented }

// DeleteOtherSessions removes all sessions except keepHash.
func (s *Store) DeleteOtherSessions(ctx context.Context, keepHash string) error {
	return errNotImplemented
}

// ---------------------------------------------------------------------------
// Plugin instances (M4)
// ---------------------------------------------------------------------------

func (s *Store) ListPluginInstances(ctx context.Context, pluginType string) ([]model.PluginInstance, error) {
	return nil, errNotImplemented
}
func (s *Store) GetPluginInstance(ctx context.Context, id string) (model.PluginInstance, error) {
	return model.PluginInstance{}, errNotImplemented
}
func (s *Store) CreatePluginInstance(ctx context.Context, inst model.PluginInstance) error {
	return errNotImplemented
}
func (s *Store) UpdatePluginInstance(ctx context.Context, inst model.PluginInstance) error {
	return errNotImplemented
}
func (s *Store) DeletePluginInstance(ctx context.Context, id string) error { return errNotImplemented }

// SetInstanceDisabledReason sets the system disabled reason.
func (s *Store) SetInstanceDisabledReason(ctx context.Context, id, reason string) error {
	return errNotImplemented
}

// RecordInstanceSuccess resets failures and sets last_success_at.
func (s *Store) RecordInstanceSuccess(ctx context.Context, id string, at time.Time) error {
	return errNotImplemented
}

// RecordInstanceFailure increments consecutive_failures and returns the new count.
func (s *Store) RecordInstanceFailure(ctx context.Context, id, errMsg string) (int, error) {
	return 0, errNotImplemented
}

// InstanceReferences returns human-readable references ("plant:Cabin",
// "profile:EV") to an instance, for the 409 in_use error.
func (s *Store) InstanceReferences(ctx context.Context, id string) ([]string, error) {
	return nil, errNotImplemented
}

// ---------------------------------------------------------------------------
// Power plants and load profiles (M4)
// ---------------------------------------------------------------------------

func (s *Store) ListPlants(ctx context.Context) ([]model.PowerPlant, error) {
	return nil, errNotImplemented
}
func (s *Store) GetPlant(ctx context.Context, id string) (model.PowerPlant, error) {
	return model.PowerPlant{}, errNotImplemented
}
func (s *Store) CreatePlant(ctx context.Context, p model.PowerPlant) error { return errNotImplemented }
func (s *Store) UpdatePlant(ctx context.Context, p model.PowerPlant) error { return errNotImplemented }
func (s *Store) DeletePlant(ctx context.Context, id string) error          { return errNotImplemented }
func (s *Store) SetCalibrationFactor(ctx context.Context, plantID string, f float64) error {
	return errNotImplemented
}

// PlantsReferencingInstance returns plants whose inverters or weather link the instance.
func (s *Store) PlantsReferencingInstance(ctx context.Context, instanceID string) ([]model.PowerPlant, error) {
	return nil, errNotImplemented
}

// ListProfiles returns a plant's profiles sorted by priority descending.
// Built-in profiles are included (LoadProfile.Builtin != "").
func (s *Store) ListProfiles(ctx context.Context, plantID string) ([]model.LoadProfile, error) {
	return nil, errNotImplemented
}
func (s *Store) GetProfile(ctx context.Context, id string) (model.LoadProfile, error) {
	return model.LoadProfile{}, errNotImplemented
}

// CreateProfile inserts with priority = max(priority)+1 and returns the stored profile.
func (s *Store) CreateProfile(ctx context.Context, p model.LoadProfile) (model.LoadProfile, error) {
	return model.LoadProfile{}, errNotImplemented
}

// UpdateProfile updates everything except priority.
func (s *Store) UpdateProfile(ctx context.Context, p model.LoadProfile) error {
	return errNotImplemented
}
func (s *Store) DeleteProfile(ctx context.Context, id string) error { return errNotImplemented }

// ReorderProfiles assigns priorities n..1 following ids (highest first).
func (s *Store) ReorderProfiles(ctx context.Context, plantID string, ids []string) error {
	return errNotImplemented
}

// ---------------------------------------------------------------------------
// Snapshots and weather (M5)
// ---------------------------------------------------------------------------

func (s *Store) LatestInverterSnapshotTime(ctx context.Context, instanceID string) (time.Time, bool, error) {
	return time.Time{}, false, errNotImplemented
}
func (s *Store) InsertInverterSnapshots(ctx context.Context, snaps []model.InverterSnapshot) error {
	return errNotImplemented
}

// LatestInverterSnapshot returns the newest snapshot with ts >= since.
func (s *Store) LatestInverterSnapshot(ctx context.Context, instanceID string, since time.Time) (model.InverterSnapshot, bool, error) {
	return model.InverterSnapshot{}, false, errNotImplemented
}
func (s *Store) LatestPlantSnapshot(ctx context.Context, plantID string) (model.PlantSnapshot, bool, error) {
	return model.PlantSnapshot{}, false, errNotImplemented
}
func (s *Store) UpsertPlantSnapshot(ctx context.Context, snap model.PlantSnapshot) error {
	return errNotImplemented
}
func (s *Store) PlantSnapshots(ctx context.Context, plantID string, from, to time.Time) ([]model.PlantSnapshot, error) {
	return nil, errNotImplemented
}

// RollupHour recomputes plant_hourly for the hour starting at hourStart.
// Uses the raw SQL in docs/spec/04-ingestion.md § Hourly rollup via
// s.db.WithContext(ctx).Exec(...) (the one place raw SQL is allowed).
func (s *Store) RollupHour(ctx context.Context, plantID string, hourStart time.Time) error {
	return errNotImplemented
}
func (s *Store) PlantHourly(ctx context.Context, plantID string, from, to time.Time) ([]model.PlantHourly, error) {
	return nil, errNotImplemented
}

// SetHourlyCalibration stores pv_predicted_raw_w and curtailed for an hour.
func (s *Store) SetHourlyCalibration(ctx context.Context, plantID string, hourStart time.Time, predictedRawW float64, curtailed bool) error {
	return errNotImplemented
}
func (s *Store) UpsertWeatherSnapshots(ctx context.Context, snaps []model.WeatherSnapshot) error {
	return errNotImplemented
}

// WeatherForRange returns one snapshot per period_start overlapping
// [from, to): observation preferred, else newest forecast.
// See docs/spec/04-ingestion.md § Weather lookup.
func (s *Store) WeatherForRange(ctx context.Context, plantID string, from, to time.Time) ([]model.WeatherSnapshot, error) {
	return nil, errNotImplemented
}

// LatestWeatherIssuedAt returns the newest issued_at for a plant.
func (s *Store) LatestWeatherIssuedAt(ctx context.Context, plantID string) (time.Time, bool, error) {
	return time.Time{}, false, errNotImplemented
}

// ---------------------------------------------------------------------------
// Forecasts, predictions, profile state (M7, M9)
// ---------------------------------------------------------------------------

func (s *Store) SaveForecast(ctx context.Context, f model.Forecast) error { return errNotImplemented }
func (s *Store) GetForecast(ctx context.Context, plantID string) (model.Forecast, error) {
	return model.Forecast{}, errNotImplemented
}

// UpsertPVPredictions stores hourly predictions (see docs/spec/05-pv-model.md).
func (s *Store) UpsertPVPredictions(ctx context.Context, plantID string, generatedAt time.Time, hourly map[time.Time]float64) error {
	return errNotImplemented
}

// AccuracyRow is one row of the accuracy endpoint.
type AccuracyRow struct {
	HourStart  time.Time `json:"hour_start"`
	PredictedW float64   `json:"predicted_w"`
	ActualW    float64   `json:"actual_w"`
	Curtailed  bool      `json:"curtailed"`
}

func (s *Store) Accuracy(ctx context.Context, plantID string, from, to time.Time) ([]AccuracyRow, error) {
	return nil, errNotImplemented
}

// ProfileStateEntry is one row of profile_state_log.
type ProfileStateEntry struct {
	ProfileID string
	Time      time.Time
	Source    string // "engine" | "controller"
	Running   bool
	PowerW    *float64
}

func (s *Store) InsertProfileState(ctx context.Context, e ProfileStateEntry) error {
	return errNotImplemented
}

// ProfileStates returns log rows for a profile in [from, to) plus the last
// row before from (if any), ordered by time. source "" means any source.
func (s *Store) ProfileStates(ctx context.Context, profileID, source string, from, to time.Time) ([]ProfileStateEntry, error) {
	return nil, errNotImplemented
}

// ControlState is one row of profile_control_state.
type ControlState struct {
	ProfileID                string
	AppliedRunning           bool
	AppliedAt                time.Time
	ManualOverride           bool
	AppliedRunningAtOverride *bool
	LastError                string
}

func (s *Store) GetControlState(ctx context.Context, profileID string) (ControlState, bool, error) {
	return ControlState{}, false, errNotImplemented
}
func (s *Store) UpsertControlState(ctx context.Context, cs ControlState) error {
	return errNotImplemented
}
func (s *Store) DeleteControlState(ctx context.Context, profileID string) error {
	return errNotImplemented
}

// ---------------------------------------------------------------------------
// Alerts (M8)
// ---------------------------------------------------------------------------

func (s *Store) GetAlertByKey(ctx context.Context, key string) (model.Alert, bool, error) {
	return model.Alert{}, false, errNotImplemented
}
func (s *Store) GetAlert(ctx context.Context, id string) (model.Alert, error) {
	return model.Alert{}, errNotImplemented
}
func (s *Store) UpsertAlert(ctx context.Context, a model.Alert) error { return errNotImplemented }

// ListAlerts filters by plant ("" = all) and state ("" = all).
func (s *Store) ListAlerts(ctx context.Context, plantID, state string, limit int) ([]model.Alert, error) {
	return nil, errNotImplemented
}
func (s *Store) ListDeliveries(ctx context.Context, alertID string) ([]model.AlertDelivery, error) {
	return nil, errNotImplemented
}

// InsertDeliveryIfMissing inserts a delivery unless its primary key exists.
func (s *Store) InsertDeliveryIfMissing(ctx context.Context, d model.AlertDelivery) error {
	return errNotImplemented
}
func (s *Store) DueDeliveries(ctx context.Context, now time.Time) ([]model.AlertDelivery, error) {
	return nil, errNotImplemented
}
func (s *Store) UpdateDelivery(ctx context.Context, d model.AlertDelivery) error {
	return errNotImplemented
}

// ---------------------------------------------------------------------------
// Retention (M5)
// ---------------------------------------------------------------------------

// ApplyRetention deletes old rows per docs/spec/02-data.md § Retention.
func (s *Store) ApplyRetention(ctx context.Context, now time.Time) error { return errNotImplemented }

// keep helpers referenced until they are used by implementations.
var _ = notFound
var _ = fromMS
var _ = ms
