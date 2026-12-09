// Deye Cloud power plant plugin.
//
// Uses the official Deye Cloud OpenAPI:
//   POST /v1.0/account/token?appId=...
//   POST /v1.0/station/latest  { stationId }
//
// This plugin reports the whole Deye Cloud station (all devices) as one Solar
// View Power Plant Snapshot. See docs/spec/03-plugins.md for the plugin runtime.
module.exports = {
  manifest: {
    name: "deye",
    version: "1.1.1",
    type: "inverter",
    title: "Deye Cloud",
    description: "Whole-station Deye solar and battery telemetry via the official Deye Cloud OpenAPI.",
    config_schema: {
      type: "object",
      properties: {
        region: {
          type: "string",
          title: "Deye Cloud region",
          enum: ["eu", "us", "india"],
          default: "eu",
          description: "EU/EMEA/Asia-Pacific, Americas, or India."
        },
        api_url: {
          type: "string",
          title: "API base URL override (optional)",
          description: "Leave empty to use the selected region. Example: https://eu1-developer.deyecloud.com/v1.0"
        },
        app_id: {
          type: "string",
          minLength: 1,
          title: "Developer App ID",
          description: "From Developer Portal > Cloud Development > Application."
        },
        app_secret: {
          type: "string",
          minLength: 1,
          title: "Developer App Secret",
          "x-secret": true
        },
        email: {
          type: "string",
          minLength: 1,
          title: "Deye Cloud email or username"
        },
        password: {
          type: "string",
          minLength: 1,
          title: "Deye Cloud password",
          "x-secret": true
        },
        company_id: {
          type: "integer",
          title: "Company ID (business accounts only)",
          minimum: 0,
          default: 0
        },
        station_id: {
          type: "integer",
          title: "Station ID (optional)",
          minimum: 0,
          default: 0,
          description: "Leave 0 to auto-detect the only station on the account."
        },
        station_name: {
          type: "string",
          title: "Station name (optional)",
          description: "Used to choose a station when the account has more than one."
        },
        battery_power_invert: {
          type: "boolean",
          title: "Reverse station battery power sign",
          default: false,
          description: "Only needed when Deye's station response reports battery power with the opposite sign."
        }
      },
      required: ["app_id", "app_secret", "email", "password"],
      additionalProperties: false
    }
  },

  fetch: fetchPlantSnapshot,

  test(config, args) {
    const result = collectPlant(config, args);
    return {
      station: result.station,
      snapshot: result.snapshots.length ? result.snapshots[0] : null
    };
  }
};

function fetchPlantSnapshot(config, args) {
  return collectPlant(config, args).snapshots;
}

function collectPlant(config, args) {
  const station = resolveStation(config);
  const range = historyRange(args);
  if (range) {
    const history = stationHistory(config, station, range);
    if (history.length > 0) {
      return { station: station, snapshots: history };
    }
  }
  const latest = authorizedPost(config, "/station/latest", { stationId: station.id });
  return {
    station: station,
    snapshots: [snapshotFromValues(latest, config, collectionTimestamp(latest.lastUpdateTime, args))]
  };
}

function historyRange(args) {
  if (!args || !args.from || !args.to) return null;
  const from = Date.parse(args.from);
  const to = Date.parse(args.to);
  if (isNaN(from) || isNaN(to) || to <= from) return null;
  if (to - from <= 2 * 3600 * 1000) return null;
  return { from: from, to: to };
}

function stationHistory(config, station, range) {
  const json = authorizedPost(config, "/station/history/power", {
    stationId: station.id,
    startTimestamp: Math.floor(range.from / 1000),
    endTimestamp: Math.ceil(range.to / 1000)
  });
  const items = Array.isArray(json.stationDataItems) ? json.stationDataItems : [];
  const out = [];
  for (const item of items) {
    if (!item) continue;
    const value = item.timeStamp || item.dateTime || item.time;
    if (value === undefined || value === null || value === "") continue;
    const timestamp = parseTimestamp(value);
    if (!timestamp) continue;
    const hasValues = ["generationPower", "consumptionPower", "batterySOC", "chargePower", "dischargePower", "batteryPower"]
      .some((key) => toNumber(item[key]) !== null);
    if (!hasValues) continue;
    const at = Date.parse(timestamp);
    if (isNaN(at) || at < range.from - 3600 * 1000 || at > range.to + 3600 * 1000) continue;
    const snap = snapshotFromValues(item, config, timestamp);
    if (snap) out.push(snap);
  }
  out.sort((a, b) => a.timestamp.localeCompare(b.timestamp));
  return out;
}

