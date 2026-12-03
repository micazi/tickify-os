import type { ProgressDetails } from "../../domain/models";
type ProgressView = { progress?: Pick<ProgressDetails, "progress_type" | "percentage"> & Partial<ProgressDetails> };
type Translator = (key: string, values?: Record<string, string | number>) => string;
const english: Translator = (key) => key.startsWith("status.") ? key.slice(7) : key;
function percentage(value = 0): string { return `${Number(value.toFixed(1))}%`; }
export function progressDescription(tick: ProgressView): string {
  const progress = tick.progress;
  if (!progress) return "";
  const percent = percentage(progress.percentage);
  return progress.progress_type === "raw" ? `${progress.raw_current ?? 0} / ${progress.raw_total ?? 0} · ${percent}` : percent;
}
export function childProgressDescription(child: ProgressView, t: Translator = english): string {
  return `${progressDescription(child)} · ${t(`status.${child.progress?.status ?? "ongoing"}`)}`;
}
export function childProgressPercent(child: ProgressView): number { return child.progress?.percentage ?? 0; }
// The server keeps a job ongoing until its reporter completes it; at 100 % it is finishing, not stuck.
export function progressStatus(tick: ProgressView): string {
  const status = tick.progress?.status ?? "ongoing";
  return status === "ongoing" && (tick.progress?.percentage ?? 0) >= 100 ? "finishing" : status;
}
// Compact row labels: the percent sits beside the bar, raw counts go on the line under the title.
export function progressPercent(tick: ProgressView): string { return percentage(tick.progress?.percentage); }
export function progressCounts(tick: ProgressView): string {
  const progress = tick.progress;
  return progress?.progress_type === "raw" ? `${progress.raw_current ?? 0} / ${progress.raw_total ?? 0}` : "";
}
