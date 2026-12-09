package store

// GORM record types: one struct per table. These are the authoritative
// schema (see docs/spec/02-data.md § Database). They are internal to the
// store; the rest of the app uses internal/model types. Convert with the
// toModel/fromModel helpers next to each store method.
//
// Conventions:
//   - Times are int64 Unix milliseconds (column suffix "_at" or "ts").
//   - Booleans are bool (GORM stores 0/1). Nullable values are pointers.
//   - Config objects are JSON text in a ConfigJSON / DataJSON column.
//   - Every struct has a TableName method so table names never depend on
//     GORM's pluralization rules.
//   - Foreign keys use `constraint:OnDelete:CASCADE` on the parent side via
//     the explicit `foreignKey` tags below.

type userRecord struct {
	ID           int    `gorm:"primaryKey;check:id = 1"`
	PasswordHash string `gorm:"not null"`
	CreatedAt    int64  `gorm:"not null;autoCreateTime:milli"`
}

func (userRecord) TableName() string { return "users" }

type sessionRecord struct {
	TokenHash string `gorm:"primaryKey"`
	CreatedAt int64  `gorm:"not null;autoCreateTime:milli"`
	ExpiresAt int64  `gorm:"not null;index"`
}

func (sessionRecord) TableName() string { return "sessions" }

type pluginInstanceRecord struct {
	ID                  string `gorm:"primaryKey"`
	PluginName          string `gorm:"not null;index"`
	Type                string `gorm:"not null;check:type IN ('inverter','weather','load_controller','alert')"`
	Name                string `gorm:"not null"`
	ConfigJSON          string `gorm:"not null"`
	Enabled             bool   `gorm:"not null;default:true"`
	DisabledReason      string `gorm:"not null;default:''"`
	ConsecutiveFailures int    `gorm:"not null;default:0"`
	LastError           string `gorm:"not null;default:''"`
	LastSuccessAt       *int64
	CreatedAt           int64 `gorm:"not null;autoCreateTime:milli"`
	UpdatedAt           int64 `gorm:"not null;autoUpdateTime:milli"`

	// Child, declared only so AutoMigrate creates the ON DELETE CASCADE
	// constraint.
	OAuthToken *pluginOAuthTokenRecord `gorm:"foreignKey:PluginInstanceID;constraint:OnDelete:CASCADE"`
}

func (pluginInstanceRecord) TableName() string { return "plugin_instances" }

type pluginOAuthTokenRecord struct {
	PluginInstanceID string `gorm:"primaryKey"`
	TokenEnc         string `gorm:"not null"`
	Scope            string `gorm:"not null;default:''"`
	ExpiresAt        *int64
	ConnectedAt      int64 `gorm:"not null"`
	RefreshedAt      int64 `gorm:"not null"`
}

func (pluginOAuthTokenRecord) TableName() string { return "plugin_oauth_tokens" }

type powerPlantRecord struct {
	ID                string  `gorm:"primaryKey"`
	Name              string  `gorm:"not null"`
	ConfigJSON        string  `gorm:"not null"` // model.PowerPlant without id/timestamps/calibration
	CalibrationFactor float64 `gorm:"not null;default:1"`
	CreatedAt         int64   `gorm:"not null;autoCreateTime:milli"`
	UpdatedAt         int64   `gorm:"not null;autoUpdateTime:milli"`

	// Children, declared only so AutoMigrate creates ON DELETE CASCADE constraints.
	Profiles  []loadProfileRecord   `gorm:"foreignKey:PowerPlantID;constraint:OnDelete:CASCADE"`
	Snaps     []plantSnapshotRecord `gorm:"foreignKey:PowerPlantID;constraint:OnDelete:CASCADE"`
	Hourly    []plantHourlyRecord   `gorm:"foreignKey:PowerPlantID;constraint:OnDelete:CASCADE"`
	Weather   []weatherRecord       `gorm:"foreignKey:PowerPlantID;constraint:OnDelete:CASCADE"`
	Forecast  *forecastRecord       `gorm:"foreignKey:PowerPlantID;constraint:OnDelete:CASCADE"`
	Preds     []pvPredictionRecord  `gorm:"foreignKey:PowerPlantID;constraint:OnDelete:CASCADE"`
	Scenarios []scenarioRecord      `gorm:"foreignKey:PowerPlantID;constraint:OnDelete:CASCADE"`
}