function snapshotFromValues(values, config, timestamp) {
  return {
    timestamp: timestamp,
    state_of_charge: clamp01(numberOrZero(values.batterySOC), 0, 100),
    pv_power: Math.max(0, numberOrZero(values.generationPower)),
    load_power: Math.max(0, numberOrZero(values.consumptionPower)),
    battery_power: stationBatteryPower(values, config)
  };
}

function stationBatteryPower(latest, config) {
  const charge = toNumber(latest.chargePower);
  const discharge = toNumber(latest.dischargePower);
  if ((charge !== null && charge !== 0) || (discharge !== null && discharge !== 0)) {
    return Math.max(0, discharge || 0) - Math.max(0, charge || 0);
  }
  const raw = toNumber(latest.batteryPower);
  if (raw === null) return 0;
  return config.battery_power_invert === true ? -raw : raw;
}

function numberOrZero(value) {
  const n = toNumber(value);
  return n === null ? 0 : n;
}

function resolveStation(config) {
  const stationID = Number(config.station_id || 0);
  const stationName = String(config.station_name || "").trim();
  const cached = cache.get("station");
  if (cached && typeof cached === "object" && cached.id) {
    if (stationID > 0 && Number(cached.id) === stationID) return cached;
    if (stationID <= 0 && (!stationName || String(cached.name || "").toLowerCase() === stationName.toLowerCase())) {
      return cached;
    }
  }

  if (stationID > 0) {
    const station = { id: stationID, name: stationName };
    cache.set("station", station, 3600);
    return station;
  }

  const stations = listStations(config);
  if (stations.length === 0) {
    throw new Error("Deye account has no stations");
  }
  if (stationName) {
    const matches = stations.filter((s) => String(s.name || "").trim().toLowerCase() === stationName.toLowerCase());
    if (matches.length === 0) {
      throw new Error("Deye station '" + stationName + "' not found. Available: " + stationListLabel(stations));
    }
    if (matches.length > 1) {
      throw new Error("Deye station name '" + stationName + "' is ambiguous. Set the Station ID instead.");
    }
    cache.set("station", matches[0], 3600);
    return matches[0];
  }
  if (stations.length > 1) {
    throw new Error("Deye account has multiple stations; set Station name or Station ID. Available: " + stationListLabel(stations));
  }
  cache.set("station", stations[0], 3600);
  return stations[0];
}

function listStations(config) {
  const all = [];
  for (let page = 1; page <= 10; page++) {
    const json = authorizedPost(config, "/station/list", { page: page, size: 200 });
    const list = Array.isArray(json.stationList) ? json.stationList : [];
    for (const item of list) {
      if (!item || item.id === undefined || item.id === null) continue;
      all.push({ id: Number(item.id), name: String(item.name || "") });
    }
    const total = Number(json.total || 0);
    if (list.length === 0 || (total > 0 && all.length >= total)) break;
  }
  return all;
}

function stationListLabel(stations) {
  return stations
    .map((s) => (s.name ? s.name + " (id " + s.id + ")" : "id " + s.id))
    .join(", ");
}

function required(config, key) {
  const value = config[key];
  if (value === undefined || value === null || String(value).trim() === "") {
    throw new Error("Deye: configuration field '" + key + "' is required");
  }
  return String(value).trim();
}

