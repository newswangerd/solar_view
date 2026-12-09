<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, ApiError } from "../api";
import type {
  BuiltinProfile,
  LoadProfile,
  LoadProfileWithControl,
  PluginInstance,
  PowerPlant,
  ProfileTemplate,
} from "../types";
import SchemaForm from "../components/SchemaForm.vue";
import { profileDraft } from "../composables/profileDraft";
import { fmtEnergy, fmtTime } from "../format";

const route = useRoute();
const router = useRouter();
const plantId = computed(() => String(route.params.id));
const plant = ref<PowerPlant | null>(null);
const profiles = ref<LoadProfileWithControl[]>([]);
const tz = computed(() => plant.value?.time_zone ?? "UTC");
const templates = ref<ProfileTemplate[]>([]);
const builtins = ref<BuiltinProfile[]>([]);
const controllers = ref<PluginInstance[]>([]);
const message = ref("");
const loading = ref(true);

const showTemplates = ref(false);
const selectedTemplate = ref<ProfileTemplate | null>(null);
const templateConfig = reactive<Record<string, any>>({});
const templateError = ref("");
const instantiating = ref(false);

const showBuiltins = ref(false);
const selectedBuiltin = ref<BuiltinProfile | null>(null);
const builtinName = ref("");
const builtinConfig = reactive<Record<string, any>>({});
const builtinError = ref("");
const creatingBuiltin = ref(false);

const mandatory = computed(() =>
  profiles.value.filter((p) => {
    const def = builtins.value.find((b) => b.name === p.builtin);
    return def?.mandatory;
  }),
);
const ordered = computed(() =>
  profiles.value.filter((p) => {
    const def = builtins.value.find((b) => b.name === p.builtin);
    return !def?.mandatory;
  }),
);

