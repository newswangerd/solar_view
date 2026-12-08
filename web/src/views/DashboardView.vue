<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { formatInTimeZone } from "date-fns-tz";
import { Line, Bar } from "vue-chartjs";
import { api, ApiError } from "../api";
import type {
  BaseLoadResult,
  Forecast,
  LoadProfileWithControl,
  PlantSummary,
  PowerPlant,
} from "../types";
import { fmtEnergy, fmtPct, fmtTime, fmtWatts } from "../format";

const route = useRoute();
const plantId = computed(() => String(route.params.id));

const plant = ref<PowerPlant | null>(null);
const summary = ref<PlantSummary | null>(null);
const forecast = ref<Forecast | null>(null);
const profiles = ref<LoadProfileWithControl[]>([]);
const baseLoad = ref<BaseLoadResult | null>(null);
const message = ref("");
const loading = ref(true);
const running = ref(false);
const now = ref(new Date());
let pollTimer: number | undefined;
let clockTimer: number | undefined;

const tz = computed(() => plant.value?.time_zone ?? "UTC");

async function load(showErrors = true) {
  try {
    const [p, pr, bl, allPlants] = await Promise.all([
      api.get<PowerPlant>(`/api/power-plants/${plantId.value}`),
      api.get<LoadProfileWithControl[]>(`/api/power-plants/${plantId.value}/load-profiles`),
      api.get<BaseLoadResult>(`/api/power-plants/${plantId.value}/base-load`).catch(() => null),
      api.get<PlantSummary[]>("/api/power-plants"),
    ]);
    plant.value = p;
    profiles.value = pr;
    baseLoad.value = bl;
    summary.value = allPlants.find((x) => x.id === p.id) ?? null;
    try {
      forecast.value = await api.get<Forecast>(`/api/power-plants/${plantId.value}/forecast`);
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) forecast.value = null;
      else throw err;
    }
  } catch (err) {
    if (showErrors) message.value = String(err);
  }
}

onMounted(async () => {
  await load();
  loading.value = false;
  pollTimer = window.setInterval(() => {
    if (document.visibilityState === "visible") void load(false);
  }, 60000);
  clockTimer = window.setInterval(() => (now.value = new Date()), 30000);
});

onBeforeUnmount(() => {
  if (pollTimer) window.clearInterval(pollTimer);
  if (clockTimer) window.clearInterval(clockTimer);
});

async function runForecast() {
  running.value = true;
  message.value = "";
  try {
    forecast.value = await api.post<Forecast>(`/api/power-plants/${plantId.value}/forecast/run`);
    await load(false);
  } catch (err) {
    message.value = err instanceof ApiError ? err.message : String(err);
  } finally {
    running.value = false;
  }
}

const steps = computed(() => forecast.value?.steps ?? []);
const hasBand = computed(() => steps.value.some((s) => s.pv_potential_p10_w !== null));
const palette = [
  "#2a9d8f",
  "#e76f51",
  "#8e7dbe",
  "#e9c46a",
  "#4d908e",
  "#f4a261",
  "#577590",
  "#9b5de5",
  "#00bbf9",
  "#f15bb5",
];

function localDay(date: Date): string {
  try {
    return formatInTimeZone(date, tz.value, "yyyy-MM-dd");
  } catch {
    return date.toISOString().slice(0, 10);
  }
}

const midnights = computed(() => {
  const out: string[] = [];
  let last = "";
  for (const s of steps.value) {
    const day = localDay(new Date(s.time));
    if (last && day !== last) out.push(s.time);
    last = day;
  }
  return out;
});

const snowBands = computed(() => {
  const out: { start: string; end: string }[] = [];
  let start: string | null = null;
  let last = "";
  for (const s of steps.value) {
    const end = new Date(new Date(s.time).getTime() + s.step_hours * 3600 * 1000).toISOString();
    if (s.snow_covered) {
      if (!start) start = s.time;
      last = end;
    } else if (start) {
      out.push({ start, end: last });
      start = null;
    }
  }
  if (start) out.push({ start, end: last });
  return out;
});

