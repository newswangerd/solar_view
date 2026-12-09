<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { formatInTimeZone, fromZonedTime } from "date-fns-tz";
import { Line, Bar } from "vue-chartjs";
import { api, ApiError } from "../api";
import type {
  BaseLoadResult,
  Forecast,
  LoadProfileWithControl,
  PlantSummary,
  PowerPlant,
  Scenario,
} from "../types";
import { fmtEnergy, fmtPct, fmtTime, fmtWatts } from "../format";

const route = useRoute();
const plantId = computed(() => String(route.params.id));

const plant = ref<PowerPlant | null>(null);
const summary = ref<PlantSummary | null>(null);
const forecast = ref<Forecast | null>(null);
const profiles = ref<LoadProfileWithControl[]>([]);
const scenarios = ref<Scenario[]>([]);
const baseLoad = ref<BaseLoadResult | null>(null);
const message = ref("");
const backfillMessage = ref("");
const backfillOK = ref(false);
const loading = ref(true);
const running = ref(false);
const backfilling = ref(false);
const now = ref(new Date());
let pollTimer: number | undefined;
let clockTimer: number | undefined;

const tz = computed(() => plant.value?.time_zone ?? "UTC");

async function load(showErrors = true) {
  try {
    const [p, pr, bl, allPlants, sc] = await Promise.all([
      api.get<PowerPlant>(`/api/power-plants/${plantId.value}`),
      api.get<LoadProfileWithControl[]>(`/api/power-plants/${plantId.value}/load-profiles`),
      api.get<BaseLoadResult>(`/api/power-plants/${plantId.value}/base-load`).catch(() => null),
      api.get<PlantSummary[]>("/api/power-plants"),
      api.get<Scenario[]>(`/api/power-plants/${plantId.value}/scenarios`).catch(() => []),
    ]);
    plant.value = p;
    profiles.value = pr;
    baseLoad.value = bl;
    scenarios.value = sc;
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

async function backfillHistory() {
  backfilling.value = true;
  backfillMessage.value = "";
  try {
    const result = await api.post<{ ok: boolean; error: string }>(
      `/api/power-plants/${plantId.value}/backfill`,
    );
    if (!result.ok) {
      throw new Error(result.error || "History backfill failed");
    }
    backfillOK.value = true;
    backfillMessage.value = "History backfilled from the plant's plugins.";
    await load(false);
  } catch (err) {
    backfillOK.value = false;
    backfillMessage.value = err instanceof ApiError ? err.message : String(err);
  } finally {
    backfilling.value = false;
  }
}

const steps = computed(() => forecast.value?.steps ?? []);

type RangeMode = "all" | "24h" | "3d" | "7d" | "custom";
const rangeMode = ref<RangeMode>("all");
const customFrom = ref("");
const customTo = ref("");

const forecastBounds = computed(() => {
  const list = steps.value;
  if (list.length === 0) return null;
  const start = new Date(list[0].time);
  const last = list[list.length - 1];
  const end = new Date(new Date(last.time).getTime() + last.step_hours * 3600 * 1000);
  return { start, end };
});

const presetHours: Record<Exclude<RangeMode, "all" | "custom">, number> = {
  "24h": 24,
  "3d": 72,
  "7d": 168,
};

const forecastRange = computed(() => {
  const bounds = forecastBounds.value;
  if (!bounds) return null;
  if (rangeMode.value === "all") return bounds;
  if (rangeMode.value === "custom") {
    if (!customFrom.value || !customTo.value) return bounds;
    const start = fromZonedTime(customFrom.value, tz.value);
    const end = fromZonedTime(customTo.value, tz.value);
    if (Number.isNaN(start.getTime()) || Number.isNaN(end.getTime()) || end <= start) {
      return bounds;
    }
    return { start, end };
  }
  const hours = presetHours[rangeMode.value];
  const end = new Date(
    Math.min(bounds.start.getTime() + hours * 3600 * 1000, bounds.end.getTime()),
  );
  return { start: bounds.start, end };
});

const visibleSteps = computed(() => {
  const range = forecastRange.value;
  if (!range) return [];
  const start = range.start.getTime();
  const end = range.end.getTime();
  return steps.value.filter((step) => {
    const at = new Date(step.time).getTime();
    return at >= start && at < end;
  });
});

function rangeStartInput(): string {
  const range = forecastRange.value;
  return range ? formatInTimeZone(range.start, tz.value, "yyyy-MM-dd'T'HH:mm") : "";
}

function rangeEndInput(): string {
  const range = forecastRange.value;
  return range ? formatInTimeZone(range.end, tz.value, "yyyy-MM-dd'T'HH:mm") : "";
}

function setRange(mode: Exclude<RangeMode, "custom">) {
  rangeMode.value = mode;
}

function startCustomRange() {
  if (rangeMode.value !== "custom") {
    customFrom.value = rangeStartInput();
    customTo.value = rangeEndInput();
  }
  rangeMode.value = "custom";
}

const customRangeInvalid = computed(() => {
  if (rangeMode.value !== "custom" || !customFrom.value || !customTo.value) return false;
  const start = fromZonedTime(customFrom.value, tz.value);
  const end = fromZonedTime(customTo.value, tz.value);
  return Number.isNaN(start.getTime()) || Number.isNaN(end.getTime()) || end <= start;
});

const hasBand = computed(() => visibleSteps.value.some((s) => s.pv_potential_p10_w !== null));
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
  for (const s of visibleSteps.value) {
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
  for (const s of visibleSteps.value) {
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
  const solarPotential = visibleSteps.value.map((s) => s.pv_potential_w);
  list.push({
    label: "Load: base + idle",
    data: visibleSteps.value.map((s) => s.base_load_w + s.idle_w),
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
      data: visibleSteps.value.map((s) => {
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
  if (visibleSteps.value.some((s) => (s.scenario_load_w ?? 0) > 0)) {
    list.push({
      label: "Scenario loads",
      data: visibleSteps.value.map((s) => s.scenario_load_w ?? 0),
      borderColor: "#c2569b",
      backgroundColor: "#c2569b99",
      fill: true,
      stack: "load",
      pointRadius: 0,
      tension: 0.15,
    });
  }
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
    data: visibleSteps.value.map((s) => s.pv_power_w),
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
      data: visibleSteps.value.map((s) => s.pv_potential_p10_w),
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
      data: visibleSteps.value.map((s) => s.pv_potential_p90_w),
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
    data: visibleSteps.value.map((s) => s.state_of_charge_end_pct),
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
  labels: visibleSteps.value.map((s) => new Date(s.time)),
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
          s === "learned"
            ? "#2a9d8f"
            : s === "daily"
              ? "#457b9d"
              : s === "profile"
                ? "#8e7dbe"
                : "#8b96a5",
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
const sortedEvents = computed(() => {
  const range = forecastRange.value;
  return [...(forecast.value?.events ?? [])]
    .filter((event) => {
      if (!range) return true;
      const at = new Date(event.time).getTime();
      return at >= range.start.getTime() && at < range.end.getTime();
    })
    .sort((a, b) => a.time.localeCompare(b.time));
});

function profileName(id: string): string {
  return profiles.value.find((p) => p.id === id)?.name ?? id;
}

function scenarioName(id: string): string {
  return scenarios.value.find((s) => s.id === id)?.name ?? id;
}

const profileRows = computed(() => {
  const ordered = [...profiles.value].sort((a, b) => b.priority - a.priority);
  return ordered;
});

interface ProfileTotal {
  id: string;
  name: string;
  color: string;
  energyWh: number;
  averageW: number;
  runningHours: number;
}

const rangeHours = computed(() =>
  visibleSteps.value.reduce((sum, step) => sum + step.step_hours, 0),
);

const profileTotals = computed<ProfileTotal[]>(() => {
  const ordered = [...profiles.value].sort((a, b) => b.priority - a.priority);
  const totals = new Map<
    string,
    { id: string; name: string; color: string; energyWh: number; runningHours: number }
  >();
  ordered.forEach((profile, index) => {
    totals.set(profile.id, {
      id: profile.id,
      name: profile.name,
      color: palette[index % palette.length],
      energyWh: 0,
      runningHours: 0,
    });
  });
  for (const step of visibleSteps.value) {
    for (const [profileID, decision] of Object.entries(step.profiles ?? {})) {
      const total = totals.get(profileID);
      if (!total || !decision.running) continue;
      total.energyWh += decision.power_w * step.step_hours;
      total.runningHours += step.step_hours;
    }
  }
  const hasDecision = (id: string) =>
    visibleSteps.value.some((step) => step.profiles?.[id] !== undefined);
  return ordered
    .map((profile, index) => {
      const total = totals.get(profile.id)!;
      return {
        ...total,
        color: palette[index % palette.length],
        averageW: rangeHours.value > 0 ? total.energyWh / rangeHours.value : 0,
      };
    })
    .filter((total) => total.energyWh > 0 || total.runningHours > 0 || hasDecision(total.id));
});

const totalProfileEnergyWh = computed(() =>
  profileTotals.value.reduce((sum, total) => sum + total.energyWh, 0),
);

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

const scheduleColumns = computed(() => `170px repeat(${visibleSteps.value.length}, 14px)`);

const latest = computed(() => summary.value?.latest_snapshot ?? null);

function headerLabel(index: number): string {
  const step = visibleSteps.value[index];
  if (!step) return "";
  const date = new Date(step.time);
  if (index === 0) return formatInTimeZone(date, tz.value, "EEE HH:mm");
  const prev = new Date(visibleSteps.value[index - 1].time);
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
      <button
        :disabled="backfilling"
        title="Load up to 7 days of history from this plant's plugins"
        @click="backfillHistory"
      >
        {{ backfilling ? "Backfilling…" : "Backfill history" }}
      </button>
      <button class="primary" :disabled="running" @click="runForecast">
        {{ running ? "Running…" : "Run forecast now" }}
      </button>
    </div>
  </div>

  <nav class="nav" style="margin-bottom: 1rem">
    <router-link :to="`/plants/${plantId}`" class="router-link-active">Dashboard</router-link>
    <router-link :to="`/plants/${plantId}/profiles`">Load profiles</router-link>
    <router-link :to="`/plants/${plantId}/scenarios`">Scenarios</router-link>
    <router-link :to="`/plants/${plantId}/history`">History</router-link>
    <router-link :to="`/plants/${plantId}/accuracy`">Accuracy</router-link>
    <router-link :to="`/plants/${plantId}/alerts`">Alerts</router-link>
    <router-link :to="`/plants/${plantId}/edit`">Edit plant</router-link>
  </nav>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="backfillMessage" :class="['banner', backfillOK ? 'info' : 'danger']">
    {{ backfillMessage }}
  </p>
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
          {{
            visibleSteps.length === steps.length
              ? `${steps.length} steps`
              : `${visibleSteps.length} of ${steps.length} steps`
          }}
          · generated {{ fmtTime(forecast?.generated_at, tz) }}
        </span>
      </div>
      <p v-if="!forecast || steps.length === 0" class="muted">
        No forecast yet. Add weather data and run a forecast.
      </p>
      <template v-else>
        <div class="forecast-range row">
          <span class="small muted">Range:</span>
          <button class="small" :class="{ primary: rangeMode === 'all' }" @click="setRange('all')">
            All
          </button>
          <button class="small" :class="{ primary: rangeMode === '24h' }" @click="setRange('24h')">
            24 h
          </button>
          <button class="small" :class="{ primary: rangeMode === '3d' }" @click="setRange('3d')">
            3 days
          </button>
          <button class="small" :class="{ primary: rangeMode === '7d' }" @click="setRange('7d')">
            7 days
          </button>
          <button class="small" :class="{ primary: rangeMode === 'custom' }" @click="startCustomRange">
            Custom…
          </button>
          <template v-if="rangeMode === 'custom'">
            <input v-model="customFrom" type="datetime-local" :title="`Start (${tz})`" />
            <span>–</span>
            <input v-model="customTo" type="datetime-local" :title="`End (${tz})`" />
          </template>
          <span class="small muted">
            <template v-if="forecastRange">
              {{ fmtTime(forecastRange.start.toISOString(), tz) }} –
              {{ fmtTime(forecastRange.end.toISOString(), tz) }}
            </template>
            · times in {{ tz }}
          </span>
          <span v-if="customRangeInvalid" class="error">Start must be before end.</span>
        </div>
        <p v-if="visibleSteps.length === 0" class="banner">
          No forecast steps in the selected range.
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
      </template>
    </section>

    <section class="card">
      <div class="row between">
        <h2>Load profile totals</h2>
        <span class="small muted">
          {{ rangeHours.toFixed(1) }} h selected · times in {{ tz }}
        </span>
      </div>
      <p class="hint">
        Energy consumed by each load profile in the selected forecast range. Learned base load
        and inverter idle power are not included.
      </p>
      <p v-if="profileTotals.length === 0" class="muted">
        No load profile decisions in the selected range.
      </p>
      <table v-else>
        <thead>
          <tr>
            <th>Profile</th>
            <th>Energy consumed</th>
            <th>Average power</th>
            <th>Running time</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="total in profileTotals" :key="total.id">
            <td>
              <span class="color-dot" :style="{ background: total.color }"></span>
              {{ total.name }}
            </td>
            <td>{{ fmtEnergy(total.energyWh) }}</td>
            <td>{{ fmtWatts(total.averageW) }}</td>
            <td>{{ total.runningHours.toFixed(1) }} h</td>
          </tr>
        </tbody>
        <tfoot>
          <tr>
            <th>All profiles</th>
            <th>{{ fmtEnergy(totalProfileEnergyWh) }}</th>
            <th>{{ fmtWatts(rangeHours > 0 ? totalProfileEnergyWh / rangeHours : 0) }}</th>
            <th></th>
          </tr>
        </tfoot>
      </table>
    </section>

    <section class="card">
      <h2>Schedule</h2>
      <p v-if="steps.length === 0" class="muted">No forecast steps.</p>
      <p v-else-if="visibleSteps.length === 0" class="muted">
        No forecast steps in the selected range.
      </p>
      <div v-else class="schedule">
        <div class="schedule-grid" :style="{ gridTemplateColumns: scheduleColumns }">
          <div class="schedule-cell name head">Profile</div>
          <div
            v-for="(step, index) in visibleSteps"
            :key="`h${index}`"
            class="schedule-cell head"
            :title="fmtTime(step.time, tz)"
          >
            {{ headerLabel(index) }}
          </div>
          <template v-for="profile in profileRows" :key="profile.id">
            <div class="schedule-cell name" :title="profile.name">{{ profile.name }}</div>
            <div
              v-for="(step, index) in visibleSteps"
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
        <span style="color: #dfe4ea">no demand / limit / not in scenario</span>
        <span style="color: #8a4fd3">expression error</span>
      </div>
    </section>

    <section v-if="forecast?.scenarios?.length" class="card">
      <div class="row between">
        <h2>Active scenarios</h2>
        <router-link :to="`/plants/${plantId}/scenarios`" class="small">Manage scenarios</router-link>
      </div>
      <table>
        <thead>
          <tr>
            <th>Scenario</th>
            <th>Load</th>
            <th>Starts</th>
            <th>Status</th>
            <th>Energy</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(entry, index) in forecast.scenarios" :key="index">
            <td>{{ scenarioName(entry.scenario_id) }}</td>
            <td>{{ entry.name }}</td>
            <td>{{ fmtTime(entry.start_time, tz) }}</td>
            <td>
              <template v-if="entry.kind === 'fixed'">
                until {{ fmtTime(entry.end_time, tz) }}
              </template>
              <template v-else-if="entry.completed">
                finishes {{ fmtTime(entry.end_time, tz) }}
              </template>
              <template v-else>not finished within the forecast</template>
            </td>
            <td>
              {{ fmtEnergy(entry.delivered_wh) }} of {{ fmtEnergy(entry.energy_wh) }}
            </td>
          </tr>
        </tbody>
      </table>
    </section>

    <div class="grid cols-2">
      <section class="card">
        <h2>Events in range</h2>
        <p v-if="sortedEvents.length === 0" class="muted">No forecast events in this range.</p>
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
          Colours: learned, daily budget, profile, or default. Profiles without a load
          controller are counted in base load history.
        </p>
        <p
          v-if="plant?.base_load?.daily_kwh && baseLoad?.source?.some((s) => s === 'daily')"
          class="small muted"
        >
          Daily budget: {{ plant.base_load.daily_kwh }} kWh, distributed
          {{
            plant.base_load.distribution === "even"
              ? "evenly across all 24 hours"
              : "using the historic hourly pattern"
          }}.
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
.forecast-range {
  margin-bottom: 0.8rem;
  gap: 0.45rem;
}
.color-dot {
  display: inline-block;
  width: 10px;
  height: 10px;
  border-radius: 2px;
  margin-right: 0.4rem;
}
tfoot th {
  border-top: 1px solid var(--border);
  border-bottom: 0;
  color: var(--text);
}
</style>
