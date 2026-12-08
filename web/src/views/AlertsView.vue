<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { api } from "../api";
import type { Alert, AlertDetail, PowerPlant } from "../types";
import { fmtTime } from "../format";

const alerts = ref<Alert[]>([]);
const plants = ref<PowerPlant[]>([]);
const message = ref("");
const loading = ref(true);
const detail = ref<AlertDetail | null>(null);
const detailError = ref("");

async function load() {
  loading.value = true;
  try {
    const [al, pl] = await Promise.all([
      api.get<Alert[]>("/api/alerts?state=all&limit=200"),
      api.get<PowerPlant[]>("/api/power-plants"),
    ]);
    alerts.value = al;
    plants.value = pl;
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

const active = computed(() => alerts.value.filter((a) => a.state === "active"));
const resolved = computed(() => alerts.value.filter((a) => a.state === "resolved"));

function plantName(id: string): string {
  if (!id) return "Plugin";
  return plants.value.find((p) => p.id === id)?.name ?? id;
}

function tzFor(id: string): string {
  return plants.value.find((p) => p.id === id)?.time_zone ?? "UTC";
}

function timeFor(a: Alert): string {
  return fmtTime(a.event_time ?? a.last_seen_at, tzFor(a.power_plant_id));
}

async function openAlert(alert: Alert) {
  detailError.value = "";
  try {
    detail.value = await api.get<AlertDetail>(`/api/alerts/${alert.id}`);
  } catch (err) {
    detailError.value = String(err);
  }
}
</script>

<template>
  <div class="row between">
    <h1>Alerts</h1>
    <span class="muted small">{{ active.length }} active · {{ resolved.length }} resolved</span>
  </div>
  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <template v-else>
    <section class="card">
      <h2>Active</h2>
      <p v-if="active.length === 0" class="muted">No active alerts.</p>
      <table v-else>
        <thead><tr><th>Severity</th><th>Plant</th><th>Alert</th><th>Message</th><th>When</th></tr></thead>
        <tbody>
          <tr v-for="a in active" :key="a.id" class="alert-row" @click="openAlert(a)">
            <td><span :class="['badge', a.severity]">{{ a.severity }}</span></td>
            <td>{{ plantName(a.power_plant_id) }}</td>
            <td>{{ a.title }}</td>
            <td class="small">{{ a.message }}</td>
            <td class="small">{{ timeFor(a) }}</td>
          </tr>
        </tbody>
      </table>
    </section>

    <section class="card">
      <h2>Resolved</h2>
      <p v-if="resolved.length === 0" class="muted">No resolved alerts.</p>
      <table v-else>
        <thead><tr><th>Severity</th><th>Plant</th><th>Alert</th><th>Resolved</th></tr></thead>
        <tbody>
          <tr v-for="a in resolved" :key="a.id" class="alert-row" @click="openAlert(a)">
            <td><span :class="['badge', a.severity]">{{ a.severity }}</span></td>
            <td>{{ plantName(a.power_plant_id) }}</td>
            <td>
              {{ a.title }}
              <span v-if="a.expired" class="badge">expired</span>
            </td>
            <td class="small">{{ fmtTime(a.resolved_at, tzFor(a.power_plant_id)) }}</td>
          </tr>
        </tbody>
      </table>
    </section>
  </template>

  <div v-if="detail" class="modal-backdrop" @click.self="detail = null">
    <div class="modal">
      <div class="row between">
        <h2>{{ detail.title }}</h2>
        <button class="ghost" @click="detail = null">Close</button>
      </div>
      <p>{{ detail.message }}</p>
      <p class="small muted">
        {{ plantName(detail.power_plant_id) }} · {{ detail.type }} · {{ detail.severity }} ·
        {{ detail.state }}
        <span v-if="detail.event_time"> · event {{ fmtTime(detail.event_time, tzFor(detail.power_plant_id)) }}</span>
      </p>
      <h3>Deliveries</h3>
      <p v-if="detail.deliveries.length === 0" class="muted">No deliveries.</p>
      <table v-else>
        <thead><tr><th>Instance</th><th>State</th><th>Status</th><th>Attempts</th><th>Sent</th></tr></thead>
        <tbody>
          <tr v-for="(d, index) in detail.deliveries" :key="index">
            <td>{{ d.instance_name || d.plugin_instance_id }}</td>
            <td>{{ d.state }}</td>
            <td>
              <span :class="['badge', d.status === 'failed' ? 'critical' : d.status === 'sent' ? 'ok' : '']">
                {{ d.status }}
              </span>
              <div v-if="d.last_error" class="small error">{{ d.last_error }}</div>
            </td>
            <td>{{ d.attempts }}</td>
            <td class="small">{{ fmtTime(d.sent_at, tzFor(detail.power_plant_id)) }}</td>
          </tr>
        </tbody>
      </table>
      <p v-if="detailError" class="error">{{ detailError }}</p>
    </div>
  </div>
</template>
