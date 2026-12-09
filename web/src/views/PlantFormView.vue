<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, ApiError } from "../api";
import type { Array, PluginInstance, PowerPlant } from "../types";

const route = useRoute();
const router = useRouter();
const editing = computed(() => Boolean(route.params.id));
const id = computed(() => String(route.params.id ?? ""));

const inverters = ref<PluginInstance[]>([]);
const weatherInstances = ref<PluginInstance[]>([]);
const fields = ref<Record<string, string>>({});
const message = ref("");
const busy = ref(false);
const deleting = ref(false);
const loading = ref(true);
const detecting = ref(false);

const timeZones: string[] = (() => {
  const intl = Intl as unknown as { supportedValuesOf?: (key: string) => string[] };
  const list = intl.supportedValuesOf ? intl.supportedValuesOf("timeZone") : [];
  if (!list.includes("UTC")) list.unshift("UTC");
  return list;
})();

function blankPlant(): PowerPlant {
  return {
    id: "",
    name: "",
    latitude: 39.74,
    longitude: -105.18,
    time_zone: "UTC",
    inverters: [],
    weather_plugin_instance_id: "",
    arrays: [],
    battery: {
      capacity_wh: 10000,
      reserve_pct: 10,
      max_charge_w: 3000,
      max_discharge_w: 5000,
      round_trip_efficiency_pct: 90,
    },
    inverter: { max_output_w: 5000, idle_w: 40 },
    system_losses_pct: 14,
    default_base_load_w: 300,
    base_load: { daily_kwh: 0, distribution: "history" },
    forecast: { horizon_hours: 168, step_minutes: 60, stale_after_minutes: 15 },
    polling: { inverter_seconds: 60, weather_seconds: 3600 },
    alert_rules: [],
    calibration_factor: 1,
    created_at: "",
    updated_at: "",
  };
}

const plant = reactive<PowerPlant>(blankPlant());

