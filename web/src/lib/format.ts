export function duration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) ms = 0;
  const total = Math.floor(ms / 1000);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = String(total % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${s}` : `${m}:${s}`;
}

export function number(n: number, locale: string): string {
  return new Intl.NumberFormat(locale).format(n);
}

/** "3 hours ago" in the UI language; dates older than a month are shown as dates, unless `relative` asks for months and years. */
export function ago(iso: string, locale: string, now = Date.now(), relative = false): string {
  const t = new Date(iso).getTime();
  const secs = Math.round((t - now) / 1000);
  const abs = Math.abs(secs);
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: "auto" });
  if (abs < 60) return rtf.format(0, "second");
  if (abs < 3600) return rtf.format(Math.round(secs / 60), "minute");
  if (abs < 86400) return rtf.format(Math.round(secs / 3600), "hour");
  if (abs < 86400 * 30) return rtf.format(Math.round(secs / 86400), "day");
  if (relative) {
    return abs < 86400 * 365 ? rtf.format(Math.round(secs / (86400 * 30.44)), "month") : rtf.format(Math.round(secs / (86400 * 365.25)), "year");
  }
  return new Intl.DateTimeFormat(locale, { dateStyle: "medium" }).format(t);
}

/** A file size such as "412 MB". */
export function fileSize(bytes: number, locale: string): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = Math.max(0, bytes);
  let i = 0;
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000;
    i++;
  }
  const digits = i === 0 || v >= 100 ? 0 : v >= 10 ? 1 : 2;
  return `${new Intl.NumberFormat(locale, { maximumFractionDigits: digits }).format(v)} ${units[i]}`;
}

/** A transfer speed such as "4.6 Mbit/s", from bytes per second. */
export function transferSpeed(bytesPerSecond: number, locale: string): string {
  const kbit = (Math.max(0, bytesPerSecond) * 8) / 1000;
  return kbit < 1000
    ? `${new Intl.NumberFormat(locale, { maximumFractionDigits: 0 }).format(kbit)} kbit/s`
    : `${new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }).format(kbit / 1000)} Mbit/s`;
}
