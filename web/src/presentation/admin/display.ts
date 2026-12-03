import QRCode from "qrcode";
import type { TickType } from "../../domain/models";

// User-Agent labels are descriptive hints, not device identity or proof of presence.
export function sessionDevice(agent: string): { browser: string | undefined; platform: string | undefined } {
  const browser = /Edg(?:e|A|iOS)?\//.test(agent) ? "Edge"
    : /(?:OPR|Opera)\//.test(agent) ? "Opera"
    : /(?:Firefox|FxiOS)\//.test(agent) ? "Firefox"
    : /(?:Chrome|CriOS)\//.test(agent) ? "Chrome"
    : /Safari\//.test(agent) ? "Safari" : undefined;
  const platform = /iPhone|iPad|iPod/.test(agent) ? "iOS"
    : /Android/.test(agent) ? "Android"
    : /Windows/.test(agent) ? "Windows"
    : /Macintosh|Mac OS X/.test(agent) ? "macOS"
    : /Linux/.test(agent) ? "Linux" : undefined;
  return { browser, platform };
}

export function contentColor(hex: string): string {
  if (!/^#[0-9a-f]{6}$/i.test(hex)) return "#FFFFFF";
  const channels = [1, 3, 5].map((index) => parseInt(hex.slice(index, index + 2), 16) / 255);
  const linear = channels.map((value) => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
  return linear[0] * .2126 + linear[1] * .7152 + linear[2] * .0722 > .179 ? "#062319" : "#FFFFFF";
}

function shellQuote(value: string): string {
  return "'" + value.replaceAll("'", "'\\''") + "'";
}

export function curlExample(kind: TickType, publicURL: string, key: string, allowedTopics?: string[]): string {
  const base = publicURL.replace(/\/$/, "");
  const spec = kind === "notification"
    ? { method: "POST", path: "/api/v1/notify", body: { title: "Hello", message: "Hello from Tickify" } }
    : kind === "progress"
      ? { method: "PUT", path: "/api/v1/progress/my-job", body: { title: "My job", progress_type: "percentage", percentage: 25, sequence: 1 } }
      : { method: "POST", path: "/api/v1/decide?await=true", body: {
        request_id: "my-decision-1", title: "Continue?", message: "Choose a safe action",
        options: [{ id: "continue", label: "Continue" }, { id: "abort", label: "Abort" }],
        default_option: "abort", timeout_seconds: 60,
      } };
  const body = allowedTopics?.length ? { ...spec.body, topics: [allowedTopics[0]] } : spec.body;
  return `curl -X ${spec.method} ${shellQuote(base + spec.path)} \\\n  -H ${shellQuote("Authorization: Bearer " + key)} \\\n  -H 'Content-Type: application/json' \\\n  --data ${shellQuote(JSON.stringify(body))}`;
}

export function qrDataURL(uri: string): Promise<string> {
  return QRCode.toDataURL(uri, { errorCorrectionLevel: "M", margin: 3, width: 240 });
}

export function formatSavedTimeZoneNow(
  timeZone: string,
  language: string,
  now: Date = new Date(),
): { time: string; fallbackToUTC: boolean } {
  const format = (zone: string) =>
    new Intl.DateTimeFormat(language, { timeZone: zone, dateStyle: "medium", timeStyle: "short" }).format(now);
  const trimmed = timeZone.trim();
  if (!trimmed) {
    return { time: format("UTC"), fallbackToUTC: true };
  }
  try {
    return { time: format(trimmed), fallbackToUTC: false };
  } catch {
    return { time: format("UTC"), fallbackToUTC: true };
  }
}