func (powerPlantRecord) TableName() string { return "power_plants" }

type loadProfileRecord struct {
	ID           string `gorm:"primaryKey"`
	PowerPlantID string `gorm:"not null;uniqueIndex:load_profiles_plant_priority,priority:1"`
	Name         string `gorm:"not null"`
	Priority     int    `gorm:"not null;uniqueIndex:load_profiles_plant_priority,priority:2"`
	Builtin      string `gorm:"not null;default:''"` // builtin profile name, "" for regular profiles
	ConfigJSON   string `gorm:"not null"`            // model.LoadProfile
	CreatedAt    int64  `gorm:"not null;autoCreateTime:milli"`
	UpdatedAt    int64  `gorm:"not null;autoUpdateTime:milli"`

	StateLog []profileStateRecord `gorm:"foreignKey:ProfileID;constraint:OnDelete:CASCADE"`
	Control  *controlStateRecord  `gorm:"foreignKey:ProfileID;constraint:OnDelete:CASCADE"`
}

func (loadProfileRecord) TableName() string { return "load_profiles" }

type scenarioRecord struct {
	ID             string `gorm:"primaryKey"`
	PowerPlantID   string `gorm:"not null;index"`
	Name           string `gorm:"not null"`
	ConfigJSON     string `gorm:"not null"` // {"loads":[...]}
	ActiveStartDay string `gorm:"not null;default:''"`
	ActivatedAt    *int64
	FinishedAt     *int64
	CreatedAt      int64 `gorm:"not null"`
	UpdatedAt      int64 `gorm:"not null"`
}

func (scenarioRecord) TableName() string { return "scenarios" }

type inverterSnapshotRecord struct {
	PluginInstanceID string  `gorm:"primaryKey"`
	TS               int64   `gorm:"primaryKey;column:ts"`
	SOC              float64 `gorm:"not null;column:soc"`
	PVW              float64 `gorm:"not null;column:pv_w"`
	LoadW            float64 `gorm:"not null;column:load_w"`
	BatteryW         float64 `gorm:"not null;column:battery_w"`
	Curtailed        *bool
}

func (inverterSnapshotRecord) TableName() string { return "inverter_snapshots" }

type plantSnapshotRecord struct {
	PowerPlantID string  `gorm:"primaryKey"`
	TS           int64   `gorm:"primaryKey;column:ts"`
	SOC          float64 `gorm:"not null;column:soc"`
	PVW          float64 `gorm:"not null;column:pv_w"`
	LoadW        float64 `gorm:"not null;column:load_w"`
	BatteryW     float64 `gorm:"not null;column:battery_w"`
	Curtailed    *bool
	Backfilled   bool `gorm:"not null;default:false"`
}

func (plantSnapshotRecord) TableName() string { return "plant_snapshots" }

type plantHourlyRecord struct {
	PowerPlantID      string   `gorm:"primaryKey"`
	HourStart         int64    `gorm:"primaryKey"`
	Samples           int      `gorm:"not null"`
	SOCAvg            float64  `gorm:"not null;column:soc_avg"`
	SOCMax            float64  `gorm:"not null;column:soc_max"`
	PVAvgW            float64  `gorm:"not null;column:pv_avg_w"`
	LoadAvgW          float64  `gorm:"not null;column:load_avg_w"`
	BatteryAvgW       float64  `gorm:"not null;column:battery_avg_w"`
	CurtailedReported bool     `gorm:"not null;default:false"`
	PVPredictedRawW   *float64 `gorm:"column:pv_predicted_raw_w"` // set by calibration
	Curtailed         *bool    // set by calibration
	Backfilled        bool     `gorm:"not null;default:false"`
}

func (plantHourlyRecord) TableName() string { return "plant_hourly" }

type weatherRecord struct {
	PowerPlantID string `gorm:"primaryKey;index:weather_plant_period,priority:1"`
	Kind         string `gorm:"primaryKey;check:kind IN ('observation','forecast')"`
	IssuedAt     int64  `gorm:"primaryKey"`
	PeriodStart  int64  `gorm:"primaryKey;index:weather_plant_period,priority:2"`
	PeriodEnd    int64  `gorm:"not null"`
	Source       string `gorm:"not null"`
	DataJSON     string `gorm:"not null"` // model.WeatherValues
}

