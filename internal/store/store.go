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
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"solarview/internal/model"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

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

func msPtr(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := ms(*t)
	return &v
}

func fromMSPtr(v *int64) *time.Time {
	if v == nil {
		return nil
	}
	t := fromMS(*v)
	return &t
}

// marshalRaw marshals v to JSON, substituting "{}" for nil input.
func marshalRaw(v any) (string, error) {
	if v == nil {
		return "{}", nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if string(b) == "null" {
		return "{}", nil
	}
	return string(b), nil
}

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
func (s *Store) CreateUser(ctx context.Context, passwordHash string) error {
	has, err := s.HasUser(ctx)
	if err != nil {
		return err
	}
	if has {
		return errors.New("user already exists")
	}
	return s.db.WithContext(ctx).Create(&userRecord{
		ID:           1,
		PasswordHash: passwordHash,
		CreatedAt:    ms(time.Now().UTC()),
	}).Error
}

// PasswordHash returns the stored hash.
func (s *Store) PasswordHash(ctx context.Context) (string, error) {
	var rec userRecord
	if err := s.db.WithContext(ctx).Where("id = 1").First(&rec).Error; err != nil {
		return "", notFound(err)
	}
	return rec.PasswordHash, nil
}

// SetPasswordHash replaces the stored hash.
func (s *Store) SetPasswordHash(ctx context.Context, hash string) error {
	return s.db.WithContext(ctx).Model(&userRecord{}).Where("id = 1").
		Update("password_hash", hash).Error
}

// CreateSession stores a session token hash.
func (s *Store) CreateSession(ctx context.Context, tokenHash string, expiresAt time.Time) error {
	return s.db.WithContext(ctx).Create(&sessionRecord{
		TokenHash: tokenHash,
		CreatedAt: ms(time.Now().UTC()),
		ExpiresAt: ms(expiresAt),
	}).Error
}

// SessionExpiry returns a session's expiry, or ErrNotFound.
func (s *Store) SessionExpiry(ctx context.Context, tokenHash string) (time.Time, error) {
	var rec sessionRecord
	if err := s.db.WithContext(ctx).Where("token_hash = ?", tokenHash).First(&rec).Error; err != nil {
		return time.Time{}, notFound(err)
	}
	return fromMS(rec.ExpiresAt), nil
}

// ExtendSession updates a session's expiry.
func (s *Store) ExtendSession(ctx context.Context, tokenHash string, expiresAt time.Time) error {
	return s.db.WithContext(ctx).Model(&sessionRecord{}).Where("token_hash = ?", tokenHash).
		Update("expires_at", ms(expiresAt)).Error
}

// DeleteSession removes one session.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	return s.db.WithContext(ctx).Where("token_hash = ?", tokenHash).
		Delete(&sessionRecord{}).Error
}

// DeleteOtherSessions removes all sessions except keepHash.
func (s *Store) DeleteOtherSessions(ctx context.Context, keepHash string) error {
	return s.db.WithContext(ctx).Where("token_hash <> ?", keepHash).
		Delete(&sessionRecord{}).Error
}

// ---------------------------------------------------------------------------
// Plugin instances (M4)
// ---------------------------------------------------------------------------

func (r pluginInstanceRecord) toModel() model.PluginInstance {
	return model.PluginInstance{
		ID:                  r.ID,
		PluginName:          r.PluginName,
		Type:                r.Type,
		Name:                r.Name,
		Config:              json.RawMessage(r.ConfigJSON),
		Enabled:             r.Enabled,
		DisabledReason:      r.DisabledReason,
		ConsecutiveFailures: r.ConsecutiveFailures,
		LastError:           r.LastError,
		LastSuccessAt:       fromMSPtr(r.LastSuccessAt),
		CreatedAt:           fromMS(r.CreatedAt),
		UpdatedAt:           fromMS(r.UpdatedAt),
	}
}

func fromModelInstance(m model.PluginInstance) pluginInstanceRecord {
	return pluginInstanceRecord{
		ID:                  m.ID,
		PluginName:          m.PluginName,
		Type:                m.Type,
		Name:                m.Name,
		ConfigJSON:          string(m.Config),
		Enabled:             m.Enabled,
		DisabledReason:      m.DisabledReason,
		ConsecutiveFailures: m.ConsecutiveFailures,
		LastError:           m.LastError,
		LastSuccessAt:       msPtr(m.LastSuccessAt),
	}
}

func (s *Store) ListPluginInstances(ctx context.Context, pluginType string) ([]model.PluginInstance, error) {
	q := s.db.WithContext(ctx).Model(&pluginInstanceRecord{})
	if pluginType != "" {
		q = q.Where("type = ?", pluginType)
	}
	var recs []pluginInstanceRecord
	if err := q.Order("name ASC").Find(&recs).Error; err != nil {
		return nil, err
	}
	out := make([]model.PluginInstance, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.toModel())
	}
	return out, nil
}

func (s *Store) GetPluginInstance(ctx context.Context, id string) (model.PluginInstance, error) {
	var rec pluginInstanceRecord
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&rec).Error; err != nil {
		return model.PluginInstance{}, notFound(err)
	}
	return rec.toModel(), nil
}

func (s *Store) CreatePluginInstance(ctx context.Context, inst model.PluginInstance) error {
	if inst.ID == "" {
		inst.ID = model.NewID()
	}
	rec := fromModelInstance(inst)
	rec.CreatedAt = ms(time.Now().UTC())
	rec.UpdatedAt = rec.CreatedAt
	if rec.ConfigJSON == "" {
		rec.ConfigJSON = "{}"
	}
	return s.db.WithContext(ctx).Create(&rec).Error
}

