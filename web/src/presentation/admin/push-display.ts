import type { PushRelayStatus } from "../../domain/push";

export type PushLine = { key: string; values?: Record<string, string | number> };
export type PushSummary = { tone: "off" | "ok" | "warn" | "error"; headline: PushLine; notes: PushLine[]; usage?: PushLine };

/** Turns the relay status into the lines the Push tab shows (keys into the locale files). */
export function pushSummary(status: PushRelayStatus): PushSummary {
  if (!status.configured) return { tone: "off", headline: { key: "push.status_off" }, notes: [] };
  const check = status.check;
  if (!check) return { tone: "warn", headline: { key: "push.status_untested" }, notes: [] };
  switch (check.status) {
    case "rejected": return { tone: "error", headline: { key: "push.status_rejected" }, notes: [] };
    case "unreachable": return { tone: "error", headline: { key: "push.status_unreachable" }, notes: [] };
    case "rate_limited": return { tone: "warn", headline: { key: "push.status_rate_limited" }, notes: [] };
  }
  const { total, encrypted, ready, waiting } = status.devices;
  const notes: PushLine[] = [];
  const headline: PushLine = total === 0
    ? { key: "push.status_ok_no_devices" }
    : { key: "push.status_ok", values: { count: encrypted, total } };
  if (total - encrypted > 0) notes.push({ key: "push.note_needs_update", values: { count: total - encrypted } });
  const noToken = encrypted - ready - waiting;
  if (noToken > 0) notes.push({ key: "push.note_no_token", values: { count: noToken } });
  if (waiting > 0 && !check.platforms.includes("ios")) notes.push({ key: "push.note_ios_waiting", values: { count: waiting } });
  const usage: PushLine = check.monthly_cap
    ? { key: "push.usage_capped", values: { used: check.used_this_month, cap: check.monthly_cap } }
    : { key: "push.usage", values: { used: check.used_this_month } };
  return { tone: notes.length ? "warn" : "ok", headline, notes, usage };
}

/** Light client-side check that mirrors the server (tkr_ prefix, 16 to 256 characters, no spaces). */
export function relayKeyLooksValid(value: string): boolean {
  const key = value.trim();
  return key.startsWith("tkr_") && key.length >= 16 && key.length <= 256 && !/\s/.test(key);
}
