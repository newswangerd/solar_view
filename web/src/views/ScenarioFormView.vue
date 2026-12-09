<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { formatInTimeZone } from "date-fns-tz";
import { api, ApiError } from "../api";
import type { LoadProfile, PowerPlant, Scenario, ScenarioLoad } from "../types";

const route = useRoute();
const router = useRouter();
const editing = computed(() => Boolean(route.params.sid));

interface LoadUI {
  mode: "power" | "energy";
  kwh: number | string;
}

const loadUI = ref<LoadUI[]>([]);

function blankScenario(): Scenario {
  return {
    id: "",
    power_plant_id: "",
    name: "",
    loads: [],
    activation: null,
    finished_at: null,
    created_at: "",
    updated_at: "",
  };
}

const form = reactive<Scenario>(blankScenario());
const plantId = computed(() => String(route.params.id ?? form.power_plant_id ?? ""));

const plant = ref<PowerPlant | null>(null);
const profiles = ref<LoadProfile[]>([]);
const message = ref("");
const fields = ref<Record<string, string>>({});
const loading = ref(true);
const saving = ref(false);

function loadUIFor(l: ScenarioLoad): LoadUI {
  if (l.kind === "fixed" && l.energy_wh === null) {
    return { mode: "power", kwh: 0 };
  }
  return { mode: "energy", kwh: (l.energy_wh ?? 0) / 1000 };
}

function setFromScenario(sc: Scenario) {
  Object.assign(form, JSON.parse(JSON.stringify(sc)));
  form.loads = Array.isArray(form.loads) ? form.loads : [];
  loadUI.value = form.loads.map(loadUIFor);
}

function nextFullHour(offsetHours: number): string {
  const tz = plant.value?.time_zone || "UTC";
  return formatInTimeZone(new Date(Date.now() + offsetHours * 3_600_000), tz, "HH") + ":00";
}