func (s *Store) UpdatePluginInstance(ctx context.Context, inst model.PluginInstance) error {
	rec := fromModelInstance(inst)
	updates := map[string]any{
		"plugin_name":          rec.PluginName,
		"type":                 rec.Type,
		"name":                 rec.Name,
		"config_json":          rec.ConfigJSON,
		"enabled":              rec.Enabled,
		"disabled_reason":      rec.DisabledReason,
		"consecutive_failures": rec.ConsecutiveFailures,
		"last_error":           rec.LastError,
		"last_success_at":      rec.LastSuccessAt,
		"updated_at":           ms(time.Now().UTC()),
	}
	res := s.db.WithContext(ctx).Model(&pluginInstanceRecord{}).Where("id = ?", inst.ID).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeletePluginInstance(ctx context.Context, id string) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&pluginInstanceRecord{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// SetInstanceDisabledReason sets the system disabled reason.
func (s *Store) SetInstanceDisabledReason(ctx context.Context, id, reason string) error {
	return s.db.WithContext(ctx).Model(&pluginInstanceRecord{}).Where("id = ?", id).
		Updates(map[string]any{"disabled_reason": reason, "updated_at": ms(time.Now().UTC())}).Error
}

// RecordInstanceSuccess resets failures and sets last_success_at.
func (s *Store) RecordInstanceSuccess(ctx context.Context, id string, at time.Time) error {
	return s.db.WithContext(ctx).Model(&pluginInstanceRecord{}).Where("id = ?", id).
		Updates(map[string]any{
			"consecutive_failures": 0,
			"last_error":           "",
			"last_success_at":      ms(at),
			"updated_at":           ms(time.Now().UTC()),
		}).Error
}

// RecordInstanceFailure increments consecutive_failures and returns the new count.
func (s *Store) RecordInstanceFailure(ctx context.Context, id, errMsg string) (int, error) {
	var rec pluginInstanceRecord
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&rec).Error; err != nil {
		return 0, notFound(err)
	}
	n := rec.ConsecutiveFailures + 1
	err := s.db.WithContext(ctx).Model(&pluginInstanceRecord{}).Where("id = ?", id).
		Updates(map[string]any{
			"consecutive_failures": n,
			"last_error":           errMsg,
			"updated_at":           ms(time.Now().UTC()),
		}).Error
	return n, err
}

// InstanceReferences returns human-readable references ("plant:Cabin",
// "profile:EV") to an instance, for the 409 in_use error.
func (s *Store) InstanceReferences(ctx context.Context, id string) ([]string, error) {
	var refs []string
	plants, err := s.ListPlants(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range plants {
		referenced := false
		for _, link := range p.Inverters {
			if link.PluginInstanceID == id {
				referenced = true
				break
			}
		}
		if p.WeatherPluginInstanceID == id {
			referenced = true
		}
		for _, rule := range p.AlertRules {
			for _, instanceID := range rule.PluginInstanceIDs {
				if instanceID == id {
					referenced = true
				}
			}
		}
		if referenced {
			refs = append(refs, "plant:"+p.Name)
		}
	}
	var recs []loadProfileRecord
	if err := s.db.WithContext(ctx).Find(&recs).Error; err != nil {
		return nil, err
	}
	for _, rec := range recs {
		var p model.LoadProfile
		if err := json.Unmarshal([]byte(rec.ConfigJSON), &p); err != nil {
			continue
		}
		if p.LoadControllerInstanceID == id {
			refs = append(refs, "profile:"+rec.Name)
		}
	}
	return refs, nil
}

// ---------------------------------------------------------------------------
// OAuth tokens
// ---------------------------------------------------------------------------

// OAuthToken is one row of plugin_oauth_tokens. TokenEnc is ciphertext
// produced by secrets.Box; the store never sees a plaintext token.
type OAuthToken struct {
	PluginInstanceID string
	TokenEnc         string
	Scope            string
	ExpiresAt        *time.Time // nil = no expiry reported
	ConnectedAt      time.Time
	RefreshedAt      time.Time
}

// GetOAuthToken returns an instance's token. found is false when none exists.
func (s *Store) GetOAuthToken(ctx context.Context, instanceID string) (OAuthToken, bool, error) {
	var recs []pluginOAuthTokenRecord
	if err := s.db.WithContext(ctx).Where("plugin_instance_id = ?", instanceID).Find(&recs).Error; err != nil {
		return OAuthToken{}, false, err
	}
	if len(recs) == 0 {
		return OAuthToken{}, false, nil
	}
	r := recs[0]
	return OAuthToken{
		PluginInstanceID: r.PluginInstanceID,
		TokenEnc:         r.TokenEnc,
		Scope:            r.Scope,
		ExpiresAt:        fromMSPtr(r.ExpiresAt),
		ConnectedAt:      fromMS(r.ConnectedAt),
		RefreshedAt:      fromMS(r.RefreshedAt),
	}, true, nil
}

// SaveOAuthToken upserts an instance's token, writing every column.
func (s *Store) SaveOAuthToken(ctx context.Context, t OAuthToken) error {
	rec := pluginOAuthTokenRecord{
		PluginInstanceID: t.PluginInstanceID,
		TokenEnc:         t.TokenEnc,
		Scope:            t.Scope,
		ExpiresAt:        msPtr(t.ExpiresAt),
		ConnectedAt:      ms(t.ConnectedAt),
		RefreshedAt:      ms(t.RefreshedAt),
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "plugin_instance_id"}},
		UpdateAll: true,
	}).Create(&rec).Error
}

// DeleteOAuthToken removes an instance's token. It is nil when no row exists.
func (s *Store) DeleteOAuthToken(ctx context.Context, instanceID string) error {
	return s.db.WithContext(ctx).Where("plugin_instance_id = ?", instanceID).
		Delete(&pluginOAuthTokenRecord{}).Error
}

// ---------------------------------------------------------------------------
// Power plants and load profiles (M4)
// ---------------------------------------------------------------------------

func (r powerPlantRecord) toModel() (model.PowerPlant, error) {
	var p model.PowerPlant
	if err := json.Unmarshal([]byte(r.ConfigJSON), &p); err != nil {
		return model.PowerPlant{}, fmt.Errorf("decoding plant %s: %w", r.ID, err)
	}
	p.ID = r.ID
	p.Name = r.Name
	p.CalibrationFactor = r.CalibrationFactor
	p.CreatedAt = fromMS(r.CreatedAt)
	p.UpdatedAt = fromMS(r.UpdatedAt)
	return p, nil
}

func fromModelPlant(p model.PowerPlant) (powerPlantRecord, error) {
	// ConfigJSON holds the plant without server-owned fields.
	cfg := p
	cfg.ID = ""
	cfg.CalibrationFactor = 0
	cfg.CreatedAt = time.Time{}
	cfg.UpdatedAt = time.Time{}
	raw, err := marshalRaw(cfg)
	if err != nil {
		return powerPlantRecord{}, err
	}
	return powerPlantRecord{
		ID:                p.ID,
		Name:              p.Name,
		ConfigJSON:        raw,
		CalibrationFactor: p.CalibrationFactor,
	}, nil
}

func (s *Store) ListPlants(ctx context.Context) ([]model.PowerPlant, error) {
	var recs []powerPlantRecord
	if err := s.db.WithContext(ctx).Order("name ASC").Find(&recs).Error; err != nil {
		return nil, err
	}
	out := make([]model.PowerPlant, 0, len(recs))
	for _, r := range recs {
		p, err := r.toModel()
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *Store) GetPlant(ctx context.Context, id string) (model.PowerPlant, error) {
	var rec powerPlantRecord
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&rec).Error; err != nil {
		return model.PowerPlant{}, notFound(err)
	}
	return rec.toModel()
}

func (s *Store) CreatePlant(ctx context.Context, p model.PowerPlant) error {
	if p.ID == "" {
		p.ID = model.NewID()
	}
	now := time.Now().UTC()
	p.CreatedAt = now
	p.UpdatedAt = now
	rec, err := fromModelPlant(p)
	if err != nil {
		return err
	}
	rec.CreatedAt = ms(now)
	rec.UpdatedAt = ms(now)
	return s.db.WithContext(ctx).Create(&rec).Error
}

