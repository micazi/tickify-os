import type { Language } from "../domain/admin";
export type { Language } from "../domain/admin";

type LocaleDictionary = Record<string, string>;

type BuiltinFS = {
  readdirSync(dir: URL): string[];
  readFileSync(file: URL, encoding: "utf8"): string;
};

function loadDictionaries(): Record<string, LocaleDictionary> {
  const result: Record<string, LocaleDictionary> = {};
  try {
    // Vite rewrites the call expression at build time; plain Node throws TypeError and falls back below.
    const modules = import.meta.glob<LocaleDictionary>("./locales/*.json", { eager: true, import: "default" });
    for (const [path, dictionary] of Object.entries(modules)) {
      const match = /\/([^/]+)\.json$/.exec(path);
      if (match) result[match[1]] = dictionary;
    }
    return result;
  } catch {
    // Fall back to synchronous filesystem discovery when executed directly under Node tests.
  }

  const getBuiltinModule = (globalThis as { process?: { getBuiltinModule?: (id: string) => unknown } }).process?.getBuiltinModule;
  const fs = getBuiltinModule?.("node:fs") as BuiltinFS | undefined;
  if (fs) {
    const dir = new URL(/* @vite-ignore */ "./locales/", import.meta.url);
    for (const file of fs.readdirSync(dir)) {
      if (!file.endsWith(".json")) continue;
      result[file.replace(/\.json$/, "")] = JSON.parse(fs.readFileSync(new URL(/* @vite-ignore */ file, dir), "utf8")) as LocaleDictionary;
    }
  }
  return result;
}

const dictionaries = loadDictionaries();

/** Discovered locale codes with English first as the default fallback. */
export const languages: Language[] = [
  ...(Object.hasOwn(dictionaries, "en") ? ["en"] : []),
  ...Object.keys(dictionaries).filter((code) => code !== "en").sort(),
];

export function normalizeLanguage(language: string): Language {
  if (Object.hasOwn(dictionaries, language)) return language;
  const lowered = language.trim().toLowerCase();
  return Object.hasOwn(dictionaries, lowered) ? lowered : "en";
}

/** Return the capitalized native display name for a discovered BCP-47 language code. */
export function languageLabel(code: Language): string {
  try {
    const display = new Intl.DisplayNames([code], { type: "language" }).of(code);
    if (display) return display.slice(0, 1).toLocaleUpperCase(code) + display.slice(1);
  } catch {
    // Fall back to uppercase code when Intl.DisplayNames rejects a non-standard tag.
  }
  return code.toUpperCase();
}

export function translate(language: Language, key: string, values: Record<string, string | number> = {}): string {
  const resolved = normalizeLanguage(language);
  const template = dictionaries[resolved]?.[key] ?? dictionaries.en?.[key] ?? key;
  return template.replace(/\{([a-z_]+)\}/g, (_match, name: string) => String(values[name] ?? `{${name}}`));
}

const errorKeys: Record<string, string> = {
  "current password is incorrect": "error.current_password",
  "invalid authenticator code": "error.invalid_code",
  "invalid credentials": "error.invalid_credentials",
  "invalid time zone": "error.invalid_time_zone",
  "admin session required": "error.session_expired",
  "too many attempts; try again in five minutes": "error.rate_limit",
  "new password must be 12 to 1024 characters": "error.password_length",
  "2FA setup has expired or is unavailable": "error.setup_expired",
  "topic name must be 1 to 64 characters without /, \\, ?, #, or control characters": "error.topic_name",
  "topics must be 1 to 64 valid characters": "error.topic_name",
  "topic description must be at most 2000 characters": "error.topic_description",
  "conflicting update or terminal Tick: topic already exists": "error.topic_exists",
  "Topic not found": "error.topic_missing",
  "Ticker not found": "error.ticker_missing",
  "conflicting update or terminal Tick: cannot update topics of a revoked Ticker": "error.ticker_revoked",
  "topics_restricted is required": "error.topic_scope",
  "allowed_topics cannot be null": "error.topic_scope",
  "allowed_topics must be empty when topics_restricted is false": "error.topic_scope",
  "invalid topics filter": "error.topic_filter",
  "conflicting update or terminal Tick: too many pending device pairings": "error.too_many_pairings",
  "conflicting update or terminal Tick: pairing code has already been used": "error.pairing_used",
  "device name must be 1 to 100 characters": "error.device_name",
  "Device not found": "error.device_missing",
  "Pairing not found": "error.pairing_missing",
  "Push relay is not set up": "error.push_not_set_up",
  "The push relay rejected the key": "error.push_rejected",
  "The push relay is unreachable": "error.push_unreachable",
  "The push relay rate limit was reached": "error.push_rate_limited",
  "relay key must start with tkr_": "error.relay_key",
  "conflicting update or terminal Tick: this device paired without end-to-end encryption; update the app and pair again": "error.push_no_key",
  "conflicting update or terminal Tick: this device has not registered for push yet; open the app on it": "error.push_no_token",
};

export function localizedError(language: Language, cause: unknown): string {
  const message = cause instanceof Error ? cause.message : "";
  const key = message.startsWith("unknown topic: ") ? "error.unknown_topic" : errorKeys[message];
  if (key) return translate(language, key);
  return translate(language, "common.error");
}
