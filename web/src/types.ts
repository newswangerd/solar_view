// TypeScript mirrors of internal/model JSON shapes (docs/spec/08-api.md).

export interface ValidationFields {
  [path: string]: string;
}

export interface PluginManifest {
  name: string;
  version: string;
  type: PluginType;
  title: string;
  description: string;
  config_schema: unknown;
}

export type PluginType = "inverter" | "weather" | "load_controller" | "alert";

export interface PluginInstance {
  id: string;
  plugin_name: string;
  type: PluginType;
  name: string;
  config: Record<string, unknown>;
  enabled: boolean;
  disabled_reason: string;
  consecutive_failures: number;
  last_error: string;
  last_success_at: string | null;
  created_at: string;
  updated_at: string;
}

export interface PluginDescription {
  name: string;
  version: string;
  type: PluginType;
  title: string;
  description: string;
  config_schema: unknown;
  oauth: boolean;
  bundled: boolean;
  load_error: string;
  last_reload_error: string;
  loaded_at: string;
}

export interface OAuthStatus {
  connected: boolean;
  scope: string;
  expires_at: string | null;
  connected_at: string | null;
  refreshed_at: string | null;
  redirect_uri: string;
  manual_redirect: boolean;
}

export interface InverterLink {
  plugin_instance_id: string;
  battery_capacity_wh: number;
}

export interface HorizonPoint {
  azimuth_deg: number;
  elevation_deg: number;
}

export interface Array {
  id: string;
  name: string;
  capacity_w: number;
  azimuth_deg: number;
  tilt_deg: number;
  temperature_coefficient_pct_per_c: number;
  charge_controller_limit_w: number | null;
  horizon: HorizonPoint[];
}

export interface Battery {
  capacity_wh: number;
  reserve_pct: number;
  max_charge_w: number;
  max_discharge_w: number;
  round_trip_efficiency_pct: number;
}

export interface Inverter {
  max_output_w: number;
  idle_w: number;
}

export interface ForecastSettings {
  horizon_hours: number;
  step_minutes: number;
  stale_after_minutes: number;
}

export interface BaseLoadSettings {
  daily_kwh: number;
  distribution: "even" | "history" | "";
}

export interface PollingSettings {
  inverter_seconds: number;
  weather_seconds: number;
}

export interface AlertRule {
  id: string;
  types: string[];
  min_severity: string;
  lead_time_hours: number;
  plugin_instance_ids: string[];
}

export interface PowerPlant {
  id: string;
  name: string;
  latitude: number;
  longitude: number;
  time_zone: string;
  inverters: InverterLink[];
  weather_plugin_instance_id: string;
  arrays: Array[];
  battery: Battery;
  inverter: Inverter;
  system_losses_pct: number;
  default_base_load_w: number;
  base_load: BaseLoadSettings;
  forecast: ForecastSettings;
  polling: PollingSettings;
  alert_rules: AlertRule[];
  calibration_factor: number;
  created_at: string;
  updated_at: string;
}

export interface TimeWindow {
  start: string;
  end: string;
}

export interface EnergyLimit {
  amount_wh: number;
  period: string;
}

export interface LoadProfile {
  id: string;
  power_plant_id: string;
  name: string;
  enabled: boolean;
  hours: TimeWindow[];
  power_expression: string;
  config: Record<string, unknown>;
  config_schema: unknown | null;
  max_energy: EnergyLimit | null;
  flexible: boolean;
  priority: number;
  min_state_of_charge_pct: number;
  load_controller_instance_id: string;
  template: string;
  builtin: string;
  created_at: string;
  updated_at: string;
}

export interface ProfileControl {
  manual_override: boolean;
  last_error: string;
  applied_running: boolean;
}

export interface LoadProfileWithControl extends LoadProfile {
  control: ProfileControl | null;
}

export interface WeatherValues {
  ghi: number;
  dni: number | null;
  dhi: number | null;
  temperature: number;
  wind_speed: number;
  snow_depth: number;
  cloud_cover: number | null;
  precipitation: number | null;
  snowfall: number | null;
  albedo: number | null;
  poa_irradiance?: Record<string, number>;
  ghi_p10: number | null;
  ghi_p90: number | null;
}

export interface PlantSnapshot {
  power_plant_id: string;
  timestamp: string;
  state_of_charge_pct: number;
  pv_power_w: number;
  load_power_w: number;
  battery_power_w: number;
  curtailed: boolean | null;
  backfilled: boolean;
}

export interface PlantHourly {
  power_plant_id: string;
  hour_start: string;
  samples: number;
  soc_avg_pct: number;
  soc_max_pct: number;
  pv_avg_w: number;
  load_avg_w: number;
  battery_avg_w: number;
  curtailed_reported: boolean;
  pv_predicted_raw_w: number | null;
  curtailed: boolean | null;
  backfilled: boolean;
}