function baseURL(config) {
  if (config.api_url && String(config.api_url).trim() !== "") {
    return String(config.api_url).trim().replace(/\/+$/, "");
  }
  const region = String(config.region || "eu").toLowerCase();
  const urls = {
    eu: "https://eu1-developer.deyecloud.com/v1.0",
    us: "https://us1-developer.deyecloud.com/v1.0",
    india: "https://india-developer.deyecloud.com/v1.0"
  };
  if (!urls[region]) {
    throw new Error("Deye: unknown region '" + config.region + "'");
  }
  return urls[region];
}

function secret(name) {
  const value = secrets.get(name);
  return value === null || value === undefined ? "" : String(value);
}

function accessToken(config) {
  const cached = cache.get("access_token");
  if (cached) return String(cached);

  const appId = required(config, "app_id");
  const appSecret = secret("app_secret");
  if (!appSecret) throw new Error("Deye: app_secret is empty");
  const password = secret("password");
  if (!password) throw new Error("Deye: password is empty");

  const login = required(config, "email");
  const body = {
    appSecret: appSecret,
    password: sha256(password)
  };
  if (login.indexOf("@") >= 0) body.email = login;
  else body.username = login;

  const companyId = Number(config.company_id || 0);
  if (companyId > 0) body.companyId = companyId;

  const res = http.fetch({
    url: baseURL(config) + "/account/token?appId=" + encodeURIComponent(appId),
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: body
  });
  const json = parseResponse(res, "token request");
  if (json.success === false || !json.accessToken) {
    throw new Error("Deye token request failed: " + (json.msg || "no accessToken returned"));
  }
  const expiresIn = Number(json.expiresIn);
  const ttl = expiresIn > 0 ? Math.max(60, expiresIn - 300) : 3300;
  cache.set("access_token", json.accessToken, ttl);
  return json.accessToken;
}

function authorizedPost(config, path, body) {
  let token = accessToken(config);
  for (let attempt = 0; attempt < 2; attempt++) {
    const res = http.fetch({
      url: baseURL(config) + path,
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: "Bearer " + token
      },
      body: body
    });
    if ((res.status === 401 || res.status === 403) && attempt === 0) {
      cache.set("access_token", "", 1);
      token = accessToken(config);
      continue;
    }
    const json = parseResponse(res, path);
    if (json.success === false) {
      // Tokens and account permissions can change while the plugin is running.
      // Drop the cached token so the next poll authenticates again.
      cache.set("access_token", "", 1);
      throw new Error("Deye " + path + " failed: " + (json.msg || "unknown error"));
    }
    return json;
  }
  throw new Error("Deye " + path + " failed: unauthorized");
}

function parseResponse(res, what) {
  if (res.status < 200 || res.status >= 300) {
    throw new Error("Deye " + what + " returned HTTP " + res.status + ": " + String(res.body).slice(0, 300));
  }
  try {
    return JSON.parse(res.body);
  } catch (err) {
    throw new Error("Deye " + what + " returned invalid JSON");
  }
}

function toNumber(value) {
  if (typeof value === "number") return isFinite(value) ? value : null;
  if (value === null || value === undefined) return null;
  const text = String(value).trim().replace(/,/g, "");
  if (text === "") return null;
  const n = Number(text);
  return isFinite(n) ? n : null;
}

function clamp01(value, low, high) {
  return Math.max(low, Math.min(high, value));
}

function parseTimestamp(value) {
  const n = toNumber(value);
  if (n !== null && n > 0) {
    if (n > 100000000000) return new Date(n).toISOString(); // milliseconds
    return new Date(n * 1000).toISOString(); // seconds
  }
  if (typeof value === "string" && value.trim() !== "") {
    const parsed = Date.parse(value);
    if (!isNaN(parsed)) return new Date(parsed).toISOString();
  }
  return null;
}

function collectionTimestamp(value, args) {
  const parsed = parseTimestamp(value);
  if (parsed) return parsed;
  if (args && args.to) {
    const to = Date.parse(args.to);
    if (!isNaN(to)) return new Date(to).toISOString();
  }
  return new Date().toISOString();
}

// --- SHA-256 (the Deye token endpoint requires sha256(password)) ----------
//
// Goja does not expose a crypto API to plugins, so this is a small,
// dependency-free implementation of SHA-256 over UTF-8 bytes.

