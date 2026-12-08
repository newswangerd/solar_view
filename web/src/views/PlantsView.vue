<script setup lang="ts">
import { onMounted, ref } from "vue";
import { api } from "../api";
import type { PlantSummary, PluginInstance } from "../types";
import { fmtTime, fmtWatts, fmtPct } from "../format";

const plants = ref<PlantSummary[]>([]);
const inverterInstances = ref<PluginInstance[]>([]);
const loading = ref(true);
const error = ref("");

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const [p, inst] = await Promise.all([
      api.get<PlantSummary[]>("/api/power-plants"),
      api.get<PluginInstance[]>("/api/plugin-instances?type=inverter"),
    ]);
    plants.value = p;
    inverterInstances.value = inst;
  } catch (err) {
    error.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);
</script>

<template>
  <div class="row between" style="margin-bottom: 1rem">
    <h1>Power plants</h1>
    <router-link class="btn" to="/plants/new">Add power plant</router-link>
  </div>

  <p v-if="error" class="banner danger">{{ error }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <div v-else-if="plants.length === 0" class="card">
    <h2>No power plants yet</h2>
    <p class="muted">
      A power plant needs an inverter plugin instance before it can collect data.
    </p>
    <p v-if="inverterInstances.length === 0">
      <router-link to="/plugins/instances">Create an inverter plugin instance</router-link>
      first, then add a power plant.
    </p>
    <router-link v-else class="btn" to="/plants/new">Add power plant</router-link>
  </div>

  <div v-else class="grid plants">
    <router-link
      v-for="plant in plants"
      :key="plant.id"
      class="card"
      :to="`/plants/${plant.id}`"
      style="color: inherit"
    >
      <div class="row between">
        <h2 style="margin: 0">{{ plant.name }}</h2>
        <span v-if="plant.forecast_summary?.stale" class="badge warning">stale</span>
        <span v-if="plant.active_alert_count > 0" class="badge critical">
          {{ plant.active_alert_count }} alert{{ plant.active_alert_count === 1 ? "" : "s" }}
        </span>
      </div>
      <div class="tiles" style="margin-top: 0.7rem">
        <div class="tile">
          <div class="label">SOC</div>
          <div class="value">{{ fmtPct(plant.latest_snapshot?.state_of_charge_pct) }}</div>
          <div class="bar">
            <div
              class="bar-fill"
              :style="{ width: `${Math.max(0, Math.min(100, plant.latest_snapshot?.state_of_charge_pct ?? 0))}%` }"
            ></div>
          </div>
        </div>
        <div class="tile">
          <div class="label">PV</div>
          <div class="value">{{ fmtWatts(plant.latest_snapshot?.pv_power_w) }}</div>
        </div>
        <div class="tile">
          <div class="label">Load</div>
          <div class="value">{{ fmtWatts(plant.latest_snapshot?.load_power_w) }}</div>
        </div>
      </div>
      <p v-if="plant.forecast_summary?.next_event" class="small" style="margin-top: 0.7rem">
        <span class="muted">Next event:</span>
        {{ plant.forecast_summary.next_event.message }}
      </p>
      <p v-else class="small muted" style="margin-top: 0.7rem">No upcoming forecast event.</p>
      <p class="small muted">
        Latest snapshot: {{ fmtTime(plant.latest_snapshot?.timestamp, plant.time_zone) }}
      </p>
    </router-link>
  </div>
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