func (weatherRecord) TableName() string { return "weather_snapshots" }

type forecastRecord struct {
	PowerPlantID string `gorm:"primaryKey"`
	GeneratedAt  int64  `gorm:"not null"`
	DataJSON     string `gorm:"not null"` // model.Forecast
}

func (forecastRecord) TableName() string { return "forecasts" }

type pvPredictionRecord struct {
	PowerPlantID string  `gorm:"primaryKey"`
	HourStart    int64   `gorm:"primaryKey"`
	PredictedW   float64 `gorm:"not null"`
	GeneratedAt  int64   `gorm:"not null"`
}

func (pvPredictionRecord) TableName() string { return "pv_predictions" }

type profileStateRecord struct {
	ProfileID string `gorm:"primaryKey"`
	TS        int64  `gorm:"primaryKey;column:ts"`
	Source    string `gorm:"primaryKey;check:source IN ('engine','controller')"`
	Running   bool   `gorm:"not null"`
	PowerW    *float64
}

func (profileStateRecord) TableName() string { return "profile_state_log" }

type controlStateRecord struct {
	ProfileID                string `gorm:"primaryKey"`
	AppliedRunning           bool   `gorm:"not null"`
	AppliedAt                int64  `gorm:"not null"`
	ManualOverride           bool   `gorm:"not null;default:false"`
	AppliedRunningAtOverride *bool
	LastError                string `gorm:"not null;default:''"`
}

func (controlStateRecord) TableName() string { return "profile_control_state" }

type alertRecord struct {
	ID           string `gorm:"primaryKey"`
	Key          string `gorm:"not null;uniqueIndex"`
	PowerPlantID string `gorm:"not null;index:alerts_plant_state,priority:1"` // "" for plugin_error
	Type         string `gorm:"not null"`
	Severity     string `gorm:"not null"`
	SubjectID    string `gorm:"not null;default:''"`
	LocalDay     string `gorm:"not null;default:''"`
	State        string `gorm:"not null;index:alerts_plant_state,priority:2;check:state IN ('active','resolved')"`
	Expired      bool   `gorm:"not null;default:false"`
	Title        string `gorm:"not null"`
	Message      string `gorm:"not null"`
	EventTime    *int64
	FirstSeenAt  int64 `gorm:"not null"`
	LastSeenAt   int64 `gorm:"not null"`
	ActivatedAt  int64 `gorm:"not null"`
	ResolvedAt   *int64

	Deliveries []alertDeliveryRecord `gorm:"foreignKey:AlertID;constraint:OnDelete:CASCADE"`
}

func (alertRecord) TableName() string { return "alerts" }

type alertDeliveryRecord struct {
	AlertID          string `gorm:"primaryKey"`
	PluginInstanceID string `gorm:"primaryKey"`
	State            string `gorm:"primaryKey;check:state IN ('active','resolved')"`
	ActivatedAt      int64  `gorm:"primaryKey"`
	Status           string `gorm:"not null;index:alert_deliveries_pending,priority:1;check:status IN ('pending','sent','failed','skipped')"`
	Attempts         int    `gorm:"not null;default:0"`
	NextAttemptAt    int64  `gorm:"not null;index:alert_deliveries_pending,priority:2"`
	LastError        string `gorm:"not null;default:''"`
	SentAt           *int64
	CreatedAt        int64 `gorm:"not null;autoCreateTime:milli"`
}

func (alertDeliveryRecord) TableName() string { return "alert_deliveries" }

// allRecords is the AutoMigrate list. Parents must come before children.
var allRecords = []any{
	&userRecord{},
	&sessionRecord{},
	&pluginInstanceRecord{},
	&pluginOAuthTokenRecord{},
	&powerPlantRecord{},
	&loadProfileRecord{},
	&scenarioRecord{},
	&inverterSnapshotRecord{},
	&plantSnapshotRecord{},
	&plantHourlyRecord{},
	&weatherRecord{},
	&forecastRecord{},
	&pvPredictionRecord{},
	&profileStateRecord{},
	&controlStateRecord{},
	&alertRecord{},
	&alertDeliveryRecord{},
}
