-- Initial schema. Authoritative; see docs/spec/02-data.md.
-- All times are INTEGER Unix milliseconds. Booleans are INTEGER 0/1.

CREATE TABLE users (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    password_hash TEXT    NOT NULL,
    created_at    INTEGER NOT NULL
);

CREATE TABLE sessions (
    token_hash TEXT    PRIMARY KEY,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE TABLE plugin_instances (
    id                   TEXT    PRIMARY KEY,
    plugin_name          TEXT    NOT NULL,
    type                 TEXT    NOT NULL CHECK (type IN ('inverter','weather','load_controller','alert')),
    name                 TEXT    NOT NULL,
    config_json          TEXT    NOT NULL,
    enabled              INTEGER NOT NULL DEFAULT 1,
    disabled_reason      TEXT    NOT NULL DEFAULT '',
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    last_error           TEXT    NOT NULL DEFAULT '',
    last_success_at      INTEGER,
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL
);
CREATE INDEX plugin_instances_plugin ON plugin_instances (plugin_name);

CREATE TABLE power_plants (
    id                 TEXT    PRIMARY KEY,
    name               TEXT    NOT NULL,
    config_json        TEXT    NOT NULL,
    calibration_factor REAL    NOT NULL DEFAULT 1.0,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL
);

CREATE TABLE load_profiles (
    id             TEXT    PRIMARY KEY,
    power_plant_id TEXT    NOT NULL REFERENCES power_plants (id) ON DELETE CASCADE,
    name           TEXT    NOT NULL,
    priority       INTEGER NOT NULL,
    config_json    TEXT    NOT NULL,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    UNIQUE (power_plant_id, priority)
);

CREATE TABLE inverter_snapshots (
    plugin_instance_id TEXT    NOT NULL,
    ts                 INTEGER NOT NULL,
    soc                REAL    NOT NULL,
    pv_w               REAL    NOT NULL,
    load_w             REAL    NOT NULL,
    battery_w          REAL    NOT NULL,
    curtailed          INTEGER,
    PRIMARY KEY (plugin_instance_id, ts)
);

CREATE TABLE plant_snapshots (
    power_plant_id TEXT    NOT NULL REFERENCES power_plants (id) ON DELETE CASCADE,
    ts             INTEGER NOT NULL,
    soc            REAL    NOT NULL,
    pv_w           REAL    NOT NULL,
    load_w         REAL    NOT NULL,
    battery_w      REAL    NOT NULL,
    curtailed      INTEGER,
    PRIMARY KEY (power_plant_id, ts)
);

CREATE TABLE plant_hourly (
    power_plant_id     TEXT    NOT NULL REFERENCES power_plants (id) ON DELETE CASCADE,
    hour_start         INTEGER NOT NULL,
    samples            INTEGER NOT NULL,
    soc_avg            REAL    NOT NULL,
    soc_max            REAL    NOT NULL,
    pv_avg_w           REAL    NOT NULL,
    load_avg_w         REAL    NOT NULL,
    battery_avg_w      REAL    NOT NULL,
    curtailed_reported INTEGER NOT NULL DEFAULT 0,
    pv_predicted_raw_w REAL,             -- set by calibration
    curtailed          INTEGER,          -- set by calibration
    PRIMARY KEY (power_plant_id, hour_start)
);

CREATE TABLE weather_snapshots (
    power_plant_id TEXT    NOT NULL REFERENCES power_plants (id) ON DELETE CASCADE,
    source         TEXT    NOT NULL,
    kind           TEXT    NOT NULL CHECK (kind IN ('observation','forecast')),
    issued_at      INTEGER NOT NULL,
    period_start   INTEGER NOT NULL,
    period_end     INTEGER NOT NULL,
    data_json      TEXT    NOT NULL,     -- model.WeatherValues
    PRIMARY KEY (power_plant_id, kind, issued_at, period_start)
);
CREATE INDEX weather_snapshots_period ON weather_snapshots (power_plant_id, period_start);

CREATE TABLE forecasts (
    power_plant_id TEXT    PRIMARY KEY REFERENCES power_plants (id) ON DELETE CASCADE,
    generated_at   INTEGER NOT NULL,
    data_json      TEXT    NOT NULL      -- model.Forecast
);

CREATE TABLE pv_predictions (
    power_plant_id TEXT    NOT NULL REFERENCES power_plants (id) ON DELETE CASCADE,
    hour_start     INTEGER NOT NULL,
    predicted_w    REAL    NOT NULL,
    generated_at   INTEGER NOT NULL,
    PRIMARY KEY (power_plant_id, hour_start)
);

CREATE TABLE profile_state_log (
    profile_id TEXT    NOT NULL REFERENCES load_profiles (id) ON DELETE CASCADE,
    ts         INTEGER NOT NULL,
    source     TEXT    NOT NULL CHECK (source IN ('engine','controller')),
    running    INTEGER NOT NULL,
    power_w    REAL,
    PRIMARY KEY (profile_id, ts, source)
);

CREATE TABLE profile_control_state (
    profile_id                  TEXT    PRIMARY KEY REFERENCES load_profiles (id) ON DELETE CASCADE,
    applied_running             INTEGER NOT NULL,
    applied_at                  INTEGER NOT NULL,
    manual_override             INTEGER NOT NULL DEFAULT 0,
    applied_running_at_override INTEGER,
    last_error                  TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE alerts (
    id             TEXT    PRIMARY KEY,
    key            TEXT    NOT NULL UNIQUE,
    power_plant_id TEXT    NOT NULL,     -- '' for plugin_error
    type           TEXT    NOT NULL,
    severity       TEXT    NOT NULL,
    subject_id     TEXT    NOT NULL DEFAULT '',
    local_day      TEXT    NOT NULL DEFAULT '',
    state          TEXT    NOT NULL CHECK (state IN ('active','resolved')),
    expired        INTEGER NOT NULL DEFAULT 0,
    title          TEXT    NOT NULL,
    message        TEXT    NOT NULL,
    event_time     INTEGER,
    first_seen_at  INTEGER NOT NULL,
    last_seen_at   INTEGER NOT NULL,
    activated_at   INTEGER NOT NULL,
    resolved_at    INTEGER
);
CREATE INDEX alerts_plant_state ON alerts (power_plant_id, state);

CREATE TABLE alert_deliveries (
    alert_id           TEXT    NOT NULL REFERENCES alerts (id) ON DELETE CASCADE,
    plugin_instance_id TEXT    NOT NULL,
    state              TEXT    NOT NULL CHECK (state IN ('active','resolved')),
    activated_at       INTEGER NOT NULL,
    status             TEXT    NOT NULL CHECK (status IN ('pending','sent','failed','skipped')),
    attempts           INTEGER NOT NULL DEFAULT 0,
    next_attempt_at    INTEGER NOT NULL,
    last_error         TEXT    NOT NULL DEFAULT '',
    sent_at            INTEGER,
    created_at         INTEGER NOT NULL,
    PRIMARY KEY (alert_id, plugin_instance_id, state, activated_at)
);
CREATE INDEX alert_deliveries_pending ON alert_deliveries (status, next_attempt_at);
