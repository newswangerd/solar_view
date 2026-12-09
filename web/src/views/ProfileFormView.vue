<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { formatInTimeZone, fromZonedTime } from "date-fns-tz";
import { api, ApiError } from "../api";
import type {
  LoadProfile,
  PluginInstance,
  PowerExpressionValidation,
  PowerPlant,
} from "../types";
import SchemaForm from "../components/SchemaForm.vue";
import { profileDraft } from "../composables/profileDraft";

const route = useRoute();
const router = useRouter();
const plantId = computed(() =>
  String(route.params.id ?? (profile.value?.power_plant_id || draftPlantId.value)),
);
const draftPlantId = ref("");

const editing = computed(() => Boolean(route.params.pid));
const profile = ref<LoadProfile | null>(null);
const plant = ref<PowerPlant | null>(null);
const controllers = ref<PluginInstance[]>([]);
const message = ref("");
const fields = ref<Record<string, string>>({});
const loading = ref(true);
const saving = ref(false);

const powerMode = ref<"constant" | "expression">("constant");
const constantPower = ref<number | string>(3500);
const expression = ref("");
const hasMaxEnergy = ref(false);
const maxEnergyWh = ref<number | string>(1000);
const isScenario = ref(false);
const scenarioStart = ref("");
const scenarioEnd = ref("");
const scenarioEnergyKWh = ref<number | string>("");
const validation = ref<PowerExpressionValidation | null>(null);
const validating = ref(false);
let validationTimer: number | undefined;

function blankProfile(): LoadProfile {
  return {
    id: "",
    power_plant_id: draftPlantId.value,
    name: "",
    enabled: true,
    hours: [],
    power_expression: "3500",
    config: {},
    config_schema: null,
    max_energy: null,
    flexible: false,
    priority: 0,
    min_state_of_charge_pct: 0,
    load_controller_instance_id: "",
    template: "",
    builtin: "",
    scenario: null,
    created_at: "",
    updated_at: "",
  };
}

const form = reactive<LoadProfile>(blankProfile());

const tz = computed(() => plant.value?.time_zone ?? "UTC");

const isBuiltin = computed(() => Boolean(form.builtin));
const configSchema = computed<Record<string, any> | null>(() => {
  const s = form.config_schema;
  if (!s || typeof s !== "object") return null;
  return s as Record<string, any>;
});

function setFromProfile(p: LoadProfile) {
  Object.assign(form, JSON.parse(JSON.stringify(p)));
  form.config = form.config ?? {};
  form.hours = Array.isArray(form.hours) ? form.hours : [];
  const expr = (form.power_expression ?? "").trim();
  if (expr === "" || /^-?\d+(\.\d+)?$/.test(expr)) {
    powerMode.value = "constant";
    constantPower.value = expr === "" ? 3500 : Number(expr);
    expression.value = expr === "" ? "3500" : expr;
  } else {
    powerMode.value = "expression";
    expression.value = expr;
  }
  hasMaxEnergy.value = Boolean(form.max_energy);
  maxEnergyWh.value = form.max_energy?.amount_wh ?? 1000;
  isScenario.value = Boolean(form.scenario);
  if (form.scenario) {
    scenarioStart.value = formatInTimeZone(
      new Date(form.scenario.start_at),
      tz.value,
      "yyyy-MM-dd'T'HH:mm",
    );
    scenarioEnd.value = form.scenario.end_at
      ? formatInTimeZone(new Date(form.scenario.end_at), tz.value, "yyyy-MM-dd'T'HH:mm")
      : "";
    scenarioEnergyKWh.value =
      form.scenario.energy_wh !== null ? form.scenario.energy_wh / 1000 : "";
  } else {
    scenarioStart.value = "";
    scenarioEnd.value = "";
    scenarioEnergyKWh.value = "";
  }
}

watch(isScenario, (on) => {
  if (on && !scenarioStart.value) {
    scenarioStart.value = formatInTimeZone(new Date(), tz.value, "yyyy-MM-dd'T'HH:mm");
  }
});

