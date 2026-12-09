<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { formatInTimeZone } from "date-fns-tz";
import { Line } from "vue-chartjs";
import { api } from "../api";
import type { AccuracyRow, PowerPlant } from "../types";
import { fmtWatts } from "../format";

const route = useRoute();
const plantId = String(route.params.id);
const plant = ref<PowerPlant | null>(null);
const rows = ref<AccuracyRow[]>([]);
const days = ref(14);
const message = ref("");
const loading = ref(false);

const tz = computed(() => plant.value?.time_zone ?? "UTC");

async function load() {
  loading.value = true;
  message.value = "";
  try {
    const [p, data] = await Promise.all([
      api.get<PowerPlant>(`/api/power-plants/${plantId}`),
      api.get<AccuracyRow[]>(`/api/power-plants/${plantId}/accuracy?days=${days.value}`),
    ]);
    plant.value = p;
    rows.value = data;
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

const valid = computed(() => rows.value.filter((r) => !r.curtailed));

const backfilledHours = computed(() => rows.value.filter((r) => r.backfilled).length);

const mae = computed(() => {
  if (valid.value.length === 0) return null;
  return (
    valid.value.reduce((sum, r) => sum + Math.abs(r.actual_w - r.predicted_w), 0) /
    valid.value.length
  );
});

const bias = computed(() => {
  if (valid.value.length === 0) return null;
  const predicted = valid.value.reduce((sum, r) => sum + r.predicted_w, 0);
  if (predicted <= 0) return null;
  const actual = valid.value.reduce((sum, r) => sum + r.actual_w, 0);
  return ((actual - predicted) / predicted) * 100;
});

const maxY = computed(() =>
  Math.max(1000, ...rows.value.map((r) => Math.max(r.predicted_w, r.actual_w))),
);

const chartData = computed<any>(() => ({
  labels: rows.value.map((r) => new Date(r.hour_start)),
  datasets: [
    {
      type: "bar" as const,
      label: "Curtailed hours",
      data: rows.value.map((r) => ({
        x: new Date(r.hour_start),
        y: r.curtailed ? maxY.value : null,
      })),
      backgroundColor: "rgba(207, 58, 46, 0.13)",
      borderWidth: 0,
      barPercentage: 1,
      categoryPercentage: 1,
    },
    {
      label:
        backfilledHours.value > 0
          ? "Predicted PV (forecast / backfilled hindcast)"
          : "Predicted PV (1+ hour ahead)",
      data: rows.value.map((r) => r.predicted_w),
      borderColor: "#e9b949",
      backgroundColor: "transparent",
      pointRadius: 0,
      borderWidth: 2,
      tension: 0.2,
    },
    {
      label: "Actual PV",
      data: rows.value.map((r) => r.actual_w),
      borderColor: "#2a9d8f",
      backgroundColor: "transparent",
      pointRadius: 0,
      borderWidth: 2,
      tension: 0.2,
    },
  ],
}));

const chartOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  interaction: { mode: "index" as const, intersect: false },
  plugins: {
    legend: { labels: { boxWidth: 12 } },
    tooltip: {
      callbacks: {
        title: (items: any[]) =>
          items.length
            ? formatInTimeZone(new Date(items[0].parsed.x), tz.value, "EEE d MMM HH:mm")
            : "",
        label: (item: any) =>
          `${item.dataset.label}: ${item.parsed.y === null ? "—" : fmtWatts(item.parsed.y)}`,
      },
    },
  },
  scales: {
    x: {
      type: "time" as const,
      ticks: {
        maxRotation: 0,
        callback: (value: number | string) =>
          formatInTimeZone(new Date(value), tz.value, "d MMM HH:mm"),
      },
    },
    y: { beginAtZero: true, title: { display: true, text: "Power (W)" } },
  },
}));
</script>

<template>
  <div class="row between">
    <div class="row">
      <router-link :to="`/plants/${plantId}`">← {{ plant?.name ?? "Power plant" }}</router-link>
      <h1 style="margin: 0">Forecast accuracy</h1>
    </div>
    <div class="row">
      <button :class="{ primary: days === 7 }" @click="days = 7; load()">7 d</button>
      <button :class="{ primary: days === 14 }" @click="days = 14; load()">14 d</button>
      <button :class="{ primary: days === 30 }" @click="days = 30; load()">30 d</button>
    </div>
  </div>
  <nav class="nav" style="margin-bottom: 1rem">
    <router-link :to="`/plants/${plantId}`">Dashboard</router-link>
    <router-link :to="`/plants/${plantId}/history`">History</router-link>
    <router-link :to="`/plants/${plantId}/accuracy`" class="router-link-active">Accuracy</router-link>
    <router-link :to="`/plants/${plantId}/alerts`">Alerts</router-link>
  </nav>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <template v-else>
    <section class="card">
      <div class="tiles">
        <div class="tile">
          <div class="label">Mean absolute error</div>
          <div class="value">{{ mae === null ? "—" : fmtWatts(mae) }}</div>
        </div>
        <div class="tile">
          <div class="label">Bias</div>
          <div class="value">{{ bias === null ? "—" : `${bias.toFixed(1)}%` }}</div>
        </div>
        <div class="tile">
          <div class="label">Calibration factor</div>
          <div class="value">{{ plant?.calibration_factor?.toFixed(2) ?? "—" }}</div>
        </div>
        <div class="tile">
          <div class="label">Hours compared</div>
          <div class="value">{{ valid.length }}</div>
        </div>
      </div>
      <p class="small muted" style="margin-top: 0.6rem">
        Error and bias use non-curtailed hours only. Curtailed hours are shaded.
      </p>
      <p v-if="backfilledHours > 0" class="small muted">
        Includes {{ backfilledHours }} backfilled hours. Those compare against a retrospective PV
        estimate from measured weather, not a day-ahead forecast.
      </p>
    </section>

    <section class="card">
      <h2>Predicted vs actual</h2>
      <p v-if="rows.length === 0" class="muted">Not enough prediction history yet.</p>
      <div v-else class="chart-wrap">
        <Line :data="chartData" :options="chartOptions" />
      </div>
    </section>
  </template>
</template>