const loadDatasets = computed(() => {
  const list: any[] = [];
  const solarPotential = steps.value.map((s) => s.pv_potential_w);
  list.push({
    label: "Load: base + idle",
    data: steps.value.map((s) => s.base_load_w + s.idle_w),
    borderColor: "#8b96a5",
    backgroundColor: "rgba(139, 150, 165, 0.45)",
    fill: true,
    stack: "load",
    pointRadius: 0,
    tension: 0.15,
  });
  const ordered = [...profiles.value].sort((a, b) => b.priority - a.priority);
  ordered.forEach((p, index) => {
    const color = palette[index % palette.length];
    list.push({
      label: p.name,
      data: steps.value.map((s) => {
        const d = s.profiles[p.id];
        return d?.running ? d.power_w : 0;
      }),
      borderColor: color,
      backgroundColor: color + "80",
      fill: true,
      stack: "load",
      pointRadius: 0,
      tension: 0.15,
    });
  });
  list.push({
    label: "PV potential",
    data: solarPotential,
    borderColor: "#e9b949",
    backgroundColor: "transparent",
    fill: false,
    stack: "solarPotential",
    pointRadius: 0,
    borderWidth: 2,
    tension: 0.2,
    yAxisID: "y",
  });
  list.push({
    label: "PV used",
    data: steps.value.map((s) => s.pv_power_w),
    borderColor: "#e9b949",
    borderDash: [6, 4],
    backgroundColor: "transparent",
    fill: false,
    stack: "solarUsed",
    pointRadius: 0,
    borderWidth: 1.5,
    tension: 0.2,
    yAxisID: "y",
  });
  if (hasBand.value) {
    list.push({
      label: "PV P10",
      data: steps.value.map((s) => s.pv_potential_p10_w),
      borderColor: "rgba(233,185,73,0.5)",
      borderDash: [2, 4],
      fill: false,
      stack: "solarP10",
      pointRadius: 0,
      borderWidth: 1,
      yAxisID: "y",
    });
    list.push({
      label: "PV P90",
      data: steps.value.map((s) => s.pv_potential_p90_w),
      borderColor: "rgba(233,185,73,0.5)",
      borderDash: [2, 4],
      fill: false,
      stack: "solarP90",
      pointRadius: 0,
      borderWidth: 1,
      yAxisID: "y",
    });
  }
  list.push({
    label: "SOC end",
    data: steps.value.map((s) => s.state_of_charge_end_pct),
    borderColor: "#669bbc",
    backgroundColor: "transparent",
    fill: false,
    pointRadius: 0,
    borderWidth: 2,
    yAxisID: "y1",
  });
  return list;
});

const chartData = computed(() => ({
  labels: steps.value.map((s) => new Date(s.time)),
  datasets: loadDatasets.value,
}));

const chartOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  interaction: { mode: "index" as const, intersect: false },
  plugins: {
    legend: { labels: { boxWidth: 12 } },
    backgroundBands: { midnights: midnights.value, snow: snowBands.value },
    reserveLine: { pct: reserve.value },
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
    y: {
      stacked: true,
      beginAtZero: true,
      title: { display: true, text: "Power (W)" },
    },
    y1: {
      position: "right" as const,
      min: 0,
      max: 100,
      title: { display: true, text: "SOC (%)" },
      grid: { drawOnChartArea: false },
    },
  },
}));

const baseLoadData = computed(() => {
  const result = baseLoad.value;
  return {
    labels: Array.from({ length: 24 }, (_, h) => `${String(h).padStart(2, "0")}:00`),
    datasets: [
      {
        label: "Base load",
        data: result?.hour_w ?? Array(24).fill(0),
        backgroundColor: (result?.source ?? []).map((s) =>
          s === "learned" ? "#2a9d8f" : s === "profile" ? "#8e7dbe" : "#8b96a5",
        ),
        borderWidth: 0,
      },
    ],
  };
});

const baseLoadOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  plugins: { legend: { display: false } },
  scales: {
    y: { beginAtZero: true, title: { display: true, text: "W" } },
  },
}));

const reserve = computed(() => plant.value?.battery.reserve_pct ?? 0);
const sortedEvents = computed(() =>
  [...(forecast.value?.events ?? [])].sort((a, b) => a.time.localeCompare(b.time)),
);

