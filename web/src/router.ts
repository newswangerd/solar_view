import { createRouter, createWebHistory } from "vue-router";
import { refreshSession, session } from "./composables/session";

import SetupView from "./views/SetupView.vue";
import LoginView from "./views/LoginView.vue";
import PlantsView from "./views/PlantsView.vue";
import PlantFormView from "./views/PlantFormView.vue";
import DashboardView from "./views/DashboardView.vue";
import ProfilesView from "./views/ProfilesView.vue";
import ProfileFormView from "./views/ProfileFormView.vue";
import ScenariosView from "./views/ScenariosView.vue";
import ScenarioFormView from "./views/ScenarioFormView.vue";
import HistoryView from "./views/HistoryView.vue";
import AccuracyView from "./views/AccuracyView.vue";
import PlantAlertsView from "./views/PlantAlertsView.vue";
import PluginsView from "./views/PluginsView.vue";
import InstancesView from "./views/InstancesView.vue";
import InstanceFormView from "./views/InstanceFormView.vue";
import AlertsView from "./views/AlertsView.vue";
import SettingsView from "./views/SettingsView.vue";

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/setup", component: SetupView },
    { path: "/login", component: LoginView },
    { path: "/", component: PlantsView },
    { path: "/plants/new", component: PlantFormView },
    { path: "/plants/:id/edit", component: PlantFormView },
    { path: "/plants/:id", component: DashboardView },
    { path: "/plants/:id/profiles", component: ProfilesView },
    { path: "/plants/:id/profiles/new", component: ProfileFormView },
    { path: "/plants/:id/history", component: HistoryView },
    { path: "/plants/:id/accuracy", component: AccuracyView },
    { path: "/plants/:id/alerts", component: PlantAlertsView },
    { path: "/profiles/:pid/edit", component: ProfileFormView },
    { path: "/plants/:id/scenarios", component: ScenariosView },
    { path: "/plants/:id/scenarios/new", component: ScenarioFormView },
    { path: "/scenarios/:sid/edit", component: ScenarioFormView },
    { path: "/plugins", component: PluginsView },
    { path: "/plugins/instances", component: InstancesView },
    { path: "/plugins/instances/new", component: InstanceFormView },
    { path: "/plugins/instances/:id", component: InstanceFormView },
    { path: "/alerts", component: AlertsView },
    { path: "/settings", component: SettingsView },
    { path: "/:pathMatch(.*)*", redirect: "/" },
  ],
});

router.beforeEach(async (to) => {
  if (!session.loaded) {
    await refreshSession();
  }
  const publicPage = to.path === "/login" || to.path === "/setup";
  if (session.setupRequired && to.path !== "/setup") {
    return "/setup";
  }
  if (!session.setupRequired && to.path === "/setup") {
    return session.authenticated ? "/" : "/login";
  }
  if (!session.authenticated && !publicPage) {
    return { path: "/login", query: { next: to.fullPath } };
  }
  if (session.authenticated && publicPage) {
    return "/";
  }
  return true;
});

export default router;
