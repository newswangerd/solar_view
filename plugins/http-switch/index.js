// Generic HTTP switch load controller.
// See docs/spec/03-plugins.md § http-switch.
module.exports = {
  manifest: {
    name: "http-switch",
    version: "1.0.0",
    type: "load_controller",
    title: "HTTP switch",
    description: "Switches a load by calling on/off URLs (smart plugs, relays, home automation).",
    config_schema: {
      type: "object",
      properties: {
        on_url: { type: "string", title: "On URL", format: "uri" },
        off_url: { type: "string", title: "Off URL", format: "uri" },
        method: { type: "string", title: "Method", enum: ["GET", "POST"], default: "POST" },
        state_url: { type: "string", title: "State URL (optional)", format: "uri" },
        state_on_value: { type: "string", title: "State value meaning 'on'", default: "on" },
        auth_header_value: { type: "string", title: "Authorization header", "x-secret": true }
      },
      required: ["on_url", "off_url"],
      additionalProperties: false
    }
  },

  apply(config, args) {
    const res = http.fetch({
      url: args.running ? config.on_url : config.off_url,
      method: config.method || "POST",
      headers: authHeaders()
    });
    if (res.status < 200 || res.status >= 300) {
      throw new Error("switch returned HTTP " + res.status);
    }
  },

  read(config, args) {
    if (!config.state_url) return null;
    const res = http.fetch({ url: config.state_url, headers: authHeaders() });
    if (res.status < 200 || res.status >= 300) {
      throw new Error("state URL returned HTTP " + res.status);
    }
    const onValue = config.state_on_value || "on";
    let state = res.body.trim();
    try {
      const parsed = JSON.parse(res.body);
      if (parsed && typeof parsed === "object" && "state" in parsed) state = String(parsed.state);
    } catch (e) {
      // not JSON; use the raw body
    }
    return { running: state === onValue, power_w: null };
  }
};

function authHeaders() {
  const auth = secrets.get("auth_header_value");
  return auth ? { Authorization: auth } : {};
}
