<script setup lang="ts">
import { onMounted, ref } from "vue";
import { api } from "../api";
import type { PluginDescription } from "../types";

const plugins = ref<PluginDescription[]>([]);
const message = ref("");
const loading = ref(true);

onMounted(async () => {
  try {
    plugins.value = await api.get<PluginDescription[]>("/api/plugins");
  } catch (err) {
    message.value = String(err);
  } finally {
    loading.value = false;
  }
});
</script>

<template>
  <div class="row between">
    <h1>Plugins</h1>
    <router-link class="btn" to="/plugins/instances">Plugin instances</router-link>
  </div>
  <p class="muted">
    Plugins are loaded from the plugin directory and hot-reload when their files change.
  </p>
  <p v-if="message" class="banner danger">{{ message }}</p>
  <p v-if="loading" class="muted">Loading…</p>

  <section v-else class="card">
    <table>
      <thead>
        <tr>
          <th>Name</th>
          <th>Title</th>
          <th>Type</th>
          <th>Version</th>
          <th>Bundled</th>
          <th>Status</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="p in plugins" :key="p.name">
          <td><code>{{ p.name }}</code></td>
          <td>{{ p.title }}</td>
          <td>{{ p.type }}</td>
          <td>{{ p.version || "—" }}</td>
          <td><span v-if="p.bundled" class="badge">bundled</span></td>
          <td>
            <span v-if="p.load_error" class="badge critical">load error</span>
            <span v-else class="badge ok">loaded</span>
            <div v-if="p.load_error" class="small error">{{ p.load_error }}</div>
            <div v-if="p.last_reload_error" class="small error">
              Last reload failed: {{ p.last_reload_error }}
            </div>
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>
