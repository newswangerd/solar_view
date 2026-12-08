<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { useRoute } from "vue-router";
import { api, ApiError } from "../api";
import type { Alert, AlertDetail, AlertRule, PluginInstance, PowerPlant } from "../types";
import { fmtTime } from "../format";

const route = useRoute();
const plantId = String(route.params.id);
const plant = ref<PowerPlant | null>(null);
const alertInstances = ref<PluginInstance[]>([]);
const alerts = ref<Alert[]>([]);
const message = ref("");
const saved = ref(false);
const loading = ref(true);
const detail = ref<AlertDetail | null>(null);
const detailError = ref("");

const alertTypes = [
  { value: "battery_empty", label: "Battery empty" },
  { value: "soc_below_minimum", label: "SOC below minimum" },
  { value: "profile_blocked", label: "Profile blocked" },
  { value: "curtailment", label: "Curtailment" },
  { value: "stale_data", label: "Stale data" },
  { value: "plugin_error", label: "Plugin error" },
];

const tz = computed(() => plant.value?.time_zone ?? "UTC");

async function load() {
  loading.value = true;
  try {
    const [p, inst, al] = await Promise.all([
      api.get<PowerPlant>(`/api/power-plants/${plantId}`),
      api.get<PluginInstance[]>("/api/plugin-instances?type=alert"),
      api.get<Alert[]>(`/api/power-plants/${plantId}/alerts?state=all`),
    ]);
    plant.value = p;
    alertInstances.value = inst;
    alerts.value = al;
    if (!Array.isArray(plant.value.alert_rules)) plant.value.alert_rules = [];
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

function addRule() {
  plant.value?.alert_rules.push({
    id: "",
    types: [],
    min_severity: "warning",
    lead_time_hours: 0,
    plugin_instance_ids: [],
  });
}

function removeRule(index: number) {
  plant.value?.alert_rules.splice(index, 1);
}

function toggleType(rule: AlertRule, type: string) {
  const i = rule.types.indexOf(type);
  if (i >= 0) rule.types.splice(i, 1);
  else rule.types.push(type);
}

function toggleInstance(rule: AlertRule, id: string) {
  const i = rule.plugin_instance_ids.indexOf(id);
  if (i >= 0) rule.plugin_instance_ids.splice(i, 1);
  else rule.plugin_instance_ids.push(id);
}

async function save() {
  if (!plant.value) return;
  message.value = "";
  saved.value = false;
  try {
    const body = JSON.parse(JSON.stringify(plant.value));
    plant.value = await api.put<PowerPlant>(`/api/power-plants/${plantId}`, body);
    saved.value = true;
  } catch (err) {
    message.value =
      err instanceof ApiError
        ? `${err.message}${Object.values(err.fields).length ? `: ${Object.values(err.fields).join(", ")}` : ""}`
        : String(err);
  }
}

async function openAlert(alert: Alert) {
  detailError.value = "";
  try {
    detail.value = await api.get<AlertDetail>(`/api/alerts/${alert.id}`);
  } catch (err) {
    detailError.value = String(err);
  }
}

const activeAlerts = computed(() => alerts.value.filter((a) => a.state === "active"));
const resolvedAlerts = computed(() => alerts.value.filter((a) => a.state === "resolved"));
</script>

<template>
  <div class="row between">
    <div class="row">
      <router-link :to="`/plants/${plantId}`">← {{ plant?.name ?? "Power plant" }}</router-link>
      <h1 style="margin: 0">Alerts</h1>
    </div>
  </div>
  <nav class="nav" style="margin-bottom: 1rem">
    <router-link :to="`/plants/${plantId}`">Dashboard</router-link>
    <router-link :to="`/plants/${plantId}/history`">History</router-link>
    <router-link :to="`/plants/${plantId}/accuracy`">Accuracy</router-link>
    <router-link :to="`/plants/${plantId}/alerts`" class="router-link-active">Alerts</router-link>
  </nav>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="saved" class="badge ok">Alert rules saved</p>
  <p v-if="loading" class="muted">Loading…</p>

  <template v-else>
    <section class="card">
      <div class="row between">
        <h2>Alert rules</h2>
        <button class="small" @click="addRule">Add rule</button>
      </div>
      <p class="hint">
        With no rules, critical and warning alerts are sent to every configured alert plugin
        instance.
      </p>
      <p v-if="(plant?.alert_rules.length ?? 0) === 0" class="muted">No rules; the default rule applies.</p>
      <div v-for="(rule, index) in plant?.alert_rules" :key="index" class="card" style="background: var(--surface-2)">
        <div class="grid cols-3">
          <div class="field">
            <label>Types (empty = all)</label>
            <div class="row small" style="gap: 0.35rem 0.7rem">
              <label v-for="t in alertTypes" :key="t.value" class="row" style="gap: 0.2rem">
                <input
                  type="checkbox"
                  :checked="rule.types.includes(t.value)"
                  @change="toggleType(rule, t.value)"
                />
                {{ t.label }}
              </label>
            </div>
          </div>
          <div class="field">
            <label>Minimum severity</label>
            <select v-model="rule.min_severity">
              <option value="info">info</option>
              <option value="warning">warning</option>
              <option value="critical">critical</option>
            </select>
          </div>
          <div class="field">
            <label>Lead time (hours, 0 = unlimited)</label>
            <input v-model.number="rule.lead_time_hours" type="number" min="0" max="336" step="1" />
          </div>
        </div>
        <div class="field">
          <label>Send to (empty = all alert instances)</label>
          <div class="row small">
            <label v-for="inst in alertInstances" :key="inst.id" class="row" style="gap: 0.2rem">
              <input
                type="checkbox"
                :checked="rule.plugin_instance_ids.includes(inst.id)"
                @change="toggleInstance(rule, inst.id)"
              />
              {{ inst.name }}
            </label>
            <span v-if="alertInstances.length === 0" class="muted">No alert instances configured.</span>
          </div>
        </div>
        <button class="small danger" @click="removeRule(index)">Remove rule</button>
      </div>
      <button class="primary" @click="save">Save alert rules</button>
    </section>

    <section class="card">
      <h2>Active alerts</h2>
      <p v-if="activeAlerts.length === 0" class="muted">No active alerts.</p>
      <table v-else>
        <thead>
          <tr><th>Severity</th><th>Alert</th><th>Message</th><th>Event time</th><th>Last seen</th></tr>
        </thead>
        <tbody>
          <tr v-for="a in activeAlerts" :key="a.id" class="alert-row" @click="openAlert(a)">
            <td><span :class="['badge', a.severity]">{{ a.severity }}</span></td>
            <td>{{ a.title }}</td>
            <td class="small">{{ a.message }}</td>
            <td class="small">{{ fmtTime(a.event_time, tz) }}</td>
            <td class="small">{{ fmtTime(a.last_seen_at, tz) }}</td>
          </tr>
        </tbody>
      </table>
    </section>

    <section class="card">
      <h2>Resolved alerts</h2>
      <p v-if="resolvedAlerts.length === 0" class="muted">No resolved alerts.</p>
      <table v-else>
        <thead>
          <tr><th>Severity</th><th>Alert</th><th>Resolved</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="a in resolvedAlerts" :key="a.id" class="alert-row" @click="openAlert(a)">
            <td><span :class="['badge', a.severity]">{{ a.severity }}</span></td>
            <td>{{ a.title }}</td>
            <td class="small">{{ fmtTime(a.resolved_at, tz) }}</td>
            <td>
              <span v-if="a.expired" class="badge">expired</span>
            </td>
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
        {{ detail.type }} · {{ detail.severity }} · {{ detail.state }}
        <span v-if="detail.event_time"> · event {{ fmtTime(detail.event_time, tz) }}</span>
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
            <td class="small">{{ fmtTime(d.sent_at, tz) }}</td>
          </tr>
        </tbody>
      </table>
      <p v-if="detailError" class="error">{{ detailError }}</p>
    </div>
  </div>
</template>