function profileName(id: string): string {
  return profiles.value.find((p) => p.id === id)?.name ?? id;
}

const profileRows = computed(() => {
  const ordered = [...profiles.value].sort((a, b) => b.priority - a.priority);
  return ordered;
});

function cellStyle(step: any, profileId: string) {
  const d = step.profiles?.[profileId];
  if (!d) return { background: "transparent" };
  const maxPower = Math.max(1000, d.power_w || d.demand_w || 0);
  const intensity = d.running ? 0.45 + 0.55 * Math.min(1, d.power_w / maxPower) : 0.45;
  return { opacity: intensity };
}

function cellTitle(step: any, profile: LoadProfileWithControl): string {
  const d = step.profiles?.[profile.id];
  if (!d) return `${profile.name}: no decision`;
  return `${fmtTime(step.time, tz.value)} — ${profile.name}: ${d.reason}, ${fmtWatts(
    d.running ? d.power_w : d.demand_w,
  )}, ${fmtEnergy(d.energy_today_wh)} today`;
}

function reasonLabel(reason: string): string {
  return reason.replaceAll("_", " ");
}

const scheduleColumns = computed(() => `170px repeat(${steps.value.length}, 9px)`);

const latest = computed(() => summary.value?.latest_snapshot ?? null);

function headerLabel(index: number): string {
  const step = steps.value[index];
  if (!step) return "";
  const date = new Date(step.time);
  if (index === 0) return formatInTimeZone(date, tz.value, "EEE HH:mm");
  const prev = new Date(steps.value[index - 1].time);
  const day = formatInTimeZone(date, tz.value, "yyyy-MM-dd");
  const prevDay = formatInTimeZone(prev, tz.value, "yyyy-MM-dd");
  if (day !== prevDay) return formatInTimeZone(date, tz.value, "EEE d");
  if (index % 6 === 0) return formatInTimeZone(date, tz.value, "HH:mm");
  return "";
}
</script>

