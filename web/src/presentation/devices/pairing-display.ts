export function isLoopbackHost(hostname: string): boolean {
  const host = hostname.toLowerCase().replace(/^\[|\]$/g, "");
  if (!host) return false;
  if (host === "localhost" || host.endsWith(".localhost") || host === "::1" || host === "0.0.0.0" || host === "::") {
    return true;
  }
  return /^127(?:\.\d{1,3}){3}$/.test(host);
}

export function isLoopbackURL(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) return false;
  try {
    return isLoopbackHost(new URL(trimmed).hostname);
  } catch {
    return false;
  }
}

export function buildPairingURI(origin: string, code: string, title?: string): string {
  const trimmedTitle = title?.trim();
  const base = `tickify://pair?v=1&url=${encodeURIComponent(origin)}&code=${encodeURIComponent(code)}`;
  return trimmedTitle ? `${base}&title=${encodeURIComponent(trimmedTitle)}` : base;
}

export function formatCountdown(seconds: number): string {
  const clamped = Math.max(0, Math.floor(seconds));
  const mins = Math.floor(clamped / 60);
  const secs = clamped % 60;
  return `${mins}:${secs.toString().padStart(2, "0")}`;
}

export function pairingCodeGroups(code: string): string[] {
  return code.trim().toUpperCase().split("-").filter(Boolean);
}

/** Returns the http(s) origin the phone should open, or null when the input is not a usable URL. */
export function normalizeServerURL(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  try {
    const url = new URL(trimmed);
    if (url.protocol !== "http:" && url.protocol !== "https:") return null;
    return url.origin;
  } catch {
    return null;
  }
}

export function countdownTone(seconds: number): "normal" | "warning" {
  return seconds < 60 ? "warning" : "normal";
}
