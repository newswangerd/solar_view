<script setup lang="ts">
import { computed, onMounted } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api } from "./api";
import { refreshSession, session, setAuthenticated } from "./composables/session";

const route = useRoute();
const router = useRouter();

const publicPage = computed(() => route.path === "/login" || route.path === "/setup");
const showNav = computed(() => session.authenticated && !publicPage.value);

onMounted(() => {
  if (!session.loaded) {
    void refreshSession();
  }
});

async function logout() {
  try {
    await api.post("/api/logout");
  } finally {
    setAuthenticated(false);
    await router.push("/login");
  }
}
</script>

<template>
  <header v-if="showNav" class="topbar">
    <router-link class="brand" to="/">Solar View</router-link>
    <nav class="nav">
      <router-link to="/">Power plants</router-link>
      <router-link to="/plugins">Plugins</router-link>
      <router-link to="/plugins/instances">Plugin instances</router-link>
      <router-link to="/alerts">Alerts</router-link>
      <router-link to="/settings">Settings</router-link>
    </nav>
    <span class="spacer"></span>
    <button class="ghost small" @click="logout">Log out</button>
  </header>
  <main>
    <router-view />
  </main>
</template>
