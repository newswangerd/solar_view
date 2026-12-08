<script setup lang="ts">
import { ref } from "vue";
import { useRouter } from "vue-router";
import { api, ApiError } from "../api";
import { setAuthenticated } from "../composables/session";

const router = useRouter();
const current = ref("");
const next = ref("");
const confirm = ref("");
const errors = ref<Record<string, string>>({});
const message = ref("");
const success = ref(false);
const busy = ref(false);

async function changePassword() {
  errors.value = {};
  message.value = "";
  success.value = false;
  if (next.value !== confirm.value) {
    errors.value = { confirm: "Passwords do not match" };
    return;
  }
  busy.value = true;
  try {
    await api.put("/api/password", {
      current_password: current.value,
      new_password: next.value,
    });
    success.value = true;
    current.value = "";
    next.value = "";
    confirm.value = "";
  } catch (err) {
    if (err instanceof ApiError) {
      errors.value = err.fields;
      message.value = err.message;
    } else {
      message.value = String(err);
    }
  } finally {
    busy.value = false;
  }
}

async function logout() {
  await api.post("/api/logout");
  setAuthenticated(false);
  await router.push("/login");
}
</script>

<template>
  <div class="grid cols-2">
    <section class="card">
      <h1>Settings</h1>
      <h2>Change password</h2>
      <form @submit.prevent="changePassword">
        <div class="field">
          <label for="current">Current password</label>
          <input id="current" v-model="current" type="password" autocomplete="current-password" />
          <span v-if="errors.current_password" class="error">{{ errors.current_password }}</span>
        </div>
        <div class="field">
          <label for="new">New password</label>
          <input id="new" v-model="next" type="password" autocomplete="new-password" />
          <span v-if="errors.new_password" class="error">{{ errors.new_password }}</span>
        </div>
        <div class="field">
          <label for="confirm">Confirm new password</label>
          <input id="confirm" v-model="confirm" type="password" autocomplete="new-password" />
          <span v-if="errors.confirm" class="error">{{ errors.confirm }}</span>
        </div>
        <p v-if="message" class="error">{{ message }}</p>
        <p v-if="success" class="badge ok">Password changed</p>
        <div class="row" style="margin-top: 0.7rem">
          <button class="primary" type="submit" :disabled="busy">Change password</button>
        </div>
      </form>
    </section>
    <section class="card">
      <h2>Session</h2>
      <p class="muted">Log out of this browser. Other sessions stay logged in.</p>
      <button class="danger" @click="logout">Log out</button>
    </section>
  </div>
</template>
