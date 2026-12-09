<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { formatInTimeZone } from "date-fns-tz";
import { addDays, format, parseISO } from "date-fns";
import { Line } from "vue-chartjs";
import "../charts";
import { api, ApiError } from "../api";
import type {
  LoadProfile,
  PowerPlant,
  Scenario,
  ScenarioLoad,
  ScenarioSimulation,
} from "../types";
import { fmtEnergy, fmtPct, fmtTime, fmtWatts } from "../format";

const route = useRoute();
const router = useRouter();
const plantId = computed(() => String(route.params.id));

const plant = ref<PowerPlant | null>(null);
const scenarios = ref<Scenario[]>([]);
const profiles = ref<LoadProfile[]>([]);
const message = ref("");
const loading = ref(true);
const busy = ref("");

const startDay = ref("");

const sim = ref<ScenarioSimulation | null>(null);
const simScenario = ref<Scenario | null>(null);

const tz = computed(() => plant.value?.time_zone ?? "UTC");
const today = computed(() => {
  try {
    return formatInTimeZone(new Date(), tz.value, "yyyy-MM-dd");
  } catch {
    return format(new Date(), "yyyy-MM-dd");
  }
});
const maxDay = computed(() => format(addDays(parseISO(today.value), 13), "yyyy-MM-dd"));

async function load() {
  loading.value = true;
  try {
    const [p, sc, pr] = await Promise.all([
      api.get<PowerPlant>(`/api/power-plants/${plantId.value}`),
      api.get<Scenario[]>(`/api/power-plants/${plantId.value}/scenarios`),
      api.get<LoadProfile[]>(`/api/power-plants/${plantId.value}/load-profiles`),
    ]);
    plant.value = p;
    scenarios.value = sc;
    profiles.value = pr;
    if (!startDay.value) startDay.value = today.value;
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

function profileName(id: string): string {
  return profiles.value.find((p) => p.id === id)?.name ?? id;
}

function loadSummary(l: ScenarioLoad): string {
  if (l.kind === "fixed") {
    const amount = l.power_w !== null ? fmtWatts(l.power_w) : fmtEnergy(l.energy_wh);
    return `${l.name}: day ${l.day} ${l.start}–${l.end}, ${amount}`;
  }
  return `${l.name}: run "${profileName(l.profile_id)}" from day ${l.day} ${l.start} until ${fmtEnergy(l.energy_wh)}`;
}

function errorMessage(err: unknown): string {
  return err instanceof ApiError ? err.message : String(err);
}

async function runForecastQuietly() {
  try {
    await api.post(`/api/power-plants/${plantId.value}/forecast/run`);
  } catch (err) {
    if (!(err instanceof ApiError && err.status === 404)) throw err;
  }
}

async function simulate(sc: Scenario) {
  busy.value = sc.id;
  message.value = "";
  sim.value = null;
  try {
    sim.value = await api.post<ScenarioSimulation>(`/api/scenarios/${sc.id}/simulate`, {
      start_day: startDay.value,
    });
    simScenario.value = sc;
  } catch (err) {
    if (err instanceof ApiError && err.code === "no_data") {
      message.value = "No snapshot yet, so nothing can be simulated.";
    } else {
      message.value = errorMessage(err);
    }
  } finally {
    busy.value = "";
  }
}

async function activate(sc: Scenario) {
  busy.value = sc.id;
  message.value = "";
  try {
    await api.post(`/api/scenarios/${sc.id}/activate`, { start_day: startDay.value });
    await runForecastQuietly();
    await load();
  } catch (err) {
    message.value = errorMessage(err);
  } finally {
    busy.value = "";
  }
}

async function deactivate(sc: Scenario) {
  busy.value = sc.id;
  message.value = "";
  try {
    await api.post(`/api/scenarios/${sc.id}/deactivate`);
    await runForecastQuietly();
    await load();
  } catch (err) {
    message.value = errorMessage(err);
  } finally {
    busy.value = "";
  }
}

async function remove(sc: Scenario) {
  if (!confirm(`Delete scenario "${sc.name}"?`)) return;
  busy.value = sc.id;
  message.value = "";
  try {
    await api.del(`/api/scenarios/${sc.id}`);
    if (simScenario.value?.id === sc.id) {
      sim.value = null;
      simScenario.value = null;
    }
    await load();
  } catch (err) {
    message.value = errorMessage(err);
  } finally {
    busy.value = "";
  }
}

function edit(sc: Scenario) {
  if (sc.activation) return;
  router.push(`/scenarios/${sc.id}/edit`);
}

const simSteps = computed(() => sim.value?.scenario.steps ?? []);

const chartDatasets = computed(() => {
  const base = sim.value?.baseline.steps ?? [];
  const profileIDs = new Set(
    (simScenario.value?.loads ?? [])
      .filter((l) => l.kind === "profile")
      .map((l) => l.profile_id),
  );
  return [
    {
      label: "SOC without",
      data: simSteps.value.map((_, i) => base[i]?.state_of_charge_end_pct ?? null),
      borderColor: "#8b96a5",
      borderDash: [6, 4],
      backgroundColor: "transparent",
      fill: false,
      pointRadius: 0,
      borderWidth: 1.5,
      yAxisID: "y1",
    },
    {
      label: "SOC with",
      data: simSteps.value.map((s) => s.state_of_charge_end_pct),
      borderColor: "#2a6fdb",
      backgroundColor: "transparent",
      fill: false,
      pointRadius: 0,
      borderWidth: 2,
      yAxisID: "y1",
    },
    {
      label: "Scenario load",
      data: simSteps.value.map((s) => {
        let w = s.scenario_load_w ?? 0;
        for (const id of profileIDs) {
          const d = s.profiles[id];
          if (d?.running) w += d.power_w;
        }
        return w;
      }),
      borderColor: "#c2569b",
      backgroundColor: "rgba(194, 86, 155, 0.35)",
      fill: true,
      pointRadius: 0,
      tension: 0.15,
      yAxisID: "y",
    },
  ];
});

const chartData = computed(() => ({
  labels: simSteps.value.map((s) => new Date(s.time)),
  datasets: chartDatasets.value,
}));

const chartOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  interaction: { mode: "index" as const, intersect: false },
  plugins: {
    legend: { labels: { boxWidth: 12 } },
    reserveLine: { pct: plant.value?.battery.reserve_pct ?? 0 },
    tooltip: {
      callbacks: {
        title: (items: any[]) =>
          items.length ? fmtTime(new Date(items[0].parsed.x).toISOString(), tz.value) : "",
      },
    },
  },
  scales: {
    x: {
      type: "time" as const,
      time: { displayFormats: { hour: "HH:mm", day: "EEE d" } },
      ticks: {
        maxRotation: 0,
        autoSkip: true,
        callback: (value: number | string) =>
          formatInTimeZone(new Date(value), tz.value, "EEE d HH:mm"),
      },
    },
    y: { beginAtZero: true, title: { display: true, text: "Power (W)" } },
    y1: {
      position: "right" as const,
      min: 0,
      max: 100,
      title: { display: true, text: "SOC (%)" },
      grid: { drawOnChartArea: false },
    },
  },
}));