async function load() {
  loading.value = true;
  try {
    if (editing.value) {
      const p = await api.get<LoadProfile>(`/api/load-profiles/${route.params.pid}`);
      draftPlantId.value = p.power_plant_id;
      const [plantRes, ctrl] = await Promise.all([
        api.get<PowerPlant>(`/api/power-plants/${p.power_plant_id}`),
        api.get<PluginInstance[]>("/api/plugin-instances?type=load_controller"),
      ]);
      plant.value = plantRes;
      controllers.value = ctrl;
      setFromProfile(p);
    } else {
      draftPlantId.value = String(route.params.id ?? "");
      const [plantRes, ctrl] = await Promise.all([
        api.get<PowerPlant>(`/api/power-plants/${draftPlantId.value}`),
        api.get<PluginInstance[]>("/api/plugin-instances?type=load_controller"),
      ]);
      plant.value = plantRes;
      controllers.value = ctrl;
      if (profileDraft.value) {
        setFromProfile(profileDraft.value);
        form.power_plant_id = draftPlantId.value;
        profileDraft.value = null;
      } else {
        setFromProfile(blankProfile());
      }
    }
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

function addWindow() {
  form.hours.push({ start: "10:00", end: "16:00" });
}

function removeWindow(index: number) {
  form.hours.splice(index, 1);
}

function currentExpression(): string {
  return powerMode.value === "constant" ? String(constantPower.value || 0) : expression.value;
}

function scheduleValidation() {
  if (validationTimer) window.clearTimeout(validationTimer);
  if (isBuiltin.value || powerMode.value === "constant") {
    validation.value = null;
    return;
  }
  if (!expression.value.trim()) {
    validation.value = null;
    return;
  }
  validationTimer = window.setTimeout(runValidation, 400);
}

async function runValidation() {
  validating.value = true;
  try {
    validation.value = await api.post<PowerExpressionValidation>(
      "/api/load-profiles/validate-power-expression",
      {
        power_expression: expression.value,
        config: form.config,
        power_plant_id: form.power_plant_id,
      },
    );
  } catch (err) {
    validation.value = { ok: false, error: String(err) };
  } finally {
    validating.value = false;
  }
}

watch([expression, powerMode, () => JSON.stringify(form.config)], scheduleValidation, { deep: false });

function cancel() {
  if (form.power_plant_id) router.push(`/plants/${form.power_plant_id}/profiles`);
  else router.push("/");
}

async function save() {
  saving.value = true;
  fields.value = {};
  message.value = "";
  try {
    const body: Record<string, any> = JSON.parse(JSON.stringify(form));
    body.id = editing.value ? form.id : undefined;
    body.power_plant_id = undefined;
    body.priority = undefined;
    body.created_at = undefined;
    body.updated_at = undefined;
    body.power_expression = isBuiltin.value ? "" : currentExpression();
    body.max_energy = hasMaxEnergy.value
      ? { amount_wh: Number(maxEnergyWh.value), period: "day" }
      : null;
    if (isScenario.value) {
      // An emptied start input becomes the zero time, so the API returns
      // "is required" instead of the UI throwing on an invalid date.
      body.scenario = {
        start_at: scenarioStart.value
          ? fromZonedTime(scenarioStart.value, tz.value).toISOString()
          : "0001-01-01T00:00:00Z",
        end_at: scenarioEnd.value
          ? fromZonedTime(scenarioEnd.value, tz.value).toISOString()
          : null,
        energy_wh:
          scenarioEnergyKWh.value === "" ? null : Number(scenarioEnergyKWh.value) * 1000,
      };
    } else {
      body.scenario = null;
    }
    const plantIdForSave = form.power_plant_id;
    let saved: LoadProfile;
    if (editing.value) {
      saved = await api.put<LoadProfile>(`/api/load-profiles/${form.id}`, body);
    } else {
      saved = await api.post<LoadProfile>(
        `/api/power-plants/${plantIdForSave}/load-profiles`,
        body,
      );
    }
    await router.push(`/plants/${saved.power_plant_id}/profiles`);
  } catch (err) {
    if (err instanceof ApiError) {
      fields.value = err.fields;
      message.value = err.message;
    } else {
      message.value = String(err);
    }
  } finally {
    saving.value = false;
  }
}

function fieldError(path: string): string {
  return fields.value[path] ?? "";
}
</script>

<template>
  <div class="row between">
    <div class="row">
      <router-link :to="`/plants/${form.power_plant_id}/profiles`">← Load profiles</router-link>
      <h1 style="margin: 0">{{ editing ? "Edit load profile" : "New load profile" }}</h1>
    </div>
    <button class="ghost" @click="cancel">Cancel</button>
  </div>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <form v-else @submit.prevent="save">
    <section class="card">
      <div class="grid cols-2">
        <div class="field">
          <label for="profile-name">Name</label>
          <input id="profile-name" v-model="form.name" required />
          <span v-if="fieldError('name')" class="error">{{ fieldError("name") }}</span>
        </div>
        <div class="field">
          <label>Status</label>
          <label class="row small"><input v-model="form.enabled" type="checkbox" /> Enabled</label>
          <span v-if="form.template" class="help">From template: {{ form.template }}</span>
          <span v-if="form.builtin" class="help">Built-in: {{ form.builtin }}</span>
        </div>
      </div>
      <p v-if="isBuiltin" class="hint">
        Built-in profiles compute their own power. Scheduling fields are managed by the built-in.
      </p>
    </section>

    <section class="card">
      <h2>Power</h2>
      <template v-if="!isBuiltin">
        <div class="row" style="margin-bottom: 0.7rem">
          <label class="row small">
            <input v-model="powerMode" type="radio" value="constant" /> Constant
          </label>
          <label class="row small">
            <input v-model="powerMode" type="radio" value="expression" /> Expression
          </label>
        </div>
        <div v-if="powerMode === 'constant'" class="field">
          <label>Average power (W)</label>
          <input v-model.number="constantPower" type="number" step="1" min="0" />
        </div>
        <div v-else>
          <div class="field">
            <label>Power expression (expr)</label>
            <textarea v-model="expression" class="mono" placeholder="data.surplus_power > 1000 ? min(data.surplus_power, cfg.charger_power_w) : 0"></textarea>
            <span class="help">
              Returns the average power in W for the step. Use <code class="inline">cfg</code> for this
              profile's config and <code class="inline">data</code> for the simulation state.
            </span>
            <span v-if="fieldError('power_expression')" class="error">{{ fieldError("power_expression") }}</span>
          </div>
          <p v-if="validating" class="muted small">Validating…</p>
          <p v-else-if="validation && !validation.ok" class="error">{{ validation.error }}</p>
          <div v-else-if="validation?.preview" class="row small">
            <span v-for="row in validation.preview" :key="row.label" class="badge">
              {{ row.label }}: {{ Math.round(row.power_w) }} W
            </span>
          </div>
          <details class="reference">
            <summary>Expression reference</summary>
            <p class="small">
              Variables: <code class="inline">cfg</code> (profile config) and
              <code class="inline">data</code> are the only top-level variables. Helpers include
              <code class="inline">duty(power_w, minutes)</code> and expr built-ins such as
              <code class="inline">min</code>, <code class="inline">max</code>, <code class="inline">round</code>.
            </p>
            <p class="small mono">
              data.time, data.local_time, data.hour, data.minute, data.weekday, data.month,
              data.step_hours, data.step_minutes, data.weather.ghi, data.weather.dni,
              data.weather.dhi, data.weather.temperature, data.weather.wind_speed,
              data.weather.snow_depth, data.weather.cloud_cover, data.weather.precipitation,
              data.weather.snowfall, data.pv_power, data.base_load, data.load_power,
              data.surplus_power, data.state_of_charge, data.battery_energy,
              data.battery_capacity, data.profile.running, data.profile.power,
              data.profile.energy_today, data.profile.running_minutes
            </p>
            <p class="small">Heater example:</p>
            <pre class="json">data.weather.temperature >= cfg.off_above_c ? 0
  : data.weather.temperature >= 10 ? duty(cfg.heater_power_w, 30)
  : duty(cfg.cold_power_w, 60)</pre>
          </details>
        </div>
      </template>

      <template v-if="configSchema">
        <h3 style="margin-top: 1rem">Config</h3>
        <p class="hint">These values are exposed to the expression as <code class="inline">cfg</code>.</p>
        <SchemaForm
          :schema="configSchema"
          :model-value="form.config"
          path="config"
          :errors="fields"
        />
      </template>
      <span v-if="fieldError('config')" class="error">{{ fieldError("config") }}</span>
      <span v-if="fieldError('config_schema')" class="error">{{ fieldError("config_schema") }}</span>
    </section>

    <section v-if="!isBuiltin" class="card">
      <h2>Scheduling</h2>
      <h3>Allowed hours (local time)</h3>
      <p class="hint">Empty means any time. End before start crosses midnight.</p>
      <div v-for="(w, index) in form.hours" :key="index" class="hours-row">
        <input v-model="w.start" type="time" />
        <span>–</span>
        <input v-model="w.end" type="time" />
        <button type="button" class="small danger" @click="removeWindow(index)">Remove</button>
      </div>
      <span v-if="fieldError('hours')" class="error">{{ fieldError("hours") }}</span>
      <button type="button" class="small" @click="addWindow">Add hours window</button>

      <div class="grid cols-2" style="margin-top: 1rem">
        <div class="field">
          <label class="row small"><input v-model="hasMaxEnergy" type="checkbox" /> Limit energy per day</label>
          <div v-if="hasMaxEnergy" class="row">
            <input v-model.number="maxEnergyWh" type="number" step="1" min="1" />
            <span class="small">Wh/day</span>
          </div>
          <span v-if="fieldError('max_energy.amount_wh')" class="error">
            {{ fieldError("max_energy.amount_wh") }}
          </span>
        </div>
        <div class="field">
          <label class="row small"><input v-model="form.flexible" type="checkbox" /> Flexible</label>
          <span class="help">
            Flexible loads can be paused between steps. Non-flexible loads such as a washing machine
            finish their cycle once started.
          </span>
        </div>
        <div class="field">
          <label>Minimum state of charge: {{ form.min_state_of_charge_pct }}%</label>
          <input v-model.number="form.min_state_of_charge_pct" type="range" min="0" max="100" step="1" />
        </div>
        <div class="field">
          <label>Load controller</label>
          <select v-model="form.load_controller_instance_id">
            <option value="">None</option>
            <option v-for="c in controllers" :key="c.id" :value="c.id">{{ c.name }}</option>
          </select>
          <span v-if="fieldError('load_controller_instance_id')" class="error">
            {{ fieldError("load_controller_instance_id") }}
          </span>
        </div>
      </div>
    </section>

    <section v-if="!isBuiltin" class="card">
      <h2>Scenario</h2>
      <label class="row small">
        <input v-model="isScenario" type="checkbox" /> Run once as a scenario
      </label>
      <span class="help">
        A scenario runs once, from its start until it has used its energy or reaches its end
        time. Enable it to see the forecast with it; disable or delete it to drop it.
      </span>
      <span v-if="fieldError('scenario')" class="error">{{ fieldError("scenario") }}</span>
      <div v-if="isScenario">
        <div class="grid cols-2">
          <div class="field">
            <label>Starts</label>
            <input v-model="scenarioStart" type="datetime-local" />
            <span v-if="fieldError('scenario.start_at')" class="error">
              {{ fieldError("scenario.start_at") }}
            </span>
          </div>
          <div class="field">
            <label>Ends at (optional)</label>
            <input v-model="scenarioEnd" type="datetime-local" />
            <span v-if="fieldError('scenario.end_at')" class="error">
              {{ fieldError("scenario.end_at") }}
            </span>
          </div>
          <div class="field">
            <label>Ends after using (kWh, optional)</label>
            <input v-model.number="scenarioEnergyKWh" type="number" step="0.1" min="0" />
            <span v-if="fieldError('scenario.energy_wh')" class="error">
              {{ fieldError("scenario.energy_wh") }}
            </span>
          </div>
        </div>
        <p class="hint">
          If you copied a profile that is still enabled, disable the original while this
          scenario runs, or both will be scheduled.
        </p>
      </div>
    </section>

    <div class="row">
      <button class="primary" type="submit" :disabled="saving">Save load profile</button>
      <button type="button" class="ghost" @click="cancel">Cancel</button>
    </div>
  </form>
</template>
