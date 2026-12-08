<script setup lang="ts">
import { ref } from "vue";
import { useRouter } from "vue-router";
import { api, ApiError } from "../api";
import { setAuthenticated } from "../composables/session";

const router = useRouter();
const password = ref("");
const confirm = ref("");
const errors = ref<Record<string, string>>({});
const message = ref("");
const busy = ref(false);

async function submit() {
  errors.value = {};
  message.value = "";
  if (password.value !== confirm.value) {
    errors.value = { confirm: "Passwords do not match" };
    return;
  }
  busy.value = true;
  try {
    await api.post("/api/setup", { password: password.value });
    setAuthenticated(true);
    await router.push("/");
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
</script>

<template>
  <div class="login-wrap">
    <div class="card login-card">
      <h1>Welcome to Solar View</h1>
      <p class="muted">Set the password for your single user account.</p>
      <form @submit.prevent="submit">
        <div class="field">
          <label for="password">Password</label>
          <input id="password" v-model="password" type="password" autocomplete="new-password" autofocus />
          <span class="help">At least 10 characters.</span>
          <span v-if="errors.password" class="error">{{ errors.password }}</span>
        </div>
        <div class="field">
          <label for="confirm">Confirm password</label>
          <input id="confirm" v-model="confirm" type="password" autocomplete="new-password" />
          <span v-if="errors.confirm" class="error">{{ errors.confirm }}</span>
        </div>
        <p v-if="message" class="error">{{ message }}</p>
        <button class="primary" type="submit" :disabled="busy">Set password</button>
      </form>
    </div>
  </div>
</template>
