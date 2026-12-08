// Webhook alert plugin: POSTs the alert as JSON.
// See docs/spec/03-plugins.md § webhook-alert.
module.exports = {
  manifest: {
    name: "webhook-alert",
    version: "1.0.0",
    type: "alert",
    title: "Webhook",
    description: "Sends alerts as JSON to an HTTP endpoint.",
    config_schema: {
      type: "object",
      properties: {
        url: { type: "string", title: "Webhook URL", format: "uri" },
        secret_header_value: {
          type: "string",
          title: "Signature header value",
          description: "Sent as X-SolarView-Signature.",
          "x-secret": true
        }
      },
      required: ["url"],
      additionalProperties: false
    }
  },

  send(config, alert) {
    const headers = {};
    const sig = secrets.get("secret_header_value");
    if (sig) headers["X-SolarView-Signature"] = sig;

    const res = http.fetch({ url: config.url, method: "POST", headers: headers, body: alert });
    if (res.status < 200 || res.status >= 300) {
      throw new Error("webhook returned HTTP " + res.status);
    }
  }
};
