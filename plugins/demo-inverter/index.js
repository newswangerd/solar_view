// Demo inverter: deterministic fake data for development without hardware.
// See docs/spec/03-plugins.md § demo-inverter.
module.exports = {
  manifest: {
    name: "demo-inverter",
    version: "1.0.1",
    type: "inverter",
    title: "Demo inverter",
    description: "Generates simulated inverter data. Useful for trying out Solar View.",
    config_schema: {
      type: "object",
      properties: {
        pv_peak_w: { type: "number", title: "PV peak (W)", default: 3000, minimum: 0 },
        base_load_w: { type: "number", title: "Base load (W)", default: 300, minimum: 0 },
        battery_capacity_wh: { type: "number", title: "Battery capacity (Wh)", default: 10000, exclusiveMinimum: 0 }
      },
      additionalProperties: false
    }
  },

  fetch(config, args) {
    const from = Date.parse(args.from);
    const to = Date.parse(args.to) || Date.now();
    // Normal polling asks for a short range and gets one live sample. A
    // history backfill asks for a long range; generate a deterministic series
    // so new demo plants also show charts immediately.
    if (isFinite(from) && isFinite(to) && to - from > 3600 * 1000) {
      const step = 15 * 60 * 1000;
      const start = Math.ceil(from / step) * step;
      const out = [];
      for (let at = start; at <= to; at += step) {
        out.push(snapshotAt(config, at));
      }
      const last = out.length ? Date.parse(out[out.length - 1].timestamp) : -Infinity;
      const end = Math.floor(to / 60000) * 60000;
      if (end > last) out.push(snapshotAt(config, end));
      return out;
    }
    return [snapshotAt(config, to)];
  }
};

function snapshotAt(config, ms) {
  const pvPeak = config.pv_peak_w != null ? config.pv_peak_w : 3000;
  const baseLoad = config.base_load_w != null ? config.base_load_w : 300;

  const t = new Date(Math.floor(ms / 60000) * 60000);
  const h = t.getUTCHours() + t.getUTCMinutes() / 60;

  const pv = Math.max(0, pvPeak * Math.sin(Math.PI * (h - 13 + 6) / 12));
  const load = baseLoad + (h >= 17 && h < 22 ? 200 : 0);
  const soc = 50 + 40 * Math.sin(Math.PI * (h - 10) / 12);

  return {
    timestamp: t.toISOString(),
    state_of_charge: soc,
    pv_power: pv,
    load_power: load,
    battery_power: load - pv
  };
}