<template>
  <div class="row between" style="margin-bottom: 0.6rem">
    <div class="row">
      <router-link to="/">← Power plants</router-link>
      <h1 style="margin: 0">{{ plant?.name ?? "Power plant" }}</h1>
    </div>
    <div class="row">
      <span class="muted small">{{ fmtTime(now.toISOString(), tz) }}</span>
      <button class="primary" :disabled="running" @click="runForecast">
        {{ running ? "Running…" : "Run forecast now" }}
      </button>
    </div>
  </div>

  <nav class="nav" style="margin-bottom: 1rem">
    <router-link :to="`/plants/${plantId}`" class="router-link-active">Dashboard</router-link>
    <router-link :to="`/plants/${plantId}/profiles`">Load profiles</router-link>
    <router-link :to="`/plants/${plantId}/history`">History</router-link>
    <router-link :to="`/plants/${plantId}/accuracy`">Accuracy</router-link>
    <router-link :to="`/plants/${plantId}/alerts`">Alerts</router-link>
    <router-link :to="`/plants/${plantId}/edit`">Edit plant</router-link>
  </nav>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <template v-else>
    <div v-if="forecast?.stale" class="banner">
      The latest snapshot is stale, so this forecast may not reflect current conditions.
    </div>
    <div v-if="forecast?.truncated_reason" class="banner info">
      Forecast truncated: {{ reasonLabel(forecast.truncated_reason) }}.
    </div>

    <section class="card">
      <h2>Current state</h2>
      <p v-if="!latest" class="muted">No snapshot has been received yet.</p>
      <div v-else class="tiles">
        <div class="tile">
          <div class="label">State of charge</div>
          <div class="value">{{ fmtPct(latest.state_of_charge_pct) }}</div>
          <div class="bar">
            <div
              class="bar-fill"
              :style="{ width: `${Math.max(0, Math.min(100, latest.state_of_charge_pct))}%` }"
            ></div>
          </div>
        </div>
        <div class="tile">
          <div class="label">Solar</div>
          <div class="value">{{ fmtWatts(latest.pv_power_w) }}</div>
        </div>
        <div class="tile">
          <div class="label">Load</div>
          <div class="value">{{ fmtWatts(latest.load_power_w) }}</div>
        </div>
        <div class="tile">
          <div class="label">Battery</div>
          <div class="value">
            {{ latest.battery_power_w >= 0 ? "Discharging" : "Charging" }}
          </div>
          <div class="small muted">{{ fmtWatts(Math.abs(latest.battery_power_w)) }}</div>
        </div>
      </div>
      <p class="small muted" style="margin-top: 0.5rem">
        Snapshot: {{ fmtTime(latest?.timestamp, tz) }}
        <span v-if="latest?.curtailed"> · curtailed</span>
      </p>
    </section>

    <section class="card">
      <div class="row between">
        <h2>Forecast</h2>
        <span class="small muted">
          {{ steps.length }} steps · generated {{ fmtTime(forecast?.generated_at, tz) }}
        </span>
      </div>
      <p v-if="!forecast || steps.length === 0" class="muted">
        No forecast yet. Add weather data and run a forecast.
      </p>
      <template v-else>
        <div class="chart-wrap tall">
          <Line :data="chartData" :options="chartOptions" />
        </div>
        <div class="legend">
          <span style="color: #e9b949">PV potential (dashed used)</span>
          <span style="color: #669bbc">SOC end (%)</span>
          <span style="color: #8b96a5">Load</span>
          <span style="color: #6ea0dc">Snow shaded</span>
        </div>
      </template>
    </section>

    <section class="card">
      <h2>Schedule</h2>
      <p v-if="steps.length === 0" class="muted">No forecast steps.</p>
      <div v-else class="schedule">
        <div class="schedule-grid" :style="{ gridTemplateColumns: scheduleColumns }">
          <div class="schedule-cell name head">Profile</div>
          <div
            v-for="(step, index) in steps"
            :key="`h${index}`"
            class="schedule-cell head"
            :title="fmtTime(step.time, tz)"
          >
            {{ headerLabel(index) }}
          </div>
          <template v-for="profile in profileRows" :key="profile.id">
            <div class="schedule-cell name" :title="profile.name">{{ profile.name }}</div>
            <div
              v-for="(step, index) in steps"
              :key="`${profile.id}-${index}`"
              :class="['schedule-cell', `reason-${step.profiles?.[profile.id]?.reason ?? 'no_demand'}`]"
              :style="cellStyle(step, profile.id)"
              :title="cellTitle(step, profile)"
            ></div>
          </template>
        </div>
      </div>
      <div class="legend">
        <span class="reason-running" style="color: #1a9c63">running</span>
        <span style="color: #0f6b43">kept running</span>
        <span style="color: #e08600">blocked</span>
        <span style="color: #cf3a2e">below min SOC</span>
        <span style="color: #8b96a5">outside hours</span>
        <span style="color: #dfe4ea">no demand / limit</span>
        <span style="color: #8a4fd3">expression error</span>
      </div>
    </section>

    <div class="grid cols-2">
      <section class="card">
        <h2>Events</h2>
        <p v-if="sortedEvents.length === 0" class="muted">No forecast events.</p>
        <ul v-else class="events">
          <li v-for="(ev, index) in sortedEvents" :key="index">
            <span :class="['badge', ev.severity]">{{ ev.severity }}</span>
            <div>
              <div>{{ ev.message }}</div>
              <div class="small muted">
                {{ fmtTime(ev.time, tz) }}
                <span v-if="ev.profile_id"> · {{ profileName(ev.profile_id) }}</span>
              </div>
            </div>
          </li>
        </ul>
      </section>

      <section class="card">
        <h2>Base load</h2>
        <div class="chart-wrap short">
          <Bar :data="baseLoadData" :options="baseLoadOptions" />
        </div>
        <p class="small muted">
          Colours: learned, default, or from a base-load profile. Profiles without a load
          controller are counted in base load history.
        </p>
      </section>
    </div>
  </template>
</template>

<style scoped>
.bar {
  height: 5px;
  border-radius: 4px;
  background: var(--border);
  overflow: hidden;
  margin-top: 0.25rem;
}
.bar-fill {
  height: 100%;
  background: var(--accent);
}
</style>