func (s *Store) UpdatePlant(ctx context.Context, p model.PowerPlant) error {
	rec, err := fromModelPlant(p)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	updates := map[string]any{
		"name":        rec.Name,
		"config_json": rec.ConfigJSON,
		"updated_at":  ms(now),
	}
	res := s.db.WithContext(ctx).Model(&powerPlantRecord{}).Where("id = ?", p.ID).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeletePlant(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Alerts are not a GORM child of powerPlantRecord (plugin_error alerts
		// have no plant), so delete the plant's alerts explicitly. Their
		// deliveries cascade from the alerts table, but delete them first to
		// be safe.
		sub := tx.Model(&alertRecord{}).Select("id").Where("power_plant_id = ?", id)
		if err := tx.Where("alert_id IN (?)", sub).Delete(&alertDeliveryRecord{}).Error; err != nil {
			return err
		}
		if err := tx.Where("power_plant_id = ?", id).Delete(&alertRecord{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ?", id).Delete(&powerPlantRecord{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) SetCalibrationFactor(ctx context.Context, plantID string, f float64) error {
	return s.db.WithContext(ctx).Model(&powerPlantRecord{}).Where("id = ?", plantID).
		Updates(map[string]any{"calibration_factor": f, "updated_at": ms(time.Now().UTC())}).Error
}

// PlantsReferencingInstance returns plants whose inverters or weather link the instance.
func (s *Store) PlantsReferencingInstance(ctx context.Context, instanceID string) ([]model.PowerPlant, error) {
	plants, err := s.ListPlants(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]model.PowerPlant, 0)
	for _, p := range plants {
		ref := p.WeatherPluginInstanceID == instanceID
		for _, link := range p.Inverters {
			if link.PluginInstanceID == instanceID {
				ref = true
				break
			}
		}
		if ref {
			out = append(out, p)
		}
	}
	return out, nil
}

func (r loadProfileRecord) toModel() (model.LoadProfile, error) {
	var p model.LoadProfile
	if err := json.Unmarshal([]byte(r.ConfigJSON), &p); err != nil {
		return model.LoadProfile{}, fmt.Errorf("decoding profile %s: %w", r.ID, err)
	}
	p.ID = r.ID
	p.PowerPlantID = r.PowerPlantID
	p.Name = r.Name
	p.Priority = r.Priority
	p.Builtin = r.Builtin
	p.CreatedAt = fromMS(r.CreatedAt)
	p.UpdatedAt = fromMS(r.UpdatedAt)
	return p, nil
}

func fromModelProfile(p model.LoadProfile) (loadProfileRecord, error) {
	raw, err := marshalRaw(p)
	if err != nil {
		return loadProfileRecord{}, err
	}
	return loadProfileRecord{
		ID:           p.ID,
		PowerPlantID: p.PowerPlantID,
		Name:         p.Name,
		Priority:     p.Priority,
		Builtin:      p.Builtin,
		ConfigJSON:   raw,
	}, nil
}

// ListProfiles returns a plant's profiles sorted by priority descending.
// Built-in profiles are included (LoadProfile.Builtin != "").
func (s *Store) ListProfiles(ctx context.Context, plantID string) ([]model.LoadProfile, error) {
	var recs []loadProfileRecord
	if err := s.db.WithContext(ctx).Where("power_plant_id = ?", plantID).
		Order("priority DESC").Find(&recs).Error; err != nil {
		return nil, err
	}
	out := make([]model.LoadProfile, 0, len(recs))
	for _, r := range recs {
		p, err := r.toModel()
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *Store) GetProfile(ctx context.Context, id string) (model.LoadProfile, error) {
	var rec loadProfileRecord
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&rec).Error; err != nil {
		return model.LoadProfile{}, notFound(err)
	}
	return rec.toModel()
}

// CreateProfile inserts with priority = max(priority)+1 and returns the stored profile.
func (s *Store) CreateProfile(ctx context.Context, p model.LoadProfile) (model.LoadProfile, error) {
	if p.ID == "" {
		p.ID = model.NewID()
	}
	now := time.Now().UTC()
	p.CreatedAt = now
	p.UpdatedAt = now
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var maxPriority int
		var recs []loadProfileRecord
		if err := tx.Model(&loadProfileRecord{}).Where("power_plant_id = ?", p.PowerPlantID).
			Select("priority").Order("priority DESC").Limit(1).Find(&recs).Error; err != nil {
			return err
		}
		if len(recs) > 0 {
			maxPriority = recs[0].Priority
		}
		p.Priority = maxPriority + 1
		rec, err := fromModelProfile(p)
		if err != nil {
			return err
		}
		rec.CreatedAt = ms(now)
		rec.UpdatedAt = ms(now)
		return tx.Create(&rec).Error
	})
	if err != nil {
		return model.LoadProfile{}, err
	}
	return s.GetProfile(ctx, p.ID)
}

// UpdateProfile updates everything except priority.
func (s *Store) UpdateProfile(ctx context.Context, p model.LoadProfile) error {
	rec, err := fromModelProfile(p)
	if err != nil {
		return err
	}
	res := s.db.WithContext(ctx).Model(&loadProfileRecord{}).Where("id = ?", p.ID).Updates(map[string]any{
		"power_plant_id": rec.PowerPlantID,
		"name":           rec.Name,
		"builtin":        rec.Builtin,
		"config_json":    rec.ConfigJSON,
		"updated_at":     ms(time.Now().UTC()),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteProfile(ctx context.Context, id string) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&loadProfileRecord{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ReorderProfiles assigns priorities n..1 following ids (highest first).
func (s *Store) ReorderProfiles(ctx context.Context, plantID string, ids []string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		n := len(ids)
		// First move every priority to a negative value to avoid violating
		// the unique (plant, priority) constraint during reassignment.
		for i, id := range ids {
			if err := tx.Model(&loadProfileRecord{}).Where("id = ? AND power_plant_id = ?", id, plantID).
				Update("priority", -(i + 1)).Error; err != nil {
				return err
			}
		}
		for i, id := range ids {
			if err := tx.Model(&loadProfileRecord{}).Where("id = ? AND power_plant_id = ?", id, plantID).
				Update("priority", n-i).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// ---------------------------------------------------------------------------
// Scenarios
// ---------------------------------------------------------------------------

func (r scenarioRecord) toModel() (model.Scenario, error) {
	var cfg struct {
		Loads []model.ScenarioLoad `json:"loads"`
	}
	if err := json.Unmarshal([]byte(r.ConfigJSON), &cfg); err != nil {
		return model.Scenario{}, err
	}
	if cfg.Loads == nil {
		cfg.Loads = []model.ScenarioLoad{}
	}
	sc := model.Scenario{
		ID:           r.ID,
		PowerPlantID: r.PowerPlantID,
		Name:         r.Name,
		Loads:        cfg.Loads,
		FinishedAt:   fromMSPtr(r.FinishedAt),
		CreatedAt:    fromMS(r.CreatedAt),
		UpdatedAt:    fromMS(r.UpdatedAt),
	}
	if r.ActiveStartDay != "" {
		sc.Activation = &model.ScenarioActivation{StartDay: r.ActiveStartDay}
		if r.ActivatedAt != nil {
			sc.Activation.ActivatedAt = fromMS(*r.ActivatedAt)
		}
	}
	return sc, nil
}

func fromModelScenario(sc model.Scenario) (scenarioRecord, error) {
	raw, err := json.Marshal(struct {
		Loads []model.ScenarioLoad `json:"loads"`
	}{Loads: sc.Loads})
	if err != nil {
		return scenarioRecord{}, err
	}
	rec := scenarioRecord{
		ID:           sc.ID,
		PowerPlantID: sc.PowerPlantID,
		Name:         sc.Name,
		ConfigJSON:   string(raw),
		FinishedAt:   msPtr(sc.FinishedAt),
		CreatedAt:    ms(sc.CreatedAt),
		UpdatedAt:    ms(sc.UpdatedAt),
	}
	if sc.Activation != nil {
		rec.ActiveStartDay = sc.Activation.StartDay
		t := ms(sc.Activation.ActivatedAt)
		rec.ActivatedAt = &t
	}
	return rec, nil
}

// ListScenarios returns a plant's scenarios ordered by name (case-insensitive), then ID.
func (s *Store) ListScenarios(ctx context.Context, plantID string) ([]model.Scenario, error) {
	var recs []scenarioRecord
	if err := s.db.WithContext(ctx).Where("power_plant_id = ?", plantID).
		Order("name COLLATE NOCASE, id").Find(&recs).Error; err != nil {
		return nil, err
	}
	return scenarioModels(recs)
}

// ActiveScenarios returns the plant's active scenarios, earliest activated first.
func (s *Store) ActiveScenarios(ctx context.Context, plantID string) ([]model.Scenario, error) {
	var recs []scenarioRecord
	if err := s.db.WithContext(ctx).Where("power_plant_id = ? AND active_start_day <> ''", plantID).
		Order("activated_at, id").Find(&recs).Error; err != nil {
		return nil, err
	}
	return scenarioModels(recs)
}

func scenarioModels(recs []scenarioRecord) ([]model.Scenario, error) {
	out := make([]model.Scenario, 0, len(recs))
	for _, r := range recs {
		sc, err := r.toModel()
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, nil
}

func (s *Store) GetScenario(ctx context.Context, id string) (model.Scenario, error) {
	var rec scenarioRecord
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&rec).Error; err != nil {
		return model.Scenario{}, notFound(err)
	}
	return rec.toModel()
}

// CreateScenario inserts an inactive scenario and returns the stored row.
func (s *Store) CreateScenario(ctx context.Context, sc model.Scenario) (model.Scenario, error) {
	if sc.ID == "" {
		sc.ID = model.NewID()
	}
	now := time.Now().UTC()
	sc.CreatedAt = now
	sc.UpdatedAt = now
	sc.Activation = nil
	sc.FinishedAt = nil
	rec, err := fromModelScenario(sc)
	if err != nil {
		return model.Scenario{}, err
	}
	rec.ActiveStartDay = ""
	rec.ActivatedAt = nil
	rec.FinishedAt = nil
	rec.CreatedAt = ms(now)
	rec.UpdatedAt = ms(now)
	if err := s.db.WithContext(ctx).Create(&rec).Error; err != nil {
		return model.Scenario{}, err
	}
	return s.GetScenario(ctx, sc.ID)
}

// UpdateScenario updates the name and loads only.
func (s *Store) UpdateScenario(ctx context.Context, sc model.Scenario) error {
	raw, err := json.Marshal(struct {
		Loads []model.ScenarioLoad `json:"loads"`
	}{Loads: sc.Loads})
	if err != nil {
		return err
	}
	res := s.db.WithContext(ctx).Model(&scenarioRecord{}).Where("id = ?", sc.ID).Updates(map[string]any{
		"name":        sc.Name,
		"config_json": string(raw),
		"updated_at":  ms(time.Now().UTC()),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// SetScenarioActivation sets or clears a scenario's activation. A nil a means
// inactive; finishedAt is written as given. It does not change updated_at.
func (s *Store) SetScenarioActivation(ctx context.Context, id string, a *model.ScenarioActivation, finishedAt *time.Time) error {
	startDay := ""
	var activatedAt any
	if a != nil {
		startDay = a.StartDay
		activatedAt = ms(a.ActivatedAt)
	}
	res := s.db.WithContext(ctx).Model(&scenarioRecord{}).Where("id = ?", id).Updates(map[string]any{
		"active_start_day": startDay,
		"activated_at":     activatedAt,
		"finished_at":      msPtr(finishedAt),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteScenario(ctx context.Context, id string) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&scenarioRecord{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ScenariosUsingProfile returns the plant's scenarios with a profile load for profileID.
func (s *Store) ScenariosUsingProfile(ctx context.Context, plantID, profileID string) ([]model.Scenario, error) {
	all, err := s.ListScenarios(ctx, plantID)
	if err != nil {
		return nil, err
	}
	out := make([]model.Scenario, 0)
	for _, sc := range all {
		for _, l := range sc.Loads {
			if l.Kind == model.ScenarioLoadProfile && l.ProfileID == profileID {
				out = append(out, sc)
				break
			}
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Snapshots and weather (M5)
// ---------------------------------------------------------------------------

func (s *Store) LatestInverterSnapshotTime(ctx context.Context, instanceID string) (time.Time, bool, error) {
	var recs []inverterSnapshotRecord
	if err := s.db.WithContext(ctx).Where("plugin_instance_id = ?", instanceID).
		Order("ts DESC").Limit(1).Find(&recs).Error; err != nil {
		return time.Time{}, false, err
	}
	if len(recs) == 0 {
		return time.Time{}, false, nil
	}
	return fromMS(recs[0].TS), true, nil
}

func (s *Store) InsertInverterSnapshots(ctx context.Context, snaps []model.InverterSnapshot) error {
	if len(snaps) == 0 {
		return nil
	}
	recs := make([]inverterSnapshotRecord, 0, len(snaps))
	for _, sn := range snaps {
		recs = append(recs, inverterSnapshotRecord{
			PluginInstanceID: sn.PluginInstanceID,
			TS:               ms(sn.Timestamp),
			SOC:              sn.StateOfChargePct,
			PVW:              sn.PVPowerW,
			LoadW:            sn.LoadPowerW,
			BatteryW:         sn.BatteryPowerW,
			Curtailed:        sn.Curtailed,
		})
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&recs).Error
}

// LatestInverterSnapshot returns the newest snapshot with ts >= since.
func (s *Store) LatestInverterSnapshot(ctx context.Context, instanceID string, since time.Time) (model.InverterSnapshot, bool, error) {
	var recs []inverterSnapshotRecord
	if err := s.db.WithContext(ctx).Where("plugin_instance_id = ? AND ts >= ?", instanceID, ms(since)).
		Order("ts DESC").Limit(1).Find(&recs).Error; err != nil {
		return model.InverterSnapshot{}, false, err
	}
	if len(recs) == 0 {
		return model.InverterSnapshot{}, false, nil
	}
	r := recs[0]
	return model.InverterSnapshot{
		PluginInstanceID: r.PluginInstanceID,
		Timestamp:        fromMS(r.TS),
		StateOfChargePct: r.SOC,
		PVPowerW:         r.PVW,
		LoadPowerW:       r.LoadW,
		BatteryPowerW:    r.BatteryW,
		Curtailed:        r.Curtailed,
	}, true, nil
}

func (s *Store) LatestPlantSnapshot(ctx context.Context, plantID string) (model.PlantSnapshot, bool, error) {
	var recs []plantSnapshotRecord
	if err := s.db.WithContext(ctx).Where("power_plant_id = ?", plantID).
		Order("ts DESC").Limit(1).Find(&recs).Error; err != nil {
		return model.PlantSnapshot{}, false, err
	}
	if len(recs) == 0 {
		return model.PlantSnapshot{}, false, nil
	}
	r := recs[0]
	return model.PlantSnapshot{
		PowerPlantID:     r.PowerPlantID,
		Timestamp:        fromMS(r.TS),
		StateOfChargePct: r.SOC,
		PVPowerW:         r.PVW,
		LoadPowerW:       r.LoadW,
		BatteryPowerW:    r.BatteryW,
		Curtailed:        r.Curtailed,
		Backfilled:       r.Backfilled,
	}, true, nil
}

func (s *Store) UpsertPlantSnapshot(ctx context.Context, snap model.PlantSnapshot) error {
	return s.UpsertPlantSnapshots(ctx, []model.PlantSnapshot{snap})
}

// UpsertPlantSnapshots stores several plant snapshots in batches.
func (s *Store) UpsertPlantSnapshots(ctx context.Context, snaps []model.PlantSnapshot) error {
	const batchSize = 500
	for start := 0; start < len(snaps); start += batchSize {
		end := start + batchSize
		if end > len(snaps) {
			end = len(snaps)
		}
		recs := make([]plantSnapshotRecord, 0, end-start)
		for _, snap := range snaps[start:end] {
			recs = append(recs, plantSnapshotRecord{
				PowerPlantID: snap.PowerPlantID,
				TS:           ms(snap.Timestamp),
				SOC:          snap.StateOfChargePct,
				PVW:          snap.PVPowerW,
				LoadW:        snap.LoadPowerW,
				BatteryW:     snap.BatteryPowerW,
				Curtailed:    snap.Curtailed,
				Backfilled:   snap.Backfilled,
			})
		}
		if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "power_plant_id"}, {Name: "ts"}},
			DoUpdates: clause.AssignmentColumns([]string{"soc", "pv_w", "load_w", "battery_w", "curtailed", "backfilled"}),
		}).Create(&recs).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) PlantSnapshots(ctx context.Context, plantID string, from, to time.Time) ([]model.PlantSnapshot, error) {
	var recs []plantSnapshotRecord
	if err := s.db.WithContext(ctx).Where("power_plant_id = ? AND ts >= ? AND ts < ?", plantID, ms(from), ms(to)).
		Order("ts ASC").Find(&recs).Error; err != nil {
		return nil, err
	}
	out := make([]model.PlantSnapshot, 0, len(recs))
	for _, r := range recs {
		out = append(out, model.PlantSnapshot{
			PowerPlantID:     r.PowerPlantID,
			Timestamp:        fromMS(r.TS),
			StateOfChargePct: r.SOC,
			PVPowerW:         r.PVW,
			LoadPowerW:       r.LoadW,
			BatteryPowerW:    r.BatteryW,
			Curtailed:        r.Curtailed,
			Backfilled:       r.Backfilled,
		})
	}
	return out, nil
}

// RollupHour recomputes plant_hourly for the hour starting at hourStart.
// Uses the raw SQL in docs/spec/04-ingestion.md § Hourly rollup via
// s.db.WithContext(ctx).Exec(...) (the one place raw SQL is allowed).
func (s *Store) RollupHour(ctx context.Context, plantID string, hourStart time.Time) error {
	hourStart = hourStart.UTC().Truncate(time.Hour)
	h := ms(hourStart)
	var n int64
	if err := s.db.WithContext(ctx).Model(&plantSnapshotRecord{}).
		Where("power_plant_id = ? AND ts >= ? AND ts < ?", plantID, h, h+3600000).
		Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return s.db.WithContext(ctx).Where("power_plant_id = ? AND hour_start = ?", plantID, h).
			Delete(&plantHourlyRecord{}).Error
	}
	const q = `INSERT INTO plant_hourly (power_plant_id, hour_start, samples, soc_avg, soc_max, pv_avg_w,
		load_avg_w, battery_avg_w, curtailed_reported, backfilled)
	SELECT ?, ?, COUNT(*), AVG(soc), MAX(soc), AVG(pv_w), AVG(load_w), AVG(battery_w),
	       MAX(COALESCE(curtailed, 0)), MIN(backfilled)
	FROM plant_snapshots
	WHERE power_plant_id = ? AND ts >= ? AND ts < ? + 3600000
	ON CONFLICT(power_plant_id, hour_start) DO UPDATE SET
	  samples = excluded.samples, soc_avg = excluded.soc_avg, soc_max = excluded.soc_max,
	  pv_avg_w = excluded.pv_avg_w, load_avg_w = excluded.load_avg_w,
	  battery_avg_w = excluded.battery_avg_w, curtailed_reported = excluded.curtailed_reported,
	  backfilled = excluded.backfilled;`
	return s.db.WithContext(ctx).Exec(q, plantID, h, plantID, h, h).Error
}

func (s *Store) PlantHourly(ctx context.Context, plantID string, from, to time.Time) ([]model.PlantHourly, error) {
	var recs []plantHourlyRecord
	if err := s.db.WithContext(ctx).Where("power_plant_id = ? AND hour_start >= ? AND hour_start < ?", plantID, ms(from), ms(to)).
		Order("hour_start ASC").Find(&recs).Error; err != nil {
		return nil, err
	}
	out := make([]model.PlantHourly, 0, len(recs))
	for _, r := range recs {
		out = append(out, model.PlantHourly{
			PowerPlantID:      r.PowerPlantID,
			HourStart:         fromMS(r.HourStart),
			Samples:           r.Samples,
			SOCAvgPct:         r.SOCAvg,
			SOCMaxPct:         r.SOCMax,
			PVAvgW:            r.PVAvgW,
			LoadAvgW:          r.LoadAvgW,
			BatteryAvgW:       r.BatteryAvgW,
			CurtailedReported: r.CurtailedReported,
			PVPredictedRawW:   r.PVPredictedRawW,
			Curtailed:         r.Curtailed,
			Backfilled:        r.Backfilled,
		})
	}
	return out, nil
}

// SetHourlyCalibration stores pv_predicted_raw_w and curtailed for an hour.
func (s *Store) SetHourlyCalibration(ctx context.Context, plantID string, hourStart time.Time, predictedRawW float64, curtailed bool) error {
	return s.db.WithContext(ctx).Model(&plantHourlyRecord{}).
		Where("power_plant_id = ? AND hour_start = ?", plantID, ms(hourStart)).
		Updates(map[string]any{"pv_predicted_raw_w": predictedRawW, "curtailed": curtailed}).Error
}

func (s *Store) UpsertWeatherSnapshots(ctx context.Context, snaps []model.WeatherSnapshot) error {
	if len(snaps) == 0 {
		return nil
	}
	recs := make([]weatherRecord, 0, len(snaps))
	for _, sn := range snaps {
		raw, err := marshalRaw(sn.Values)
		if err != nil {
			return err
		}
		recs = append(recs, weatherRecord{
			PowerPlantID: sn.PowerPlantID,
			Kind:         sn.Kind,
			IssuedAt:     ms(sn.IssuedAt),
			PeriodStart:  ms(sn.PeriodStart),
			PeriodEnd:    ms(sn.PeriodEnd),
			Source:       sn.Source,
			DataJSON:     raw,
		})
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "power_plant_id"}, {Name: "kind"}, {Name: "issued_at"}, {Name: "period_start"}},
		DoUpdates: clause.AssignmentColumns([]string{"period_end", "source", "data_json"}),
	}).Create(&recs).Error
}

// WeatherForRange returns one snapshot per period_start overlapping
// [from, to): observation preferred, else newest forecast.
// See docs/spec/04-ingestion.md § Weather lookup.
func (s *Store) WeatherForRange(ctx context.Context, plantID string, from, to time.Time) ([]model.WeatherSnapshot, error) {
	var recs []weatherRecord
	if err := s.db.WithContext(ctx).
		Where("power_plant_id = ? AND period_start < ? AND period_end > ?", plantID, ms(to), ms(from)).
		Order("period_start ASC").Find(&recs).Error; err != nil {
		return nil, err
	}
	byStart := map[int64]weatherRecord{}
	order := make([]int64, 0, len(recs))
	for _, r := range recs {
		cur, ok := byStart[r.PeriodStart]
		if !ok {
			byStart[r.PeriodStart] = r
			order = append(order, r.PeriodStart)
			continue
		}
		if cur.Kind == model.WeatherKindObservation {
			continue
		}
		if r.Kind == model.WeatherKindObservation || r.IssuedAt > cur.IssuedAt {
			byStart[r.PeriodStart] = r
		}
	}
	out := make([]model.WeatherSnapshot, 0, len(order))
	for _, start := range order {
		r := byStart[start]
		var values model.WeatherValues
		if err := json.Unmarshal([]byte(r.DataJSON), &values); err != nil {
			return nil, fmt.Errorf("decoding weather for plant %s: %w", plantID, err)
		}
		out = append(out, model.WeatherSnapshot{
			PowerPlantID: r.PowerPlantID,
			Source:       r.Source,
			Kind:         r.Kind,
			IssuedAt:     fromMS(r.IssuedAt),
			PeriodStart:  fromMS(r.PeriodStart),
			PeriodEnd:    fromMS(r.PeriodEnd),
			Values:       values,
		})
	}
	return out, nil
}

// LatestWeatherIssuedAt returns the newest issued_at for a plant.
func (s *Store) LatestWeatherIssuedAt(ctx context.Context, plantID string) (time.Time, bool, error) {
	var recs []weatherRecord
	if err := s.db.WithContext(ctx).Where("power_plant_id = ?", plantID).
		Order("issued_at DESC").Limit(1).Find(&recs).Error; err != nil {
		return time.Time{}, false, err
	}
	if len(recs) == 0 {
		return time.Time{}, false, nil
	}
	return fromMS(recs[0].IssuedAt), true, nil
}

// ---------------------------------------------------------------------------
// Forecasts, predictions, profile state (M7, M9)
// ---------------------------------------------------------------------------

func (s *Store) SaveForecast(ctx context.Context, f model.Forecast) error {
	raw, err := marshalRaw(f)
	if err != nil {
		return err
	}
	rec := forecastRecord{
		PowerPlantID: f.PowerPlantID,
		GeneratedAt:  ms(f.GeneratedAt),
		DataJSON:     raw,
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "power_plant_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"generated_at", "data_json"}),
	}).Create(&rec).Error
}

func (s *Store) GetForecast(ctx context.Context, plantID string) (model.Forecast, error) {
	var rec forecastRecord
	if err := s.db.WithContext(ctx).Where("power_plant_id = ?", plantID).First(&rec).Error; err != nil {
		return model.Forecast{}, notFound(err)
	}
	var f model.Forecast
	if err := json.Unmarshal([]byte(rec.DataJSON), &f); err != nil {
		return model.Forecast{}, err
	}
	if f.Steps == nil {
		f.Steps = []model.ForecastStep{}
	}
	if f.Events == nil {
		f.Events = []model.Event{}
	}
	if f.Scenarios == nil {
		f.Scenarios = []model.ScenarioLoadResult{}
	}
	return f, nil
}

// UpsertPVPredictions stores hourly predictions (see docs/spec/05-pv-model.md).
func (s *Store) UpsertPVPredictions(ctx context.Context, plantID string, generatedAt time.Time, hourly map[time.Time]float64) error {
	if len(hourly) == 0 {
		return nil
	}
	recs := make([]pvPredictionRecord, 0, len(hourly))
	for hour, w := range hourly {
		recs = append(recs, pvPredictionRecord{
			PowerPlantID: plantID,
			HourStart:    ms(hour),
			PredictedW:   w,
			GeneratedAt:  ms(generatedAt),
		})
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "power_plant_id"}, {Name: "hour_start"}},
		DoUpdates: clause.AssignmentColumns([]string{"predicted_w", "generated_at"}),
	}).Create(&recs).Error
}

// AccuracyRow is one row of the accuracy endpoint.
type AccuracyRow struct {
	HourStart  time.Time `json:"hour_start"`
	PredictedW float64   `json:"predicted_w"`
	ActualW    float64   `json:"actual_w"`
	Curtailed  bool      `json:"curtailed"`
	Backfilled bool      `json:"backfilled"`
}

// Accuracy compares hourly PV predictions with actual PV. Hours that came from
// a history backfill have no day-ahead forecast, so their prediction is a
// retrospective PV-model estimate from the measured weather.
func (s *Store) Accuracy(ctx context.Context, plantID string, from, to time.Time) ([]AccuracyRow, error) {
	type row struct {
		HourStart  int64
		PredictedW float64
		ActualW    float64
		Curtailed  bool
		Backfilled bool
	}
	var rows []row
	err := s.db.WithContext(ctx).
		Table("plant_hourly AS h").
		Select("h.hour_start AS hour_start, "+
			"COALESCE(p.predicted_w, h.pv_predicted_raw_w * COALESCE(pl.calibration_factor, 1)) AS predicted_w, "+
			"h.pv_avg_w AS actual_w, COALESCE(h.curtailed, 0) AS curtailed, h.backfilled AS backfilled").
		Joins("JOIN power_plants pl ON pl.id = h.power_plant_id").
		Joins("LEFT JOIN pv_predictions p ON p.power_plant_id = h.power_plant_id AND p.hour_start = h.hour_start").
		Where("h.power_plant_id = ? AND h.hour_start >= ? AND h.hour_start < ?", plantID, ms(from), ms(to)).
		Where("p.predicted_w IS NOT NULL OR (h.backfilled = ? AND h.pv_predicted_raw_w IS NOT NULL)", true).
		Order("h.hour_start ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]AccuracyRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, AccuracyRow{
			HourStart:  fromMS(r.HourStart),
			PredictedW: r.PredictedW,
			ActualW:    r.ActualW,
			Curtailed:  r.Curtailed,
			Backfilled: r.Backfilled,
		})
	}
	return out, nil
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
	rec := profileStateRecord{
		ProfileID: e.ProfileID,
		TS:        ms(e.Time),
		Source:    e.Source,
		Running:   e.Running,
		PowerW:    e.PowerW,
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&rec).Error
}

// ProfileStates returns log rows for a profile in [from, to) plus the last
// row before from (if any), ordered by time. source "" means any source.
func (s *Store) ProfileStates(ctx context.Context, profileID, source string, from, to time.Time) ([]ProfileStateEntry, error) {
	base := func() *gorm.DB {
		q := s.db.WithContext(ctx).Model(&profileStateRecord{}).Where("profile_id = ?", profileID)
		if source != "" {
			q = q.Where("source = ?", source)
		}
		return q
	}
	var before []profileStateRecord
	if err := base().Where("ts < ?", ms(from)).Order("ts DESC").Limit(1).Find(&before).Error; err != nil {
		return nil, err
	}
	var inRange []profileStateRecord
	if err := base().Where("ts >= ? AND ts < ?", ms(from), ms(to)).Order("ts ASC").Find(&inRange).Error; err != nil {
		return nil, err
	}
	recs := make([]profileStateRecord, 0, len(before)+len(inRange))
	if len(before) > 0 {
		recs = append(recs, before[0])
	}
	for _, r := range inRange {
		if len(recs) > 0 && recs[len(recs)-1].TS == r.TS {
			continue
		}
		recs = append(recs, r)
	}
	out := make([]ProfileStateEntry, 0, len(recs))
	for _, r := range recs {
		out = append(out, ProfileStateEntry{
			ProfileID: r.ProfileID,
			Time:      fromMS(r.TS),
			Source:    r.Source,
			Running:   r.Running,
			PowerW:    r.PowerW,
		})
	}
	return out, nil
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
	var rec controlStateRecord
	err := s.db.WithContext(ctx).Where("profile_id = ?", profileID).First(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ControlState{}, false, nil
	}
	if err != nil {
		return ControlState{}, false, err
	}
	return ControlState{
		ProfileID:                rec.ProfileID,
		AppliedRunning:           rec.AppliedRunning,
		AppliedAt:                fromMS(rec.AppliedAt),
		ManualOverride:           rec.ManualOverride,
		AppliedRunningAtOverride: rec.AppliedRunningAtOverride,
		LastError:                rec.LastError,
	}, true, nil
}

func (s *Store) UpsertControlState(ctx context.Context, cs ControlState) error {
	rec := controlStateRecord{
		ProfileID:                cs.ProfileID,
		AppliedRunning:           cs.AppliedRunning,
		AppliedAt:                ms(cs.AppliedAt),
		ManualOverride:           cs.ManualOverride,
		AppliedRunningAtOverride: cs.AppliedRunningAtOverride,
		LastError:                cs.LastError,
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "profile_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"applied_running", "applied_at", "manual_override", "applied_running_at_override", "last_error"}),
	}).Create(&rec).Error
}

func (s *Store) DeleteControlState(ctx context.Context, profileID string) error {
	return s.db.WithContext(ctx).Where("profile_id = ?", profileID).Delete(&controlStateRecord{}).Error
}

// ---------------------------------------------------------------------------
// Alerts (M8)
// ---------------------------------------------------------------------------

func (r alertRecord) toModel() model.Alert {
	return model.Alert{
		ID:           r.ID,
		Key:          r.Key,
		PowerPlantID: r.PowerPlantID,
		Type:         r.Type,
		Severity:     r.Severity,
		SubjectID:    r.SubjectID,
		LocalDay:     r.LocalDay,
		State:        r.State,
		Expired:      r.Expired,
		Title:        r.Title,
		Message:      r.Message,
		EventTime:    fromMSPtr(r.EventTime),
		FirstSeenAt:  fromMS(r.FirstSeenAt),
		LastSeenAt:   fromMS(r.LastSeenAt),
		ActivatedAt:  fromMS(r.ActivatedAt),
		ResolvedAt:   fromMSPtr(r.ResolvedAt),
	}
}

func fromModelAlert(a model.Alert) alertRecord {
	return alertRecord{
		ID:           a.ID,
		Key:          a.Key,
		PowerPlantID: a.PowerPlantID,
		Type:         a.Type,
		Severity:     a.Severity,
		SubjectID:    a.SubjectID,
		LocalDay:     a.LocalDay,
		State:        a.State,
		Expired:      a.Expired,
		Title:        a.Title,
		Message:      a.Message,
		EventTime:    msPtr(a.EventTime),
		FirstSeenAt:  ms(a.FirstSeenAt),
		LastSeenAt:   ms(a.LastSeenAt),
		ActivatedAt:  ms(a.ActivatedAt),
		ResolvedAt:   msPtr(a.ResolvedAt),
	}
}

func (s *Store) GetAlertByKey(ctx context.Context, key string) (model.Alert, bool, error) {
	var rec alertRecord
	err := s.db.WithContext(ctx).Where("key = ?", key).First(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Alert{}, false, nil
	}
	if err != nil {
		return model.Alert{}, false, err
	}
	return rec.toModel(), true, nil
}

func (s *Store) GetAlert(ctx context.Context, id string) (model.Alert, error) {
	var rec alertRecord
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&rec).Error; err != nil {
		return model.Alert{}, notFound(err)
	}
	return rec.toModel(), nil
}

func (s *Store) UpsertAlert(ctx context.Context, a model.Alert) error {
	rec := fromModelAlert(a)
	return s.db.WithContext(ctx).Save(&rec).Error
}

// ListAlerts filters by plant ("" = all) and state ("" = all).
func (s *Store) ListAlerts(ctx context.Context, plantID, state string, limit int) ([]model.Alert, error) {
	q := s.db.WithContext(ctx).Model(&alertRecord{})
	if plantID != "" {
		q = q.Where("power_plant_id = ?", plantID)
	}
	if state != "" {
		q = q.Where("state = ?", state)
	}
	q = q.Order("last_seen_at DESC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	var recs []alertRecord
	if err := q.Find(&recs).Error; err != nil {
		return nil, err
	}
	out := make([]model.Alert, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.toModel())
	}
	return out, nil
}

func (s *Store) ListDeliveries(ctx context.Context, alertID string) ([]model.AlertDelivery, error) {
	var recs []alertDeliveryRecord
	if err := s.db.WithContext(ctx).Where("alert_id = ?", alertID).
		Order("created_at ASC").Find(&recs).Error; err != nil {
		return nil, err
	}
	out := make([]model.AlertDelivery, 0, len(recs))
	for _, r := range recs {
		out = append(out, model.AlertDelivery{
			AlertID:          r.AlertID,
			PluginInstanceID: r.PluginInstanceID,
			State:            r.State,
			Status:           r.Status,
			ActivatedAt:      fromMS(r.ActivatedAt),
			Attempts:         r.Attempts,
			NextAttemptAt:    fromMS(r.NextAttemptAt),
			LastError:        r.LastError,
			SentAt:           fromMSPtr(r.SentAt),
		})
	}
	return out, nil
}

// InsertDeliveryIfMissing inserts a delivery unless its primary key exists.
func (s *Store) InsertDeliveryIfMissing(ctx context.Context, d model.AlertDelivery) error {
	rec := alertDeliveryRecord{
		AlertID:          d.AlertID,
		PluginInstanceID: d.PluginInstanceID,
		State:            d.State,
		ActivatedAt:      ms(d.ActivatedAt),
		Status:           d.Status,
		Attempts:         d.Attempts,
		NextAttemptAt:    ms(d.NextAttemptAt),
		LastError:        d.LastError,
		SentAt:           msPtr(d.SentAt),
		CreatedAt:        ms(time.Now().UTC()),
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&rec).Error
}

// DueDeliveries returns pending deliveries whose next_attempt_at has passed.
func (s *Store) DueDeliveries(ctx context.Context, now time.Time) ([]model.AlertDelivery, error) {
	var recs []alertDeliveryRecord
	if err := s.db.WithContext(ctx).
		Where("status = ? AND next_attempt_at <= ?", "pending", ms(now)).
		Order("next_attempt_at ASC").Find(&recs).Error; err != nil {
		return nil, err
	}
	out := make([]model.AlertDelivery, 0, len(recs))
	for _, r := range recs {
		out = append(out, model.AlertDelivery{
			AlertID:          r.AlertID,
			PluginInstanceID: r.PluginInstanceID,
			State:            r.State,
			Status:           r.Status,
			ActivatedAt:      fromMS(r.ActivatedAt),
			Attempts:         r.Attempts,
			NextAttemptAt:    fromMS(r.NextAttemptAt),
			LastError:        r.LastError,
			SentAt:           fromMSPtr(r.SentAt),
		})
	}
	return out, nil
}

func (s *Store) UpdateDelivery(ctx context.Context, d model.AlertDelivery) error {
	rec := alertDeliveryRecord{
		AlertID:          d.AlertID,
		PluginInstanceID: d.PluginInstanceID,
		State:            d.State,
		ActivatedAt:      ms(d.ActivatedAt),
		Status:           d.Status,
		Attempts:         d.Attempts,
		NextAttemptAt:    ms(d.NextAttemptAt),
		LastError:        d.LastError,
		SentAt:           msPtr(d.SentAt),
	}
	return s.db.WithContext(ctx).Model(&alertDeliveryRecord{}).
		Where("alert_id = ? AND plugin_instance_id = ? AND state = ? AND activated_at = ?",
			rec.AlertID, rec.PluginInstanceID, rec.State, rec.ActivatedAt).
		Updates(map[string]any{
			"status":          rec.Status,
			"attempts":        rec.Attempts,
			"next_attempt_at": rec.NextAttemptAt,
			"last_error":      rec.LastError,
			"sent_at":         rec.SentAt,
		}).Error
}

// ---------------------------------------------------------------------------
// Retention (M5)
// ---------------------------------------------------------------------------

// ApplyRetention deletes old rows per docs/spec/02-data.md § Retention.
func (s *Store) ApplyRetention(ctx context.Context, now time.Time) error {
	if err := s.deleteBatches(ctx, func(q *gorm.DB) *gorm.DB {
		return q.Model(&inverterSnapshotRecord{}).Where("ts < ?", ms(now.AddDate(0, 0, -90)))
	}, &inverterSnapshotRecord{}); err != nil {
		return err
	}
	if err := s.deleteBatches(ctx, func(q *gorm.DB) *gorm.DB {
		return q.Model(&plantSnapshotRecord{}).Where("ts < ?", ms(now.AddDate(0, 0, -90)))
	}, &plantSnapshotRecord{}); err != nil {
		return err
	}
	if err := s.deleteBatches(ctx, func(q *gorm.DB) *gorm.DB {
		return q.Model(&weatherRecord{}).Where("kind = ? AND issued_at < ?", model.WeatherKindForecast, ms(now.AddDate(0, 0, -7)))
	}, &weatherRecord{}); err != nil {
		return err
	}
	if err := s.deleteBatches(ctx, func(q *gorm.DB) *gorm.DB {
		return q.Model(&weatherRecord{}).Where("kind = ? AND period_start < ?", model.WeatherKindObservation, ms(now.AddDate(0, 0, -400)))
	}, &weatherRecord{}); err != nil {
		return err
	}
	if err := s.deleteBatches(ctx, func(q *gorm.DB) *gorm.DB {
		return q.Model(&pvPredictionRecord{}).Where("hour_start < ?", ms(now.AddDate(0, 0, -400)))
	}, &pvPredictionRecord{}); err != nil {
		return err
	}
	if err := s.deleteBatches(ctx, func(q *gorm.DB) *gorm.DB {
		return q.Model(&profileStateRecord{}).Where("ts < ?", ms(now.AddDate(0, 0, -90)))
	}, &profileStateRecord{}); err != nil {
		return err
	}
	// Resolved alerts older than 90 days and their deliveries.
	cutoff := ms(now.AddDate(0, 0, -90))
	for {
		var ids []string
		if err := s.db.WithContext(ctx).Model(&alertRecord{}).Select("id").
			Where("state = ? AND resolved_at IS NOT NULL AND resolved_at < ?", model.AlertStateResolved, cutoff).
			Limit(10000).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		if err := s.db.WithContext(ctx).Where("alert_id IN ?", ids).Delete(&alertDeliveryRecord{}).Error; err != nil {
			return err
		}
		if err := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&alertRecord{}).Error; err != nil {
			return err
		}
	}
	return s.deleteBatches(ctx, func(q *gorm.DB) *gorm.DB {
		return q.Model(&sessionRecord{}).Where("expires_at < ?", ms(now))
	}, &sessionRecord{})
}

func (s *Store) deleteBatches(ctx context.Context, build func(*gorm.DB) *gorm.DB, rec any) error {
	for {
		var rows []struct {
			Rowid int64 `gorm:"column:rowid"`
		}
		if err := build(s.db.WithContext(ctx)).Select("rowid").Limit(10000).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		ids := make([]int64, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.Rowid)
		}
		res := s.db.WithContext(ctx).Where("rowid IN ?", ids).Delete(rec)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
	}
}
