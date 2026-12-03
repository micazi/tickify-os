export const DEFAULT_LAYOUT_WIDTH = 1280;
export const MIN_LAYOUT_WIDTH = 960;
export const MAX_LAYOUT_WIDTH = 1920;
export const LAYOUT_WIDTH_STEP = 40;

export function normalizeLayoutWidth(value: string | number | null): number {
  if (value === null || (typeof value === "string" && !value.trim())) return DEFAULT_LAYOUT_WIDTH;
  const width = Number(value);
  if (!Number.isFinite(width)) return DEFAULT_LAYOUT_WIDTH;
  const rounded = Math.round(width / LAYOUT_WIDTH_STEP) * LAYOUT_WIDTH_STEP;
  return Math.min(MAX_LAYOUT_WIDTH, Math.max(MIN_LAYOUT_WIDTH, rounded));
}