async function load() {
  loading.value = true;
  try {
    const [inv, weather] = await Promise.all([
      api.get<PluginInstance[]>("/api/plugin-instances?type=inverter"),
      api.get<PluginInstance[]>("/api/plugin-instances?type=weather"),
    ]);
    inverters.value = inv;
    weatherInstances.value = weather;
    if (editing.value) {
      const p = await api.get<PowerPlant>(`/api/power-plants/${id.value}`);
      Object.assign(plant, JSON.parse(JSON.stringify(p)));
      if (!timeZones.includes(plant.time_zone)) timeZones.unshift(plant.time_zone);
      if (!Array.isArray(plant.arrays)) plant.arrays = [];
      if (!Array.isArray(plant.inverters)) plant.inverters = [];
      if (!Array.isArray(plant.alert_rules)) plant.alert_rules = [];
      if (!plant.base_load) plant.base_load = { daily_kwh: 0, distribution: "history" };
      if (!plant.base_load.distribution) plant.base_load.distribution = "history";
    }
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

function fieldError(path: string): string {
  return fields.value[path] ?? "";
}

function addInverter() {
  plant.inverters.push({ plugin_instance_id: "", battery_capacity_wh: 10000 });
}

function removeInverter(index: number) {
  plant.inverters.splice(index, 1);
}

function addArray() {
  plant.arrays.push({
    id: "",
    name: "",
    capacity_w: 1000,
    azimuth_deg: 0,
    tilt_deg: 30,
    temperature_coefficient_pct_per_c: -0.4,
    charge_controller_limit_w: null,
    horizon: [],
  });
}

function removeArray(index: number) {
  plant.arrays.splice(index, 1);
}

function addHorizon(a: Array) {
  if (!Array.isArray(a.horizon)) a.horizon = [];
  a.horizon.push({ azimuth_deg: 0, elevation_deg: 0 });
}

function removeHorizon(a: Array, index: number) {
  a.horizon.splice(index, 1);
}

function setLimit(a: Array, event: Event) {
  const v = (event.target as HTMLInputElement).value;
  a.charge_controller_limit_w = v === "" ? null : Number(v);
}

async function detectTimeZone() {
  detecting.value = true;
  try {
    const res = await api.get<{ time_zone: string }>(
      `/api/timezone?latitude=${plant.latitude}&longitude=${plant.longitude}`,
    );
    plant.time_zone = res.time_zone;
  } catch (err) {
    message.value = String(err);
  } finally {
    detecting.value = false;
  }
}

async function save() {
  busy.value = true;
  fields.value = {};
  message.value = "";
  try {
    const body = JSON.parse(JSON.stringify(plant));
    body.id = undefined;
    body.created_at = undefined;
    body.updated_at = undefined;
    body.calibration_factor = undefined;
    const res = editing.value
      ? await api.put<PowerPlant>(`/api/power-plants/${id.value}`, body)
      : await api.post<PowerPlant>("/api/power-plants", body);
    await router.push(`/plants/${res.id}`);
  } catch (err) {
    if (err instanceof ApiError) {
      fields.value = err.fields;
      message.value = err.message;
    } else {
      message.value = String(err);
    }
  } finally {
    busy.value = false;
  }
}

function cancel() {
  if (editing.value) router.push(`/plants/${id.value}`);
  else router.push("/");
}

async function deletePlant() {
  if (!editing.value) return;
  const name = plant.name.trim() || "this power plant";
  if (
    !confirm(
      `Delete "${name}"? This also deletes its load profiles, snapshots, weather data, forecasts and alerts. This cannot be undone.`,
    )
  ) {
    return;
  }
  deleting.value = true;
  message.value = "";
  try {
    await api.del(`/api/power-plants/${id.value}`);
    await router.push("/");
  } catch (err) {
    message.value = err instanceof ApiError ? err.message : String(err);
  } finally {
    deleting.value = false;
  }
}
</script>

<template>
  <div class="row between">
    <h1>{{ editing ? "Edit power plant" : "New power plant" }}</h1>
    <button class="ghost" @click="cancel">Cancel</button>
  </div>

  <p v-if="message" class="banner danger">
    {{ message }}
    <span v-if="fieldError('')">— {{ fieldError("") }}</span>
  </p>
  <p v-if="loading" class="muted">Loading…</p>

  <form v-else @submit.prevent="save">
    <section class="card">
      <h2>General</h2>
      <div class="grid cols-2">
        <div class="field">
          <label for="name">Name</label>
          <input id="name" v-model="plant.name" required />
          <span v-if="fieldError('name')" class="error">{{ fieldError("name") }}</span>
        </div>
        <div class="field">
          <label for="timezone">Time zone</label>
          <select id="timezone" v-model="plant.time_zone">
            <option v-for="tz in timeZones" :key="tz" :value="tz">{{ tz }}</option>
          </select>
          <span v-if="fieldError('time_zone')" class="error">{{ fieldError("time_zone") }}</span>
        </div>
        <div class="field">
          <label for="lat">Latitude</label>
          <input id="lat" v-model.number="plant.latitude" type="number" step="any" />
          <span v-if="fieldError('latitude')" class="error">{{ fieldError("latitude") }}</span>
        </div>
        <div class="field">
          <label for="lon">Longitude</label>
          <input id="lon" v-model.number="plant.longitude" type="number" step="any" />
          <span v-if="fieldError('longitude')" class="error">{{ fieldError("longitude") }}</span>
        </div>
      </div>
      <button type="button" :disabled="detecting" @click="detectTimeZone">
        {{ detecting ? "Detecting…" : "Detect time zone" }}
      </button>
    </section>

    <section class="card">
      <h2>Data sources</h2>
      <h3>Inverters</h3>
      <p class="hint">Each inverter plugin instance may appear once. Battery capacity weights state-of-charge averaging.</p>
      <div v-for="(link, index) in plant.inverters" :key="index" class="hours-row">
        <select v-model="link.plugin_instance_id" style="flex: 1">
          <option value="">Choose an inverter…</option>
          <option v-for="inst in inverters" :key="inst.id" :value="inst.id">{{ inst.name }}</option>
        </select>
        <input v-model.number="link.battery_capacity_wh" type="number" min="0" step="1" title="Battery capacity (Wh)" />
        <button type="button" class="small danger" @click="removeInverter(index)">Remove</button>
      </div>
      <span v-if="fieldError('inverters')" class="error">{{ fieldError("inverters") }}</span>
      <span
        v-for="(link, index) in plant.inverters"
        :key="`e${index}`"
        class="error"
        style="display: block"
      >
        {{ fieldError(`inverters[${index}].plugin_instance_id`) }}
        {{ fieldError(`inverters[${index}].battery_capacity_wh`) }}
      </span>
      <button type="button" class="small" @click="addInverter">Add inverter</button>

      <h3 style="margin-top: 1rem">Weather</h3>
      <div class="field">
        <select v-model="plant.weather_plugin_instance_id">
          <option value="">No weather plugin</option>
          <option v-for="inst in weatherInstances" :key="inst.id" :value="inst.id">{{ inst.name }}</option>
        </select>
        <span v-if="fieldError('weather_plugin_instance_id')" class="error">
          {{ fieldError("weather_plugin_instance_id") }}
        </span>
      </div>
    </section>

    <section class="card">
      <div class="row between">
        <h2>Arrays</h2>
        <button type="button" class="small" @click="addArray">Add array</button>
      </div>
      <p v-if="plant.arrays.length === 0" class="muted">No arrays. The plant will not produce solar power.</p>
      <div v-for="(a, index) in plant.arrays" :key="index" class="card" style="background: var(--surface-2)">
        <div class="grid cols-3">
          <div class="field">
            <label>Name</label>
            <input v-model="a.name" />
            <span v-if="fieldError(`arrays[${index}].name`)" class="error">{{ fieldError(`arrays[${index}].name`) }}</span>
          </div>
          <div class="field">
            <label>Capacity (W)</label>
            <input v-model.number="a.capacity_w" type="number" step="1" />
            <span v-if="fieldError(`arrays[${index}].capacity_w`)" class="error">{{ fieldError(`arrays[${index}].capacity_w`) }}</span>
          </div>
          <div class="field">
            <label>Azimuth (°)</label>
            <input v-model.number="a.azimuth_deg" type="number" step="1" min="-180" max="180" />
            <span class="help">0 = south, −90 = east, 90 = west</span>
            <span v-if="fieldError(`arrays[${index}].azimuth_deg`)" class="error">{{ fieldError(`arrays[${index}].azimuth_deg`) }}</span>
          </div>
          <div class="field">
            <label>Tilt (°)</label>
            <input v-model.number="a.tilt_deg" type="number" step="1" min="0" max="90" />
            <span v-if="fieldError(`arrays[${index}].tilt_deg`)" class="error">{{ fieldError(`arrays[${index}].tilt_deg`) }}</span>
          </div>
          <div class="field">
            <label>Temperature coefficient (%/°C)</label>
            <input v-model.number="a.temperature_coefficient_pct_per_c" type="number" step="0.05" />
            <span v-if="fieldError(`arrays[${index}].temperature_coefficient_pct_per_c`)" class="error">
              {{ fieldError(`arrays[${index}].temperature_coefficient_pct_per_c`) }}
            </span>
          </div>
          <div class="field">
            <label>Charge controller limit (W)</label>
            <input
              :value="a.charge_controller_limit_w ?? ''"
              type="number"
              min="0"
              placeholder="No limit"
              @input="setLimit(a, $event)"
            />
            <span v-if="fieldError(`arrays[${index}].charge_controller_limit_w`)" class="error">
              {{ fieldError(`arrays[${index}].charge_controller_limit_w`) }}
            </span>
          </div>
        </div>
        <details class="reference">
          <summary>Horizon (advanced)</summary>
          <p class="hint">Points are azimuth (°, array convention) and elevation (°). Direct sun below the line is ignored.</p>
          <div v-for="(h, hi) in a.horizon" :key="hi" class="hours-row">
            <input v-model.number="h.azimuth_deg" type="number" step="1" placeholder="Azimuth" />
            <input v-model.number="h.elevation_deg" type="number" step="1" placeholder="Elevation" />
            <button type="button" class="small danger" @click="removeHorizon(a, hi)">Remove</button>
          </div>
          <button type="button" class="small" @click="addHorizon(a)">Add horizon point</button>
        </details>
        <button type="button" class="small danger" style="margin-top: 0.6rem" @click="removeArray(index)">
          Remove array
        </button>
      </div>
    </section>

    <section class="card">
      <h2>Battery</h2>
      <div class="grid cols-3">
        <div class="field">
          <label>Capacity (Wh)</label>
          <input v-model.number="plant.battery.capacity_wh" type="number" step="1" />
          <span v-if="fieldError('battery.capacity_wh')" class="error">{{ fieldError("battery.capacity_wh") }}</span>
        </div>
        <div class="field">
          <label>Reserve (%)</label>
          <input v-model.number="plant.battery.reserve_pct" type="number" step="1" min="0" max="90" />
          <span v-if="fieldError('battery.reserve_pct')" class="error">{{ fieldError("battery.reserve_pct") }}</span>
        </div>
        <div class="field">
          <label>Round-trip efficiency (%)</label>
          <input v-model.number="plant.battery.round_trip_efficiency_pct" type="number" step="1" />
        </div>
        <div class="field">
          <label>Max charge (W)</label>
          <input v-model.number="plant.battery.max_charge_w" type="number" step="1" />
        </div>
        <div class="field">
          <label>Max discharge (W)</label>
          <input v-model.number="plant.battery.max_discharge_w" type="number" step="1" />
        </div>
      </div>
    </section>

    <section class="card">
      <h2>Inverter</h2>
      <div class="grid cols-2">
        <div class="field">
          <label>Max output (W)</label>
          <input v-model.number="plant.inverter.max_output_w" type="number" step="1" />
        </div>
        <div class="field">
          <label>Idle power (W)</label>
          <input v-model.number="plant.inverter.idle_w" type="number" step="1" />
        </div>
      </div>
    </section>

    <section class="card">
      <h2>Base load</h2>
      <p class="hint">
        Always-on load that is not covered by a load profile. Leave the daily base load at 0 to
        learn it from history. Set a daily energy budget to distribute a fixed amount of energy
        across the day instead.
      </p>
      <div class="grid cols-2">
        <div class="field">
          <label>Daily base load (kWh)</label>
          <input v-model.number="plant.base_load.daily_kwh" type="number" min="0" step="0.1" />
          <span class="help">For example, 10 kWh is 10,000 Wh over the day. 0 disables the budget.</span>
          <span v-if="fieldError('base_load.daily_kwh')" class="error">
            {{ fieldError("base_load.daily_kwh") }}
          </span>
        </div>
        <div class="field">
          <label>Distribution</label>
          <select v-model="plant.base_load.distribution" :disabled="!plant.base_load.daily_kwh">
            <option value="history">Match the historic hourly pattern</option>
            <option value="even">Evenly across all 24 hours</option>
          </select>
          <span class="help">
            Matching history gives each hour a share based on its average load over the last 14
            days; hours with no history get 0. If no hour has usable history it falls back to an
            even split.
          </span>
          <span v-if="fieldError('base_load.distribution')" class="error">
            {{ fieldError("base_load.distribution") }}
          </span>
        </div>
        <div class="field">
          <label>Default base load (W)</label>
          <input v-model.number="plant.default_base_load_w" type="number" step="10" min="0" />
          <span class="help">
            Fallback for hours without enough history when no daily budget is configured.
          </span>
          <span v-if="fieldError('default_base_load_w')" class="error">
            {{ fieldError("default_base_load_w") }}
          </span>
        </div>
      </div>
    </section>

    <section class="card">
      <h2>Advanced</h2>
      <div class="grid cols-3">
        <div class="field">
          <label>System losses (%)</label>
          <input v-model.number="plant.system_losses_pct" type="number" step="0.5" />
        </div>
        <div class="field">
          <label>Forecast horizon (hours)</label>
          <input v-model.number="plant.forecast.horizon_hours" type="number" step="1" />
        </div>
        <div class="field">
          <label>Forecast step (minutes)</label>
          <select v-model.number="plant.forecast.step_minutes">
            <option :value="15">15</option>
            <option :value="30">30</option>
            <option :value="60">60</option>
          </select>
        </div>
        <div class="field">
          <label>Stale after (minutes)</label>
          <input v-model.number="plant.forecast.stale_after_minutes" type="number" step="1" />
        </div>
        <div class="field">
          <label>Inverter polling (seconds)</label>
          <input v-model.number="plant.polling.inverter_seconds" type="number" step="10" />
        </div>
        <div class="field">
          <label>Weather polling (seconds)</label>
          <input v-model.number="plant.polling.weather_seconds" type="number" step="60" />
        </div>
      </div>
    </section>

    <div class="row between">
      <div class="row">
        <button class="primary" type="submit" :disabled="busy || deleting">
          {{ busy ? "Saving…" : "Save power plant" }}
        </button>
        <button type="button" class="ghost" @click="cancel">Cancel</button>
      </div>
      <button
        v-if="editing"
        type="button"
        class="danger"
        :disabled="busy || deleting"
        @click="deletePlant"
      >
        {{ deleting ? "Deleting…" : "Delete power plant" }}
      </button>
    </div>
  </form>
</template>
