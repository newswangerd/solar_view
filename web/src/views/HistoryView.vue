<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { formatInTimeZone } from "date-fns-tz";
import { Line } from "vue-chartjs";
import { api, ApiError } from "../api";
import type { PlantHourly, PlantSnapshot, PowerPlant } from "../types";
import { isoLocalInput } from "../format";

const route = useRoute();
const plantId = String(route.params.id);
const plant = ref<PowerPlant | null>(null);
const message = ref("");
const backfillMessage = ref("");
const backfillOK = ref(false);
const backfilling = ref(false);
const loading = ref(false);
const range = ref<"24h" | "7d" | "30d" | "custom">("24h");
const customFrom = ref("");
const customTo = ref("");

interface Point {
  time: string;
  soc: number;
  pv: number;
  load: number;
  battery: number;
}

const points = ref<Point[]>([]);

const tz = computed(() => plant.value?.time_zone ?? "UTC");

async function load() {
  loading.value = true;
  message.value = "";
  try {
    const now = new Date();
    let from: Date;
    let to: Date = now;
    if (range.value === "24h") from = new Date(now.getTime() - 24 * 3600 * 1000);
    else if (range.value === "7d") from = new Date(now.getTime() - 7 * 24 * 3600 * 1000);
    else if (range.value === "30d") from = new Date(now.getTime() - 30 * 24 * 3600 * 1000);
    else {
      from = new Date(customFrom.value);
      to = new Date(customTo.value);
      if (Number.isNaN(from.getTime()) || Number.isNaN(to.getTime())) {
        message.value = "Choose valid custom dates";
        return;
      }
    }
    const query = `from=${encodeURIComponent(from.toISOString())}&to=${encodeURIComponent(to.toISOString())}`;
    const data = await api.get<(PlantSnapshot | PlantHourly)[]>(
      `/api/power-plants/${plantId}/snapshots?${query}`,
    );
    points.value = data.map((row: any) => {
      if ("hour_start" in row) {
        return {
          time: row.hour_start,
          soc: row.soc_avg_pct,
          pv: row.pv_avg_w,
          load: row.load_avg_w,
          battery: row.battery_avg_w,
        };
      }
      return {
        time: row.timestamp,
        soc: row.state_of_charge_pct,
        pv: row.pv_power_w,
        load: row.load_power_w,
        battery: row.battery_power_w,
      };
    });
  } catch (err) {
    message.value = err instanceof ApiError ? err.message : String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(async () => {
  try {
    plant.value = await api.get<PowerPlant>(`/api/power-plants/${plantId}`);
  } catch (err) {
    message.value = String(err);
  }
  await load();
});

function setRange(value: "24h" | "7d" | "30d" | "custom") {
  range.value = value;
  if (value !== "custom") void load();
  else {
    const now = new Date();
    if (!customFrom.value) customFrom.value = isoLocalInput(new Date(now.getTime() - 24 * 3600 * 1000));
    if (!customTo.value) customTo.value = isoLocalInput(now);
  }
}

async function backfillHistory() {
  backfilling.value = true;
  backfillMessage.value = "";
  try {
    const result = await api.post<{ ok: boolean; error: string }>(
      `/api/power-plants/${plantId}/backfill`,
    );
    if (!result.ok) {
      throw new Error(result.error || "History backfill failed");
    }
    backfillOK.value = true;
    backfillMessage.value = "History backfilled from the plant's plugins.";
    await load();
  } catch (err) {
    backfillOK.value = false;
    backfillMessage.value = err instanceof ApiError ? err.message : String(err);
  } finally {
    backfilling.value = false;
  }
}

const timingOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  interaction: { mode: "index" as const, intersect: false },
  plugins: { legend: { labels: { boxWidth: 12 } } },
  scales: {
    x: {
      type: "time" as const,
      ticks: {
        maxRotation: 0,
        callback: (value: number | string) =>
          formatInTimeZone(new Date(value), tz.value, "EEE d HH:mm"),
      },
    },
    y: { beginAtZero: false, title: { display: true, text: "Power (W)" } },
  },
}));

