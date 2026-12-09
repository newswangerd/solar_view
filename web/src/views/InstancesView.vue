<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { api, ApiError } from "../api";
import type {
  PluginDescription,
  PluginInstance,
  PluginTestResult,
  PowerPlant,
} from "../types";

const route = useRoute();
const instances = ref<PluginInstance[]>([]);
const plugins = ref<PluginDescription[]>([]);
const plants = ref<PowerPlant[]>([]);
const message = ref("");
const loading = ref(true);

const testing = ref<PluginInstance | null>(null);
const testPlantId = ref("");
const testResult = ref<PluginTestResult | null>(null);
const testError = ref("");
const testBusy = ref(false);

const groups = computed(() => {
  const order = ["inverter", "weather", "load_controller", "alert"];
  const labels: Record<string, string> = {
    inverter: "Inverters",
    weather: "Weather",
    load_controller: "Load controllers",
    alert: "Alert plugins",
  };
  return order
    .map((type) => ({
      type,
      label: labels[type] ?? type,
      items: instances.value.filter((i) => i.type === type),
    }))
    .filter((g) => g.items.length > 0);
});

async function load() {
  loading.value = true;
  try {
    const [inst, pl, pls] = await Promise.all([
      api.get<PluginInstance[]>("/api/plugin-instances"),
      api.get<PluginDescription[]>("/api/plugins"),
      api.get<PowerPlant[]>("/api/power-plants"),
    ]);
    instances.value = inst;
    plugins.value = pl;
    plants.value = pls;
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(() => {
  if (route.query.oauth === "error") {
    message.value = String(route.query.message ?? "OAuth connection failed");
  }
  void load();
});

function pluginTitle(name: string): string {
  return plugins.value.find((p) => p.name === name)?.title ?? name;
}

async function remove(inst: PluginInstance) {
  if (!confirm(`Delete plugin instance "${inst.name}"?`)) return;
  message.value = "";
  try {
    await api.del(`/api/plugin-instances/${inst.id}`);
    await load();
  } catch (err) {
    message.value =
      err instanceof ApiError
        ? `${err.message}${err.fields.references ? ` (${err.fields.references})` : ""}`
        : String(err);
  }
}

function openTest(inst: PluginInstance) {
  testing.value = inst;
  testResult.value = null;
  testError.value = "";
  testPlantId.value = inst.type === "weather" ? plants.value[0]?.id ?? "" : "";
}

async function runTest() {
  if (!testing.value) return;
  testBusy.value = true;
  testError.value = "";
  testResult.value = null;
  try {
    testResult.value = await api.post<PluginTestResult>(
      `/api/plugin-instances/${testing.value.id}/test`,
      testing.value.type === "weather" ? { power_plant_id: testPlantId.value } : {},
    );
  } catch (err) {
    testError.value = err instanceof ApiError ? err.message : String(err);
  } finally {
    testBusy.value = false;
  }
}

function status(inst: PluginInstance): { text: string; cls: string } {
  if (inst.disabled_reason) return { text: `disabled: ${inst.disabled_reason}`, cls: "critical" };
  if (!inst.enabled) return { text: "disabled by you", cls: "" };
  if (inst.consecutive_failures > 0) return { text: `failing (${inst.consecutive_failures})`, cls: "warning" };
  return { text: "OK", cls: "ok" };
}
</script>

<template>
  <div class="row between">
    <div class="row">
      <router-link to="/plugins">← Plugins</router-link>
      <h1 style="margin: 0">Plugin instances</h1>
    </div>
    <router-link class="btn primary" to="/plugins/instances/new">New instance</router-link>
  </div>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <template v-else>
    <p v-if="instances.length === 0" class="muted">No plugin instances yet.</p>
    <section v-for="group in groups" :key="group.type" class="card">
      <h2>{{ group.label }}</h2>
      <table>
        <thead>
          <tr><th>Name</th><th>Plugin</th><th>Status</th><th>Last error</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="inst in group.items" :key="inst.id">
            <td>{{ inst.name }}</td>
            <td>{{ pluginTitle(inst.plugin_name) }}</td>
            <td><span :class="['badge', status(inst).cls]">{{ status(inst).text }}</span></td>
            <td class="small error">{{ inst.last_error }}</td>
            <td>
              <div class="row">
                <button class="small" @click="openTest(inst)">Test</button>
                <router-link class="btn small" :to="`/plugins/instances/${inst.id}`">Edit</router-link>
                <button class="small danger" @click="remove(inst)">Delete</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </section>
  </template>

  <div v-if="testing" class="modal-backdrop" @click.self="testing = null">
    <div class="modal">
      <div class="row between">
        <h2>Test {{ testing.name }}</h2>
        <button class="ghost" @click="testing = null">Close</button>
      </div>
      <div v-if="testing.type === 'weather'" class="field">
        <label>Power plant (location)</label>
        <select v-model="testPlantId">
          <option v-for="p in plants" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
      </div>
      <div class="row">
        <button class="primary" :disabled="testBusy" @click="runTest">
          {{ testBusy ? "Testing…" : "Run test" }}
        </button>
        <span v-if="testResult" :class="['badge', testResult.ok ? 'ok' : 'critical']">
          {{ testResult.ok ? "OK" : "Failed" }} · {{ testResult.duration_ms }} ms
        </span>
      </div>
      <p v-if="testError" class="error">{{ testError }}</p>
      <p v-if="testResult && !testResult.ok" class="error">{{ testResult.error }}</p>
      <pre v-if="testResult" class="json">{{ JSON.stringify(testResult.result, null, 2) }}</pre>
    </div>
  </div>
</template>
