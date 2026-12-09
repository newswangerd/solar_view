<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, ApiError } from "../api";
import type { OAuthStatus, PluginDescription, PluginInstance, PluginType } from "../types";
import { fmtTime } from "../format";
import SchemaForm from "../components/SchemaForm.vue";

const route = useRoute();
const router = useRouter();
const editing = computed(() => Boolean(route.params.id));

const plugins = ref<PluginDescription[]>([]);
const fields = ref<Record<string, string>>({});
const message = ref("");
const loading = ref(true);
const saving = ref(false);

const oauthStatus = ref<OAuthStatus | null>(null);
const redirectUrl = ref("");
const oauthBusy = ref(false);
const oauthMessage = ref("");
const banner = ref<{ kind: "info" | "danger"; text: string } | null>(null);

const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone;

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
  oauthStatus.value = null;
  oauthMessage.value = "";
  redirectUrl.value = "";
  try {
    plugins.value = await api.get<PluginDescription[]>("/api/plugins");
    if (editing.value) {
      const inst = await api.get<PluginInstance>(`/api/plugin-instances/${route.params.id}`);
      form.plugin_name = inst.plugin_name;
      form.name = inst.name;
      form.type = inst.type;
      form.config = inst.config ?? {};
      form.enabled = inst.enabled;
      if (selectedPlugin.value?.oauth) {
        oauthStatus.value = await api.get<OAuthStatus>(`/api/plugin-instances/${inst.id}/oauth`);
      }
    }
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(async () => {
  await load();
  const oauth = route.query.oauth;
  if (oauth === "connected") {
    banner.value = { kind: "info", text: "Account connected." };
  } else if (oauth === "error") {
    banner.value = {
      kind: "danger",
      text: String(route.query.message ?? "OAuth connection failed"),
    };
  }
  if (oauth) {
    await router.replace({ query: {} });
  }
});

watch(
  () => route.params.id,
  () => {
    void load();
  },
);

function pickPlugin() {
  const p = selectedPlugin.value;
  if (p && !form.name) form.name = p.title;
  form.config = {};
  fields.value = {};
}

async function persist(): Promise<string | null> {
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
      return String(route.params.id);
    }
    const created = await api.post<PluginInstance>("/api/plugin-instances", {
      plugin_name: form.plugin_name,
      name: form.name,
      config: form.config,
      enabled: form.enabled,
    });
    return created.id;
  } catch (err) {
    if (err instanceof ApiError) {
      fields.value = err.fields;
      message.value = err.message;
    } else {
      message.value = String(err);
    }
    return null;
  } finally {
    saving.value = false;
  }
}

async function save() {
  const id = await persist();
  if (!id) return;
  if (!editing.value && selectedPlugin.value?.oauth) {
    await router.push(`/plugins/instances/${id}`);
    return;
  }
  await router.push("/plugins/instances");
}

async function connect() {
  const id = await persist();
  if (!id) return;
  oauthBusy.value = true;
  try {
    const r = await api.post<{ authorize_url: string }>(
      `/api/plugin-instances/${id}/oauth/start`,
    );
    window.location.assign(r.authorize_url);
  } catch (err) {
    if (err instanceof ApiError) {
      fields.value = err.fields;
      message.value = err.message;
    } else {
      message.value = String(err);
    }
  } finally {
    oauthBusy.value = false;
  }
}

async function disconnect() {
  if (!editing.value || !confirm("Disconnect this account?")) return;
  oauthBusy.value = true;
  message.value = "";
  try {
    await api.del(`/api/plugin-instances/${route.params.id}/oauth`);
    oauthStatus.value = await api.get<OAuthStatus>(
      `/api/plugin-instances/${route.params.id}/oauth`,
    );
  } catch (err) {
    message.value = err instanceof ApiError ? err.message : String(err);
  } finally {
    oauthBusy.value = false;
  }
}

async function finishConnecting() {
  if (!editing.value) return;
  oauthBusy.value = true;
  oauthMessage.value = "";
  const rest = { ...fields.value };
  delete rest.redirect_url;
  fields.value = rest;
  try {
    oauthStatus.value = await api.post<OAuthStatus>(
      `/api/plugin-instances/${route.params.id}/oauth/complete`,
      { redirect_url: redirectUrl.value },
    );
    redirectUrl.value = "";
    oauthMessage.value = "Connected.";
  } catch (err) {
    if (err instanceof ApiError && err.fields.redirect_url) {
      fields.value = { ...fields.value, redirect_url: err.fields.redirect_url };
    } else if (err instanceof ApiError) {
      message.value = err.message;
    } else {
      message.value = String(err);
    }
  } finally {
    oauthBusy.value = false;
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

  <p v-if="banner" :class="['banner', banner.kind]">{{ banner.text }}</p>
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

      <template v-if="selectedPlugin?.oauth">
        <h2>Account connection</h2>
        <p v-if="!editing" class="muted">
          Create the instance first, then connect your account here.
        </p>
        <template v-else>
          <div v-if="oauthStatus" class="row">
            <span :class="['badge', oauthStatus.connected ? 'ok' : 'warning']">
              {{ oauthStatus.connected ? "Connected" : "Not connected" }}
            </span>
            <button type="button" class="primary" :disabled="saving || oauthBusy" @click="connect">
              {{ oauthStatus.connected ? "Reconnect" : "Connect" }}
            </button>
            <button
              v-if="oauthStatus.connected"
              type="button"
              class="danger"
              :disabled="oauthBusy"
              @click="disconnect"
            >
              Disconnect
            </button>
          </div>
          <p v-if="oauthStatus?.connected" class="small muted">
            Connected {{ fmtTime(oauthStatus.connected_at, browserZone) }}
            <template v-if="oauthStatus.expires_at">
              · Access token expires {{ fmtTime(oauthStatus.expires_at, browserZone) }}
            </template>
            <template v-if="oauthStatus.scope"> · Scope: {{ oauthStatus.scope }}</template>
          </p>
          <div v-if="oauthStatus" class="field">
            <label>Redirect URI</label>
            <code>{{ oauthStatus.redirect_uri }}</code>
            <span class="small muted">
              {{
                oauthStatus.manual_redirect
                  ? "This plugin uses a fixed redirect address."
                  : "Register this exact address as the redirect (callback) URL in the provider's app settings."
              }}
            </span>
          </div>
          <p v-if="oauthMessage" class="banner info">{{ oauthMessage }}</p>
          <template v-if="oauthStatus?.manual_redirect">
            <div class="field">
              <label>Address you were sent to</label>
              <input v-model="redirectUrl" type="url" />
              <span class="small muted">
                If the provider didn't bring you back to Solar View, paste the full address from
                your browser's address bar here.
              </span>
              <span v-if="fields.redirect_url" class="error">{{ fields.redirect_url }}</span>
            </div>
            <button type="button" :disabled="oauthBusy" @click="finishConnecting">
              Finish connecting
            </button>
          </template>
        </template>
      </template>
    </template>

    <button class="primary" type="submit" :disabled="saving">
      {{ saving ? "Saving…" : editing ? "Save instance" : "Create instance" }}
    </button>
  </form>
</template>