function signedEnergy(wh: number): string {
  const text = fmtEnergy(wh);
  return wh > 0 ? `+${text}` : text;
}

const simTitle = computed(() =>
  sim.value && simScenario.value
    ? `Simulation: ${simScenario.value.name} from ${sim.value.start_day}`
    : "",
);
</script>

<template>
  <div class="row between">
    <div class="row">
      <router-link :to="`/plants/${plantId}`">← {{ plant?.name ?? "Plant" }}</router-link>
      <h1 style="margin: 0">Scenarios</h1>
    </div>
    <router-link :to="`/plants/${plantId}/scenarios/new`">
      <button class="primary">Add scenario</button>
    </router-link>
  </div>

  <p class="hint">
    A scenario is a set of one-off loads, such as using the hot tub tonight or charging the car by
    50 kWh. Simulate it to see what it does to your battery, or activate it to add it to the real
    forecast.
  </p>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <section class="card">
    <div class="field" style="max-width: 16rem">
      <label for="start-day">Start day</label>
      <input
        id="start-day"
        v-model="startDay"
        type="date"
        :min="today"
        :max="maxDay"
      />
      <span class="help">Day 0 of every scenario is this day.</span>
    </div>
  </section>

  <section class="card">
    <p v-if="scenarios.length === 0" class="muted">No scenarios yet.</p>
    <div v-for="sc in scenarios" :key="sc.id" class="scenario-row">
      <div class="row between">
        <h2 style="margin: 0">{{ sc.name }}</h2>
        <span v-if="sc.activation" class="badge ok">Active from {{ sc.activation.start_day }}</span>
        <span v-else-if="sc.finished_at" class="muted small">
          Finished {{ fmtTime(sc.finished_at, tz) }}
        </span>
      </div>
      <ul class="small" style="margin: 0.4rem 0">
        <li v-for="(l, i) in sc.loads" :key="i">{{ loadSummary(l) }}</li>
      </ul>
      <div class="row">
        <button class="small" :disabled="Boolean(sc.activation) || busy === sc.id" @click="simulate(sc)">
          Simulate
        </button>
        <button
          v-if="!sc.activation"
          class="small primary"
          :disabled="busy === sc.id"
          @click="activate(sc)"
        >
          Activate
        </button>
        <button v-else class="small" :disabled="busy === sc.id" @click="deactivate(sc)">
          Deactivate
        </button>
        <button
          class="small"
          :disabled="Boolean(sc.activation)"
          :title="sc.activation ? 'Deactivate the scenario to edit it' : ''"
          @click="edit(sc)"
        >
          Edit
        </button>
        <button class="small danger" :disabled="busy === sc.id" @click="remove(sc)">Delete</button>
      </div>
    </div>
  </section>

  <section v-if="sim" class="card">
    <h2>{{ simTitle }}</h2>

    <p v-if="sim.comparison.scenario.battery_empty_at" class="banner danger">
      Battery reaches its reserve at {{ fmtTime(sim.comparison.scenario.battery_empty_at, tz) }}.
      <template v-if="sim.comparison.baseline.battery_empty_at">
        Without this scenario it would at
        {{ fmtTime(sim.comparison.baseline.battery_empty_at, tz) }}.
      </template>
    </p>
    <p v-else class="banner info">
      Battery stays above its reserve for the whole forecast.
    </p>

    <div class="grid cols-2">
      <div>
        <h3>Outcome</h3>
        <table>
          <thead>
            <tr>
              <th></th>
              <th>Without scenario</th>
              <th>With scenario</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>Lowest charge</td>
              <td>
                {{ fmtPct(sim.comparison.baseline.min_soc_pct) }}
                <span v-if="sim.comparison.baseline.min_soc_time" class="muted small">
                  at {{ fmtTime(sim.comparison.baseline.min_soc_time, tz) }}
                </span>
              </td>
              <td>
                {{ fmtPct(sim.comparison.scenario.min_soc_pct) }}
                <span v-if="sim.comparison.scenario.min_soc_time" class="muted small">
                  at {{ fmtTime(sim.comparison.scenario.min_soc_time, tz) }}
                </span>
              </td>
            </tr>
            <tr>
              <td>Charge at end</td>
              <td>{{ fmtPct(sim.comparison.baseline.end_soc_pct) }}</td>
              <td>{{ fmtPct(sim.comparison.scenario.end_soc_pct) }}</td>
            </tr>
            <tr>
              <td>Battery reaches reserve</td>
              <td>
                {{
                  sim.comparison.baseline.battery_empty_at
                    ? fmtTime(sim.comparison.baseline.battery_empty_at, tz)
                    : "never"
                }}
              </td>
              <td>
                {{
                  sim.comparison.scenario.battery_empty_at
                    ? fmtTime(sim.comparison.scenario.battery_empty_at, tz)
                    : "never"
                }}
              </td>
            </tr>
            <tr>
              <td>Energy not supplied</td>
              <td>{{ fmtEnergy(sim.comparison.baseline.unmet_wh) }}</td>
              <td>{{ fmtEnergy(sim.comparison.scenario.unmet_wh) }}</td>
            </tr>
            <tr>
              <td>Solar wasted</td>
              <td>{{ fmtEnergy(sim.comparison.baseline.curtailed_wh) }}</td>
              <td>{{ fmtEnergy(sim.comparison.scenario.curtailed_wh) }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div>
        <h3>Loads</h3>
        <table>
          <thead>
            <tr>
              <th>Name</th>
              <th>Starts</th>
              <th>Finishes</th>
              <th>Energy</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="l in sim.scenario.scenarios ?? []" :key="`${l.load_index}`">
              <td>{{ l.name }}</td>
              <td>{{ fmtTime(l.start_time, tz) }}</td>
              <td>
                <template v-if="l.kind === 'fixed'">{{ fmtTime(l.end_time, tz) }}</template>
                <template v-else-if="l.completed">{{ fmtTime(l.end_time, tz) }}</template>
                <template v-else>Not within the forecast</template>
              </td>
              <td>
                <template v-if="l.kind === 'fixed'">{{ fmtEnergy(l.energy_wh) }}</template>
                <template v-else>
                  {{ fmtEnergy(l.delivered_wh) }} of {{ fmtEnergy(l.energy_wh) }}
                </template>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <h3>New events</h3>
    <ul v-if="sim.comparison.new_events.length" class="list">
      <li v-for="(ev, i) in sim.comparison.new_events" :key="i">
        <span :class="['badge', ev.severity]">{{ ev.severity }}</span>
        {{ ev.message }}
      </li>
    </ul>
    <p v-else class="muted">No new forecast events.</p>

    <template v-if="sim.comparison.profile_energy.length">
      <h3>Energy change by profile</h3>
      <table>
        <thead>
          <tr>
            <th>Profile</th>
            <th>Without</th>
            <th>With</th>
            <th>Change</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in sim.comparison.profile_energy" :key="row.profile_id">
            <td>{{ profileName(row.profile_id) }}</td>
            <td>{{ fmtEnergy(row.baseline_wh) }}</td>
            <td>{{ fmtEnergy(row.scenario_wh) }}</td>
            <td>{{ signedEnergy(row.scenario_wh - row.baseline_wh) }}</td>
          </tr>
        </tbody>
      </table>
    </template>

    <div class="chart-wrap tall">
      <Line :data="chartData" :options="chartOptions" />
    </div>
  </section>
</template>