async function load() {
  loading.value = true;
  try {
    const [p, pr, tpl, bi, ctrl] = await Promise.all([
      api.get<PowerPlant>(`/api/power-plants/${plantId.value}`),
      api.get<LoadProfileWithControl[]>(`/api/power-plants/${plantId.value}/load-profiles`),
      api.get<ProfileTemplate[]>("/api/load-profile-templates"),
      api.get<BuiltinProfile[]>("/api/builtin-profiles"),
      api.get<PluginInstance[]>("/api/plugin-instances?type=load_controller"),
    ]);
    plant.value = p;
    profiles.value = pr;
    templates.value = tpl;
    builtins.value = bi;
    controllers.value = ctrl;
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
}

onMounted(load);

async function toggleEnabled(p: LoadProfileWithControl) {
  message.value = "";
  try {
    const { control, ...body } = p;
    await api.put(`/api/load-profiles/${p.id}`, { ...body, enabled: !p.enabled });
    await load();
  } catch (err) {
    message.value = err instanceof ApiError ? err.message : String(err);
  }
}

async function move(index: number, delta: number) {
  const list = [...ordered.value];
  const target = index + delta;
  if (target < 0 || target >= list.length) return;
  const [item] = list.splice(index, 1);
  list.splice(target, 0, item);
  const allIds = [...list.map((p) => p.id), ...mandatory.value.map((p) => p.id)];
  message.value = "";
  try {
    await api.put(`/api/power-plants/${plantId.value}/load-profiles/order`, { ids: allIds });
    await load();
  } catch (err) {
    message.value = err instanceof ApiError ? err.message : String(err);
  }
}

async function remove(p: LoadProfileWithControl) {
  if (!confirm(`Delete load profile "${p.name}"?`)) return;
  message.value = "";
  try {
    await api.del(`/api/load-profiles/${p.id}`);
    await load();
  } catch (err) {
    message.value = err instanceof ApiError ? err.message : String(err);
  }
}

async function resume(p: LoadProfileWithControl) {
  message.value = "";
  try {
    await api.post(`/api/load-profiles/${p.id}/resume`);
    await load();
  } catch (err) {
    message.value = err instanceof ApiError ? err.message : String(err);
  }
}

function openTemplates() {
  showTemplates.value = true;
  selectedTemplate.value = null;
  templateError.value = "";
  for (const key of Object.keys(templateConfig)) delete templateConfig[key];
}

function chooseTemplate(t: ProfileTemplate) {
  selectedTemplate.value = t;
  templateError.value = "";
  for (const key of Object.keys(templateConfig)) delete templateConfig[key];
}

async function useTemplate() {
  if (!selectedTemplate.value) return;
  instantiating.value = true;
  templateError.value = "";
  try {
    const draft = await api.post<LoadProfileWithControl>(
      `/api/load-profile-templates/${selectedTemplate.value.name}/instantiate`,
      { config: templateConfig },
    );
    profileDraft.value = draft;
    showTemplates.value = false;
    await router.push(`/plants/${plantId.value}/profiles/new`);
  } catch (err) {
    templateError.value = err instanceof ApiError ? err.message : String(err);
  } finally {
    instantiating.value = false;
  }
}

function openBuiltins() {
  showBuiltins.value = true;
  selectedBuiltin.value = null;
  builtinName.value = "";
  builtinError.value = "";
  for (const key of Object.keys(builtinConfig)) delete builtinConfig[key];
}

function chooseBuiltin(def: BuiltinProfile) {
  selectedBuiltin.value = def;
  builtinName.value = def.title;
  builtinError.value = "";
  for (const key of Object.keys(builtinConfig)) delete builtinConfig[key];
}

async function createBuiltin() {
  if (!selectedBuiltin.value) return;
  creatingBuiltin.value = true;
  builtinError.value = "";
  try {
    const body = {
      name: builtinName.value,
      enabled: true,
      builtin: selectedBuiltin.value.name,
      config: builtinConfig,
    };
    await api.post(`/api/power-plants/${plantId.value}/load-profiles`, body);
    showBuiltins.value = false;
    await load();
  } catch (err) {
    builtinError.value =
      err instanceof ApiError
        ? `${err.message}${Object.values(err.fields).length ? `: ${Object.values(err.fields).join(", ")}` : ""}`
        : String(err);
  } finally {
    creatingBuiltin.value = false;
  }
}

function builtinTitle(p: LoadProfileWithControl): string {
  return builtins.value.find((b) => b.name === p.builtin)?.title ?? p.builtin;
}

function scenarioLine(p: LoadProfileWithControl): string {
  const s = p.scenario;
  if (!s) return "";
  let text = `Runs from ${fmtTime(s.start_at, tz.value)}`;
  if (s.end_at) text += ` until ${fmtTime(s.end_at, tz.value)}`;
  if (s.energy_wh !== null) text += ` · until ${fmtEnergy(s.energy_wh)} used`;
  return text;
}

function copyAsScenario(p: LoadProfileWithControl) {
  const draft = JSON.parse(JSON.stringify(p)) as LoadProfile & { control?: unknown };
  delete draft.control;
  draft.id = "";
  draft.priority = 0;
  draft.name = `${p.name} (scenario)`;
  draft.enabled = true;
  draft.scenario = {
    start_at: new Date(Math.floor(Date.now() / 60000) * 60000).toISOString(),
    end_at: null,
    energy_wh: null,
  };
  profileDraft.value = draft;
  router.push(`/plants/${plantId.value}/profiles/new`);
}
</script>

<template>
  <div class="row between">
    <div class="row">
      <router-link :to="`/plants/${plantId}`">← {{ plant?.name ?? "Power plant" }}</router-link>
      <h1 style="margin: 0">Load profiles</h1>
    </div>
    <div class="row">
      <button @click="openTemplates">From template</button>
      <button @click="openBuiltins">Add built-in</button>
      <router-link class="btn" :to="`/plants/${plantId}/profiles/new`">Add profile</router-link>
    </div>
  </div>

  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <template v-else>
    <section class="card">
      <h2>Always on</h2>
      <p v-if="mandatory.length === 0" class="muted">No mandatory built-in profiles.</p>
      <div v-for="p in mandatory" :key="p.id" class="profile-item">
        <div class="grow">
          <strong>{{ p.name }}</strong>
          <span class="badge info" style="margin-left: 0.5rem">{{ builtinTitle(p) }}</span>
          <div class="small muted">
            {{
              builtins.find((b) => b.name === p.builtin)?.kind === "base_load"
                ? "Replaces learned base load"
                : "Always runs"
            }}
          </div>
        </div>
        <span :class="['badge', p.enabled ? 'ok' : '']">{{ p.enabled ? "Enabled" : "Disabled" }}</span>
        <router-link class="btn small" :to="`/profiles/${p.id}/edit`">Edit</router-link>
        <button class="small danger" @click="remove(p)">Delete</button>
      </div>
    </section>

    <section class="card">
      <div class="row between">
        <h2>Prioritised profiles</h2>
        <span class="hint">Highest priority first</span>
      </div>
      <p v-if="ordered.length === 0" class="muted">No load profiles yet.</p>
      <div v-for="(p, index) in ordered" :key="p.id" class="profile-item">
        <div class="row" style="gap: 0.25rem">
          <button class="small" :disabled="index === 0" title="Raise priority" @click="move(index, -1)">↑</button>
          <button
            class="small"
            :disabled="index === ordered.length - 1"
            title="Lower priority"
            @click="move(index, 1)"
          >
            ↓
          </button>
        </div>
        <div class="grow">
          <div>
            <strong>{{ p.name }}</strong>
            <span v-if="p.scenario" class="badge info" style="margin-left: 0.4rem">Scenario</span>
            <span class="badge" style="margin-left: 0.4rem">priority {{ p.priority }}</span>
            <span v-if="p.flexible" class="badge info" style="margin-left: 0.3rem">flexible</span>
            <span v-else class="badge" style="margin-left: 0.3rem">non-flexible</span>
            <span v-if="p.control?.manual_override" class="badge warning" style="margin-left: 0.3rem">
              Manual override
            </span>
            <span v-if="p.control?.last_error" class="badge critical" style="margin-left: 0.3rem">
              controller error
            </span>
          </div>
          <div class="small muted">
            {{ p.hours.length ? p.hours.map((h) => `${h.start}–${h.end}`).join(", ") : "Any time" }}
            · min SOC {{ p.min_state_of_charge_pct }}%
            <span v-if="p.max_energy"> · max {{ p.max_energy.amount_wh }} Wh/day</span>
            <span v-if="p.load_controller_instance_id">
              · controller:
              {{ controllers.find((c) => c.id === p.load_controller_instance_id)?.name ?? "unknown" }}
            </span>
          </div>
          <div v-if="p.scenario" class="small muted">{{ scenarioLine(p) }}</div>
          <div v-if="p.control?.last_error" class="small error">{{ p.control.last_error }}</div>
        </div>
        <label class="row small">
          <input type="checkbox" :checked="p.enabled" @change="toggleEnabled(p)" />
          Enabled
        </label>
        <button v-if="p.control?.manual_override" class="small" @click="resume(p)">Resume automatic control</button>
        <button
          v-if="p.builtin === '' && !p.scenario"
          class="small"
          @click="copyAsScenario(p)"
        >
          Copy as scenario
        </button>
        <router-link class="btn small" :to="`/profiles/${p.id}/edit`">Edit</router-link>
        <button class="small danger" @click="remove(p)">Delete</button>
      </div>
    </section>
  </template>

  <div v-if="showTemplates" class="modal-backdrop" @click.self="showTemplates = false">
    <div class="modal">
      <div class="row between">
        <h2>Create from template</h2>
        <button class="ghost" @click="showTemplates = false">Close</button>
      </div>
      <div v-if="!selectedTemplate" class="template-list">
        <div v-for="t in templates" :key="t.name" class="card" @click="chooseTemplate(t)">
          <h3>{{ t.title }}</h3>
          <p class="small muted">{{ t.description }}</p>
        </div>
      </div>
      <div v-else>
        <button class="ghost small" @click="selectedTemplate = null">← Choose another</button>
        <h3>{{ selectedTemplate.title }}</h3>
        <p class="small muted">{{ selectedTemplate.description }}</p>
        <SchemaForm
          v-if="selectedTemplate.config_schema"
          :schema="selectedTemplate.config_schema as Record<string, any>"
          :model-value="templateConfig"
        />
        <p v-if="templateError" class="error">{{ templateError }}</p>
        <button class="primary" :disabled="instantiating" @click="useTemplate">
          {{ instantiating ? "Creating…" : "Continue to profile form" }}
        </button>
      </div>
    </div>
  </div>

  <div v-if="showBuiltins" class="modal-backdrop" @click.self="showBuiltins = false">
    <div class="modal">
      <div class="row between">
        <h2>Add built-in profile</h2>
        <button class="ghost" @click="showBuiltins = false">Close</button>
      </div>
      <div v-if="!selectedBuiltin" class="template-list">
        <div v-for="b in builtins" :key="b.name" class="card" @click="chooseBuiltin(b)">
          <h3>{{ b.title }}</h3>
          <p class="small muted">{{ b.description }}</p>
          <span class="badge">{{ b.kind }}</span>
        </div>
      </div>
      <div v-else>
        <button class="ghost small" @click="selectedBuiltin = null">← Choose another</button>
        <h3>{{ selectedBuiltin.title }}</h3>
        <p class="small muted">{{ selectedBuiltin.description }}</p>
        <div class="field">
          <label>Profile name</label>
          <input v-model="builtinName" />
        </div>
        <SchemaForm
          v-if="selectedBuiltin.config_schema"
          :schema="selectedBuiltin.config_schema as Record<string, any>"
          :model-value="builtinConfig"
        />
        <p v-if="builtinError" class="error">{{ builtinError }}</p>
        <button class="primary" :disabled="creatingBuiltin" @click="createBuiltin">
          {{ creatingBuiltin ? "Creating…" : "Create" }}
        </button>
      </div>
    </div>
  </div>
</template>
