import { reactive } from "vue";

interface SessionState {
  loaded: boolean;
  authenticated: boolean;
  setupRequired: boolean;
}

export const session = reactive<SessionState>({
  loaded: false,
  authenticated: false,
  setupRequired: true,
});

export async function refreshSession(): Promise<SessionState> {
  try {
    const res = await fetch("/api/session", { credentials: "same-origin" });
    if (res.ok) {
      const data = (await res.json()) as {
        authenticated: boolean;
        setup_required: boolean;
      };
      session.authenticated = data.authenticated;
      session.setupRequired = data.setup_required;
    } else {
      session.authenticated = false;
    }
  } catch {
    session.authenticated = false;
  }
  session.loaded = true;
  return session;
}

export function setAuthenticated(value: boolean) {
  session.authenticated = value;
  if (value) session.setupRequired = false;
  session.loaded = true;
}