function utf8Bytes(str) {
  const bytes = [];
  for (let i = 0; i < str.length; i++) {
    let code = str.charCodeAt(i);
    if (code >= 0xd800 && code <= 0xdbff && i + 1 < str.length) {
      const next = str.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        code = 0x10000 + ((code - 0xd800) << 10) + (next - 0xdc00);
        i++;
      }
    }
    if (code < 0x80) {
      bytes.push(code);
    } else if (code < 0x800) {
      bytes.push(0xc0 | (code >> 6), 0x80 | (code & 0x3f));
    } else if (code < 0x10000) {
      bytes.push(0xe0 | (code >> 12), 0x80 | ((code >> 6) & 0x3f), 0x80 | (code & 0x3f));
    } else {
      bytes.push(
        0xf0 | (code >> 18),
        0x80 | ((code >> 12) & 0x3f),
        0x80 | ((code >> 6) & 0x3f),
        0x80 | (code & 0x3f)
      );
    }
  }
  let out = "";
  for (const b of bytes) out += String.fromCharCode(b);
  return out;
}

function sha256(input) {
  const ascii = utf8Bytes(String(input));

  function rightRotate(value, amount) {
    return (value >>> amount) | (value << (32 - amount));
  }

  const mathPow = Math.pow;
  const maxWord = mathPow(2, 32);
  const words = [];
  const asciiBitLength = ascii.length * 8;
  const initialHash = sha256.h || (sha256.h = []);
  const k = sha256.k || (sha256.k = []);
  let primeCounter = k.length;
  const isComposite = {};

  for (let candidate = 2; primeCounter < 64; candidate++) {
    if (!isComposite[candidate]) {
      for (let i = 0; i < 313; i += candidate) isComposite[i] = candidate;
      initialHash[primeCounter] = (mathPow(candidate, 0.5) * maxWord) | 0;
      k[primeCounter++] = (mathPow(candidate, 1 / 3) * maxWord) | 0;
    }
  }

  let msg = ascii + "\x80";
  while (msg.length % 64 - 56) msg += "\x00";
  for (let i = 0; i < msg.length; i++) {
    const code = msg.charCodeAt(i);
    words[i >> 2] |= code << (((3 - i) % 4) * 8);
  }
  words[words.length] = (asciiBitLength / maxWord) | 0;
  words[words.length] = asciiBitLength | 0;

  let hash = initialHash.slice(0, 8);
  for (let block = 0; block < words.length; ) {
    const w = words.slice(block, (block += 16));
    const oldHash = hash;
    hash = hash.slice(0, 8);
    for (let i = 0; i < 64; i++) {
      const w15 = w[i - 15];
      const w2 = w[i - 2];
      const a = hash[0];
      const e = hash[4];
      const temp1 =
        hash[7] +
        (rightRotate(e, 6) ^ rightRotate(e, 11) ^ rightRotate(e, 25)) +
        ((e & hash[5]) ^ (~e & hash[6])) +
        k[i] +
        (w[i] =
          i < 16
            ? w[i]
            : (w[i - 16] +
                (rightRotate(w15, 7) ^ rightRotate(w15, 18) ^ (w15 >>> 3)) +
                w[i - 7] +
                (rightRotate(w2, 17) ^ rightRotate(w2, 19) ^ (w2 >>> 10))) |
              0);
      const temp2 =
        (rightRotate(a, 2) ^ rightRotate(a, 13) ^ rightRotate(a, 22)) +
        ((a & hash[1]) ^ (a & hash[2]) ^ (hash[1] & hash[2]));
      hash = [(temp1 + temp2) | 0].concat(hash);
      hash[4] = (hash[4] + temp1) | 0;
    }
    for (let i = 0; i < 8; i++) {
      hash[i] = (hash[i] + oldHash[i]) | 0;
    }
  }

  let result = "";
  for (let i = 0; i < 8; i++) {
    for (let j = 3; j + 1; j--) {
      const byte = (hash[i] >> (j * 8)) & 255;
      result += (byte < 16 ? "0" : "") + byte.toString(16);
    }
  }
  return result;
}
