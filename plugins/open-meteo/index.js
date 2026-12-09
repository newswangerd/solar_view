// Open-Meteo weather plugin. See docs/spec/03-plugins.md § open-meteo.
// Open-Meteo hourly radiation values are averages over the PRECEDING hour.
module.exports = {
  manifest: {
    name: "open-meteo",
    version: "1.0.1",
    type: "weather",
    title: "Open-Meteo",
    description: "Free weather forecasts from open-meteo.com (no API key needed).",
    config_schema: {
      type: "object",
      properties: {
        model: { type: "string", title: "Weather model", default: "best_match" },
        api_url: { type: "string", title: "API URL", format: "uri", default: "https://api.open-meteo.com/v1/forecast" }
      },
      additionalProperties: false
    }
  },

  fetch(config, args) {
    const apiUrl = config.api_url || "https://api.open-meteo.com/v1/forecast";
    const model = config.model || "best_match";
    const now = Date.now();
    const from = Date.parse(args.from);
    const to = Date.parse(args.to);
    const dayMs = 24 * 3600 * 1000;
    const forecastDays = Math.min(16, Math.max(1, Math.ceil((to - now) / dayMs) + 1));
    // Open-Meteo can return up to 92 days of past weather. Ask for enough to
    // cover history backfills (the app imports up to a week for a new plant).
    const pastDays = Math.min(92, Math.max(2, Math.ceil((now - from) / dayMs) + 1));

    const params = {
      latitude: args.latitude,
      longitude: args.longitude,
      hourly: "temperature_2m,wind_speed_10m,shortwave_radiation,direct_normal_irradiance," +
        "diffuse_radiation,snow_depth,snowfall,cloud_cover,precipitation",
      wind_speed_unit: "ms",
      timezone: "GMT",
      timeformat: "unixtime",
      past_days: pastDays,
      forecast_days: forecastDays,
      models: model
    };
    const query = Object.keys(params)
      .map(k => encodeURIComponent(k) + "=" + encodeURIComponent(String(params[k])))
      .join("&");

    const res = http.fetch({ url: apiUrl + "?" + query });
    if (res.status < 200 || res.status >= 300) {
      throw new Error("open-meteo returned HTTP " + res.status + ": " + res.body.slice(0, 200));
    }
    const h = JSON.parse(res.body).hourly;
    const issuedAt = new Date(Math.floor(now / 3600000) * 3600000).toISOString();
    const out = [];

    for (let i = 0; i < h.time.length; i++) {
      const endMs = h.time[i] * 1000;
      const startMs = endMs - 3600 * 1000;
      if (endMs <= from || startMs >= to) continue;

      const ghi = h.shortwave_radiation[i];
      const temperature = h.temperature_2m[i];
      const wind = h.wind_speed_10m[i];
      const snowDepthM = h.snow_depth[i];
      if (ghi == null || temperature == null || wind == null || snowDepthM == null) continue;

      out.push({
        period_start: new Date(startMs).toISOString(),
        period_end: new Date(endMs).toISOString(),
        kind: endMs <= now ? "observation" : "forecast",
        issued_at: issuedAt,
        ghi: ghi,
        dni: h.direct_normal_irradiance[i],
        dhi: h.diffuse_radiation[i],
        temperature: temperature,
        wind_speed: wind,
        snow_depth: snowDepthM * 100,
        snowfall: h.snowfall[i],
        cloud_cover: h.cloud_cover[i],
        precipitation: h.precipitation[i]
      });
    }
    return out;
  }
};
