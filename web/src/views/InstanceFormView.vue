<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, ApiError } from "../api";
import type { PluginDescription, PluginInstance, PluginType } from "../types";
import SchemaForm from "../components/SchemaForm.vue";

const route = useRoute();
const router = useRouter();
const editing = computed(() => Boolean(route.params.id));

const plugins = ref<PluginDescription[]>([]);
const fields = ref<Record<string, string>>({});
const message = ref("");
const loading = ref(true);
const saving = ref(false);

const form = reactive({
  plugin_name: "",
  name: "",
  type: "" as PluginType | "",
  config: {} as Record<string, any>,
  enabled: true,
});

const selectedPlugin = computed(() => plugins.value.find((p) => p.name === form.plugin_name));
const schema = computed<Record<string, any> | null>(() => {
  const s = selectedPlugin.value?.config_schema;
  return s && typeof s === "object" ? (s as Record<string, any>) : null;
});

async function load() {
  loading.value = true;
  try {
    plugins.value = await api.get<PluginDescription[]>("/api/plugins");
    if (editing.value) {
      const inst = await api.get<PluginInstance>(`/api/plugin-instances/${route.params.id}`);
      form.plugin_name = inst.plugin_name;
      form.name = inst.name;
      form.type = inst.type;
      form.config = inst.config ?? {};
      form.enabled = inst.enabled;
    }
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

function pickPlugin() {
  const p = selectedPlugin.value;
  if (p && !form.name) form.name = p.title;
  form.config = {};
  fields.value = {};
}

async function save() {
  saving.value = true;
  message.value = "";
  fields.value = {};
  try {
    if (editing.value) {
      await api.put(`/api/plugin-instances/${route.params.id}`, {
        name: form.name,
        config: form.config,
        enabled: form.enabled,
      });
    } else {
      await api.post("/api/plugin-instances", {
        plugin_name: form.plugin_name,
        name: form.name,
        config: form.config,
        enabled: form.enabled,
      });
    }
    await router.push("/plugins/instances");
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
</script>

<template>
  <div class="row between">
    <div class="row">
      <router-link to="/plugins/instances">← Plugin instances</router-link>
      <h1 style="margin: 0">{{ editing ? "Edit plugin instance" : "New plugin instance" }}</h1>
    </div>
  </div>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <form v-else class="card" @submit.prevent="save">
    <div class="grid cols-2">
      <div class="field">
        <label>Plugin</label>
        <select v-if="!editing" v-model="form.plugin_name" @change="pickPlugin">
          <option value="">Choose a plugin…</option>
          <option v-for="p in plugins" :key="p.name" :value="p.name" :disabled="Boolean(p.load_error)">
            {{ p.title }} ({{ p.type }})
          </option>
        </select>
        <div v-else>
          <strong>{{ selectedPlugin?.title ?? form.plugin_name }}</strong>
          <div class="small muted">{{ form.type }}</div>
        </div>
        <span v-if="fields.plugin_name" class="error">{{ fields.plugin_name }}</span>
        <span v-if="selectedPlugin?.load_error" class="error">{{ selectedPlugin.load_error }}</span>
      </div>
      <div class="field">
        <label>Name</label>
        <input v-model="form.name" required />
        <span v-if="fields.name" class="error">{{ fields.name }}</span>
      </div>
    </div>

    <div class="field">
      <label class="row small"><input v-model="form.enabled" type="checkbox" /> Enabled</label>
    </div>

    <template v-if="form.plugin_name">
      <h2>Configuration</h2>
      <SchemaForm v-if="schema" :schema="schema" :model-value="form.config" :errors="fields" />
      <p v-else class="muted">This plugin has no configuration.</p>
    </template>

    <button class="primary" type="submit" :disabled="saving">
      {{ saving ? "Saving…" : editing ? "Save instance" : "Create instance" }}
    </button>
  </form>
</template>