const powerData = computed(() => ({
  labels: points.value.map((p) => new Date(p.time)),
  datasets: [
    {
      label: "PV",
      data: points.value.map((p) => p.pv),
      borderColor: "#e9b949",
      backgroundColor: "rgba(233,185,73,0.15)",
      fill: true,
      pointRadius: 0,
      tension: 0.2,
    },
    {
      label: "Load",
      data: points.value.map((p) => p.load),
      borderColor: "#e76f51",
      backgroundColor: "transparent",
      pointRadius: 0,
      tension: 0.2,
    },
    {
      label: "Battery",
      data: points.value.map((p) => p.battery),
      borderColor: "#2a9d8f",
      backgroundColor: "transparent",
      pointRadius: 0,
      tension: 0.2,
    },
  ],
}));

const socData = computed(() => ({
  labels: points.value.map((p) => new Date(p.time)),
  datasets: [
    {
      label: "State of charge",
      data: points.value.map((p) => p.soc),
      borderColor: "#669bbc",
      backgroundColor: "rgba(102,155,188,0.15)",
      fill: true,
      pointRadius: 0,
      tension: 0.2,
    },
  ],
}));

const socOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  plugins: { legend: { display: false } },
  scales: {
    x: {
      type: "time" as const,
      ticks: {
        maxRotation: 0,
        callback: (value: number | string) =>
          formatInTimeZone(new Date(value), tz.value, "EEE d HH:mm"),
      },
    },
    y: { min: 0, max: 100, title: { display: true, text: "%" } },
  },
}));
</script>

<template>
  <div class="row between">
    <div class="row">
      <router-link :to="`/plants/${plantId}`">← {{ plant?.name ?? "Power plant" }}</router-link>
      <h1 style="margin: 0">History</h1>
    </div>
  </div>
  <nav class="nav" style="margin-bottom: 1rem">
    <router-link :to="`/plants/${plantId}`">Dashboard</router-link>
    <router-link :to="`/plants/${plantId}/history`" class="router-link-active">History</router-link>
    <router-link :to="`/plants/${plantId}/accuracy`">Accuracy</router-link>
    <router-link :to="`/plants/${plantId}/alerts`">Alerts</router-link>
  </nav>

  <section class="card">
    <div class="row">
      <button :class="{ primary: range === '24h' }" @click="setRange('24h')">24 h</button>
      <button :class="{ primary: range === '7d' }" @click="setRange('7d')">7 d</button>
      <button :class="{ primary: range === '30d' }" @click="setRange('30d')">30 d</button>
      <button :class="{ primary: range === 'custom' }" @click="setRange('custom')">Custom</button>
      <template v-if="range === 'custom'">
        <input v-model="customFrom" type="datetime-local" />
        <span>–</span>
        <input v-model="customTo" type="datetime-local" />
        <button class="primary" @click="load">Load</button>
      </template>
      <span class="spacer"></span>
      <button
        :disabled="backfilling"
        title="Load up to 7 days of history from this plant's plugins"
        @click="backfillHistory"
      >
        {{ backfilling ? "Backfilling…" : "Backfill history" }}
      </button>
      <span v-if="loading" class="muted small">Loading…</span>
    </div>
  </section>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="backfillMessage" :class="['banner', backfillOK ? 'info' : 'danger']">
    {{ backfillMessage }}
  </p>
  <p v-if="points.length === 0 && !loading" class="muted">No historical data in this range.</p>

  <template v-else>
    <section class="card">
      <h2>Power</h2>
      <div class="chart-wrap">
        <Line :data="powerData" :options="timingOptions" />
      </div>
    </section>
    <section class="card">
      <h2>State of charge</h2>
      <div class="chart-wrap short">
        <Line :data="socData" :options="socOptions" />
      </div>
    </section>
  </template>
</template>
