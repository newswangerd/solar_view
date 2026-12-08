import { formatInTimeZone } from "date-fns-tz";

export function fmtTime(iso: string | null | undefined, timeZone: string): string {
  if (!iso) return "—";
  try {
    return formatInTimeZone(new Date(iso), timeZone, "EEE d MMM HH:mm");
  } catch {
    return iso;
  }
}

export function fmtShortTime(iso: string | null | undefined, timeZone: string): string {
  if (!iso) return "—";
  try {
    return formatInTimeZone(new Date(iso), timeZone, "HH:mm");
  } catch {
    return iso;
  }
}

export function fmtDay(iso: string | Date, timeZone: string): string {
  const date = typeof iso === "string" ? new Date(iso) : iso;
  try {
    return formatInTimeZone(date, timeZone, "EEE d MMM");
  } catch {
    return String(iso);
  }
}

export function fmtWatts(w: number | null | undefined): string {
  if (w === null || w === undefined || Number.isNaN(w)) return "—";
  const abs = Math.abs(w);
  if (abs >= 1000) return `${(w / 1000).toFixed(2)} kW`;
  return `${Math.round(w)} W`;
}

export function fmtEnergy(wh: number | null | undefined): string {
  if (wh === null || wh === undefined || Number.isNaN(wh)) return "—";
  if (Math.abs(wh) >= 1000) return `${(wh / 1000).toFixed(1)} kWh`;
  return `${Math.round(wh)} Wh`;
}

export function fmtPct(p: number | null | undefined): string {
  if (p === null || p === undefined) return "—";
  return `${Math.round(p * 10) / 10}%`;
}

export function severityRank(s: string): number {
  switch (s) {
    case "critical":
      return 2;
    case "warning":
      return 1;
    default:
      return 0;
  }
}

export function isoLocalInput(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}
