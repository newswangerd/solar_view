// Demo inverter: deterministic fake data for development without hardware.
// See docs/spec/03-plugins.md § demo-inverter.
module.exports = {
  manifest: {
    name: "demo-inverter",
    version: "1.0.0",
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
    const pvPeak = config.pv_peak_w != null ? config.pv_peak_w : 3000;
    const baseLoad = config.base_load_w != null ? config.base_load_w : 300;

    const t = new Date(Math.floor(Date.parse(args.to) / 60000) * 60000);
    const h = t.getUTCHours() + t.getUTCMinutes() / 60;

    const pv = Math.max(0, pvPeak * Math.sin(Math.PI * (h - 13 + 6) / 12));
    const load = baseLoad + (h >= 17 && h < 22 ? 200 : 0);
    const soc = 50 + 40 * Math.sin(Math.PI * (h - 10) / 12);

    return [{
      timestamp: t.toISOString(),
      state_of_charge: soc,
      pv_power: pv,
      load_power: load,
      battery_power: load - pv
    }];
  }
};
