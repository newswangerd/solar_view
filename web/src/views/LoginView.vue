<script setup lang="ts">
import { ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, ApiError } from "../api";
import { setAuthenticated } from "../composables/session";

const router = useRouter();
const route = useRoute();
const password = ref("");
const message = ref("");
const busy = ref(false);

async function submit() {
  message.value = "";
  busy.value = true;
  try {
    await api.post("/api/login", { password: password.value });
    setAuthenticated(true);
    const next = typeof route.query.next === "string" ? route.query.next : "/";
    await router.push(next.startsWith("/") ? next : "/");
  } catch (err) {
    if (err instanceof ApiError) {
      message.value =
        err.status === 429 ? "Too many attempts. Wait a minute and try again." : err.message;
    } else {
      message.value = String(err);
    }
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div class="login-wrap">
    <div class="card login-card">
      <h1>Log in</h1>
      <form @submit.prevent="submit">
        <div class="field">
          <label for="password">Password</label>
          <input id="password" v-model="password" type="password" autocomplete="current-password" autofocus />
        </div>
        <p v-if="message" class="error">{{ message }}</p>
        <button class="primary" type="submit" :disabled="busy">Log in</button>
      </form>
    </div>
  </div>
</template>