async function load() {
  loading.value = true;
  try {
    let sc: Scenario | null = null;
    if (editing.value) {
      sc = await api.get<Scenario>(`/api/scenarios/${route.params.sid}`);
      plant.value = await api.get<PowerPlant>(`/api/power-plants/${sc.power_plant_id}`);
      setFromScenario(sc);
    } else {
      plant.value = await api.get<PowerPlant>(`/api/power-plants/${route.params.id}`);
      setFromScenario(blankScenario());
      form.power_plant_id = plant.value.id;
    }
    const all = await api.get<LoadProfile[]>(
      `/api/power-plants/${plant.value.id}/load-profiles`,
    );
    profiles.value = all.filter((p) => p.builtin === "");
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

function addFixedLoad() {
  form.loads.push({
    kind: "fixed",
    name: "",
    day: 0,
    start: nextFullHour(1),
    end: nextFullHour(3),
    power_w: null,
    energy_wh: null,
    profile_id: "",
  });
  loadUI.value.push({ mode: "power", kwh: 0 });
}

function addProfileRun() {
  form.loads.push({
    kind: "profile",
    name: "",
    day: 0,
    start: nextFullHour(1),
    end: "",
    power_w: null,
    energy_wh: null,
    profile_id: "",
  });
  loadUI.value.push({ mode: "energy", kwh: 0 });
}

function removeLoad(index: number) {
  form.loads.splice(index, 1);
  loadUI.value.splice(index, 1);
}

function onProfilePicked(index: number) {
  const l = form.loads[index];
  if (!l.name.trim()) {
    const p = profiles.value.find((p) => p.id === l.profile_id);
    if (p) l.name = p.name;
  }
}

function profileName(id: string): string {
  return profiles.value.find((p) => p.id === id)?.name ?? id;
}

async function save() {
  saving.value = true;
  fields.value = {};
  message.value = "";
  try {
    const loads = form.loads.map((l, i) => {
      const ui = loadUI.value[i] ?? { mode: "energy" as const, kwh: 0 };
      const out: ScenarioLoad = { ...l };
      if (l.kind === "fixed") {
        out.profile_id = "";
        if (ui.mode === "power") {
          out.power_w = l.power_w === null || l.power_w === undefined ? null : Number(l.power_w);
          out.energy_wh = null;
        } else {
          out.energy_wh = ui.kwh === "" ? null : Number(ui.kwh) * 1000;
          out.power_w = null;
        }
      } else {
        out.power_w = null;
        out.end = "";
        out.energy_wh = ui.kwh === "" ? null : Number(ui.kwh) * 1000;
      }
      return out;
    });
    const body = { name: form.name, loads };
    if (editing.value) {
      await api.put<Scenario>(`/api/scenarios/${form.id}`, body);
    } else {
      await api.post<Scenario>(`/api/power-plants/${plantId.value}/scenarios`, body);
    }
    await router.push(`/plants/${plantId.value}/scenarios`);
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

function cancel() {
  router.push(`/plants/${plantId.value}/scenarios`);
}
</script>

<template>
  <div class="row between">
    <div class="row">
      <router-link :to="`/plants/${plantId}/scenarios`">← Scenarios</router-link>
      <h1 style="margin: 0">{{ editing ? "Edit scenario" : "New scenario" }}</h1>
    </div>
    <button class="ghost" @click="cancel">Cancel</button>
  </div>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <form v-else @submit.prevent="save">
    <section class="card">
      <div class="field">
        <label for="scenario-name">Name</label>
        <input id="scenario-name" v-model="form.name" required />
        <span v-if="fieldError('name')" class="error">{{ fieldError("name") }}</span>
      </div>
      <span v-if="fieldError('loads')" class="error">{{ fieldError("loads") }}</span>
    </section>

    <section v-for="(load, index) in form.loads" :key="index" class="card">
      <div class="row between">
        <h2>{{ load.kind === "fixed" ? "Fixed load" : "Profile run" }}</h2>
        <button type="button" class="small danger" @click="removeLoad(index)">Remove</button>
      </div>

      <div class="grid cols-2">
        <div class="field">
          <label>Name</label>
          <input v-model="load.name" />
          <span v-if="fieldError(`loads[${index}].name`)" class="error">
            {{ fieldError(`loads[${index}].name`) }}
          </span>
        </div>
        <div class="field">
          <label>Day</label>
          <select v-model.number="load.day">
            <option v-for="d in 14" :key="d - 1" :value="d - 1">
              {{ d === 1 ? "Day 0 (start day)" : `Day ${d - 1}` }}
            </option>
          </select>
          <span v-if="fieldError(`loads[${index}].day`)" class="error">
            {{ fieldError(`loads[${index}].day`) }}
          </span>
        </div>
        <div class="field">
          <label>Start</label>
          <input v-model="load.start" type="time" />
          <span v-if="fieldError(`loads[${index}].start`)" class="error">
            {{ fieldError(`loads[${index}].start`) }}
          </span>
        </div>
      </div>

      <template v-if="load.kind === 'fixed'">
        <div class="field">
          <label>End</label>
          <input v-model="load.end" type="time" />
          <span class="help">An end before the start means the next day.</span>
          <span v-if="fieldError(`loads[${index}].end`)" class="error">
            {{ fieldError(`loads[${index}].end`) }}
          </span>
        </div>
        <div class="row" style="margin-bottom: 0.7rem">
          <label class="row small">
            <input v-model="loadUI[index].mode" type="radio" value="power" /> Power
          </label>
          <label class="row small">
            <input v-model="loadUI[index].mode" type="radio" value="energy" /> Total energy
          </label>
        </div>
        <div v-if="loadUI[index].mode === 'power'" class="field">
          <label>Power (W)</label>
          <input v-model.number="load.power_w" type="number" step="1" min="0" />
          <span v-if="fieldError(`loads[${index}].power_w`)" class="error">
            {{ fieldError(`loads[${index}].power_w`) }}
          </span>
        </div>
        <div v-else class="field">
          <label>Total energy (kWh)</label>
          <input v-model.number="loadUI[index].kwh" type="number" step="0.1" min="0" />
          <span v-if="fieldError(`loads[${index}].energy_wh`)" class="error">
            {{ fieldError(`loads[${index}].energy_wh`) }}
          </span>
        </div>
      </template>

      <template v-else>
        <div class="field">
          <label>Load profile</label>
          <select v-model="load.profile_id" @change="onProfilePicked(index)">
            <option value="">Select a profile…</option>
            <option v-for="p in profiles" :key="p.id" :value="p.id">
              {{ p.name }}{{ p.enabled ? "" : " (disabled)" }}
            </option>
          </select>
          <span v-if="fieldError(`loads[${index}].profile_id`)" class="error">
            {{ fieldError(`loads[${index}].profile_id`) }}
          </span>
        </div>
        <div class="field">
          <label>Energy to deliver (kWh)</label>
          <input v-model.number="loadUI[index].kwh" type="number" step="0.1" min="0" />
          <span v-if="fieldError(`loads[${index}].energy_wh`)" class="error">
            {{ fieldError(`loads[${index}].energy_wh`) }}
          </span>
        </div>
        <p class="help">
          Runs under the profile's own rules (hours, power, minimum charge, priority) until it has
          used this much energy. Its daily energy limit is ignored during the run. A disabled
          profile runs only for this scenario.
        </p>
        <p class="muted small">Selected: {{ profileName(load.profile_id) }}</p>
      </template>
    </section>

    <div class="row" style="margin-bottom: 1rem">
      <button type="button" class="small" @click="addFixedLoad">Add fixed load</button>
      <button type="button" class="small" @click="addProfileRun">Add profile run</button>
    </div>

    <div class="row">
      <button class="primary" type="submit" :disabled="saving">Save scenario</button>
      <button type="button" class="ghost" @click="cancel">Cancel</button>
    </div>
  </form>
</template>
