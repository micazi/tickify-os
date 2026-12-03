const RELATIVE_UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ["year", 31_536_000], ["month", 2_592_000], ["week", 604_800], ["day", 86_400], ["hour", 3_600], ["minute", 60],
];

// Largest whole unit, rounded; anything under a minute reads as "now".
export function relativeTime(value: string | null | undefined, now: number, locale: string, style: Intl.RelativeTimeFormatStyle = "long"): string {
  const time = value ? Date.parse(value) : NaN;
  if (!Number.isFinite(time)) return "";
  const seconds = (time - now) / 1000;
  const format = new Intl.RelativeTimeFormat(locale, { numeric: "auto", style });
  for (const [unit, size] of RELATIVE_UNITS) {
    if (Math.abs(seconds) >= size) return format.format(Math.round(seconds / size), unit);
  }
  return format.format(0, "second");
}

export function feedDayKey(value: string, timeZone: string): string {
  const parts = new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit" }).formatToParts(new Date(value));
  const part = (type: string) => parts.find((item) => item.type === type)?.value ?? "";
  return `${part("year")}-${part("month")}-${part("day")}`;
}

function capitalize(value: string, locale: string): string {
  return value.charAt(0).toLocaleUpperCase(locale) + value.slice(1);
}

export function feedDayLabel(day: string, now: number, timeZone: string, locale: string): string {
  const today = Date.parse(`${feedDayKey(new Date(now).toISOString(), timeZone)}T00:00:00Z`);
  const offset = Math.round((Date.parse(`${day}T00:00:00Z`) - today) / 86_400_000);
  if (offset === 0 || offset === -1) return capitalize(new Intl.RelativeTimeFormat(locale, { numeric: "auto" }).format(offset, "day"), locale);
  return new Intl.DateTimeFormat(locale, { timeZone: "UTC", year: "numeric", month: "short", day: "numeric" }).format(new Date(`${day}T00:00:00Z`));
}

export function groupByDay<T extends { created_at: string }>(items: T[], timeZone: string): { day: string; items: T[] }[] {
  const groups: { day: string; items: T[] }[] = [];
  for (const item of items) {
    const day = feedDayKey(item.created_at, timeZone);
    const last = groups.at(-1);
    if (last?.day === day) last.items.push(item);
    else groups.push({ day, items: [item] });
  }
  return groups;
}