export interface ProfileStep {
  running: boolean;
  power_w: number;
  demand_w: number;
  energy_today_wh: number;
  reason: string;
}

export interface ForecastStep {
  time: string;
  step_hours: number;
  weather: WeatherValues;
  pv_potential_w: number;
  pv_potential_p10_w: number | null;
  pv_potential_p90_w: number | null;
  pv_power_w: number;
  curtailed_w: number;
  base_load_w: number;
  idle_w: number;
  profile_load_w: number;
  scenario_load_w?: number;
  load_power_w: number;
  battery_power_w: number;
  unmet_w: number;
  state_of_charge_pct: number;
  state_of_charge_end_pct: number;
  battery_energy_wh: number;
  snow_covered: boolean;
  profiles: Record<string, ProfileStep>;
}

export interface ForecastEvent {
  type: string;
  severity: string;
  time: string;
  local_day: string;
  profile_id: string;
  message: string;
}

export interface Forecast {
  power_plant_id: string;
  generated_at: string;
  weather_issued_at: string | null;
  stale: boolean;
  truncated_reason: string;
  start_soc_pct: number;
  steps: ForecastStep[];
  events: ForecastEvent[];
  scenarios?: ScenarioLoadResult[];
}

export interface ScenarioActivation {
  start_day: string;
  activated_at: string;
}

export type ScenarioLoadKind = "fixed" | "profile";

export interface ScenarioLoad {
  kind: ScenarioLoadKind;
  name: string;
  day: number;
  start: string;
  end: string;
  power_w: number | null;
  energy_wh: number | null;
  profile_id: string;
}

export interface Scenario {
  id: string;
  power_plant_id: string;
  name: string;
  loads: ScenarioLoad[];
  activation: ScenarioActivation | null;
  finished_at: string | null;
  created_at: string;
  updated_at: string;
}

export interface ScenarioLoadResult {
  scenario_id: string;
  load_index: number;
  name: string;
  kind: ScenarioLoadKind;
  profile_id: string;
  start_time: string;
  end_time: string | null;
  energy_wh: number;
  delivered_wh: number;
  completed: boolean;
}

export interface ForecastOutcome {
  min_soc_pct: number;
  min_soc_time: string | null;
  end_soc_pct: number;
  battery_empty_at: string | null;
  unmet_wh: number;
  curtailed_wh: number;
}

export interface ProfileEnergyDelta {
  profile_id: string;
  baseline_wh: number;
  scenario_wh: number;
}

export interface ScenarioComparison {
  baseline: ForecastOutcome;
  scenario: ForecastOutcome;
  new_events: ForecastEvent[];
  profile_energy: ProfileEnergyDelta[];
}

export interface ScenarioSimulation {
  start_day: string;
  baseline: Forecast;
  scenario: Forecast;
  comparison: ScenarioComparison;
}

export interface ForecastSummary {
  generated_at: string;
  stale: boolean;
  min_soc_pct: number;
  min_soc_time: string;
  next_event: ForecastEvent | null;
}

export interface PlantSummary {
  id: string;
  name: string;
  time_zone: string;
  latest_snapshot: PlantSnapshot | null;
  forecast_summary: ForecastSummary | null;
  active_alert_count: number;
}

export interface WeatherSnapshot {
  power_plant_id: string;
  source: string;
  kind: "observation" | "forecast";
  issued_at: string;
  period_start: string;
  period_end: string;
  values: WeatherValues;
}

export interface Alert {
  id: string;
  key: string;
  power_plant_id: string;
  type: string;
  severity: "info" | "warning" | "critical";
  subject_id: string;
  local_day: string;
  state: "active" | "resolved";
  expired: boolean;
  title: string;
  message: string;
  event_time: string | null;
  first_seen_at: string;
  last_seen_at: string;
  activated_at: string;
  resolved_at: string | null;
}

export interface AlertDelivery {
  plugin_instance_id: string;
  instance_name: string;
  state: string;
  status: string;
  attempts: number;
  last_error: string;
  sent_at: string | null;
}

export interface AlertDetail extends Alert {
  deliveries: AlertDelivery[];
}

export interface AccuracyRow {
  hour_start: string;
  predicted_w: number;
  actual_w: number;
  curtailed: boolean;
  backfilled: boolean;
}

export interface BaseLoadResult {
  hour_w: number[];
  source: string[];
  computed_at: string;
}

export interface BuiltinProfile {
  name: string;
  title: string;
  description: string;
  kind: string;
  mandatory: boolean;
  config_schema: unknown;
}

export interface ProfileTemplate {
  name: string;
  title: string;
  description: string;
  config_schema: unknown;
}

export interface PowerExpressionValidation {
  ok: boolean;
  error: string;
  preview?: { label: string; power_w: number }[];
}

export interface PluginTestResult {
  ok: boolean;
  result: unknown;
  error: string;
  duration_ms: number;
}
