import type { DecisionTick, FeedDateRange, FeedSnapshot, ProgressTick, Tick, TickType } from "../models";

export type FeedFilters = {
  from: string;
  to: string;
  topics: string[];
  tickers: string[];
  types: TickType[];
};

export function emptyFeedFilters(): FeedFilters {
  return { from: "", to: "", topics: [], tickers: [], types: [] };
}

// Match Go's per-rune lowercase mapping, including dotted I and Greek sigma.
function topicKey(value: string): string {
  return Array.from(value, (rune) => rune === "İ" ? "i" : rune.toLowerCase()).join("");
}

type Position = Pick<Tick, "id" | "created_at">;
type FeedState = {
  items: Tick[];
  active: ProgressTick[];
  decisions: DecisionTick[];
  nextCursor: string;
  oldest?: Position;
  dateRanges: FeedDateRange[] | null;
  timeZone?: string;
  clockOffset: number;
  historyRevision: number;
  filterKey: string;
  watermark: number;
  activeWatermark: number;
  liveVersions: ReadonlyMap<string, number>;
};

export type FeedLoad = "first" | "older" | "active";

export function emptyFeed(): FeedState {
  return { items: [], active: [], decisions: [], nextCursor: "", dateRanges: null, clockOffset: 0, historyRevision: 0, filterKey: "", watermark: -1, activeWatermark: -1, liveVersions: new Map() };
}

function timeKey(timestamp: string): string {
  return `${timestamp.slice(0, 19)}.${timestamp.slice(20, -1).padEnd(9, "0")}Z`;
}

export function compareFeedOrder(a: Position, b: Position): number {
  const left = timeKey(a.created_at);
  const right = timeKey(b.created_at);
  if (left !== right) return left > right ? -1 : 1;
  return a.id === b.id ? 0 : a.id > b.id ? -1 : 1;
}

const hour = 3_600_000;

function failureCutoff(now: number): string {
  return timeKey(new Date(now - hour).toISOString());
}

function isActive(tick: Tick, cutoff: string): tick is ProgressTick {
  return tick.type === "progress" && (tick.progress.status === "ongoing" || (
    tick.progress.status === "failed" && !tick.progress.acknowledged && timeKey(tick.updated_at) > cutoff
  ));
}

function isAwaiting(tick: Tick): tick is DecisionTick {
  return tick.type === "decision" && tick.decision.status === "awaiting_decision";
}

function matchesScope(tick: Tick, filters: FeedFilters, dates: FeedDateRange[] | null): boolean {
  if (filters.types.length && !filters.types.includes(tick.type)) return false;
  if (filters.tickers.length && !filters.tickers.includes(tick.ticker_id)) return false;
  if (dates === null) return true;
  const created = timeKey(tick.created_at);
  return dates.some(({ from, until }) => (!from || created >= from) && (!until || created < until));
}

function replaceTick<T extends Tick>(list: T[], id: string, tick?: T): T[] {
  const existing = list.findIndex((item) => item.id === id);
  if (existing === -1) return tick ? [...list, tick] : list;
  if (!tick) return list.filter((item) => item.id !== id);
  return list.map((item, index) => index === existing ? tick : item);
}

function orderChanged(state: FeedState, next: FeedState): FeedState {
  const byEvent = (a: Tick, b: Tick) => b.event_sequence - a.event_sequence;
  if (next.items !== state.items) next.items = [...next.items].sort(compareFeedOrder);
  if (next.active !== state.active) next.active = [...next.active].sort(byEvent);
  if (next.decisions !== state.decisions) next.decisions = [...next.decisions].sort(byEvent);
  return next;
}

function applyTick(state: FeedState, tick: Tick, filters: FeedFilters, cutoff: string, source: "live" | "replay" | "history"): FeedState {
  if (state.watermark === -1 || (source !== "history" && tick.event_sequence <= state.watermark)) return state;
  if (tick.type === "progress" && tick.progress.parent_id) return state;
  if (!matchesScope(tick, filters, state.dateRanges)) return state;

  const id = tick.id;
  const previous = state.items.find((item) => item.id === id)
    ?? state.active.find((item) => item.id === id)
    ?? state.decisions.find((item) => item.id === id);
  const latest = Math.max(previous?.event_sequence ?? -1, state.liveVersions.get(id) ?? -1);
  if (tick.event_sequence < latest || (source === "live" && tick.event_sequence === latest)) return state;

  const active = source !== "history" && isActive(tick, cutoff);
  const awaiting = source !== "history" && isAwaiting(tick);
  if ((active || awaiting) && tick.event_sequence <= state.activeWatermark) return state;

  const history = !active && !awaiting;
  const visible = !state.nextCursor || !state.oldest || compareFeedOrder(tick, state.oldest) <= 0;
  const selectedTopics = filters.topics.map(topicKey);
  const matchesTopics = !selectedTopics.length || tick.topics?.some((topic) => selectedTopics.includes(topicKey(topic)));
  let liveVersions = state.liveVersions;
  // Keep the version when a Tick vanishes from the filtered view.
  // A delayed event must not bring the previous state back.
  if (source !== "history" && tick.type !== "notification" && (!matchesTopics || (history && !visible))) {
    liveVersions = new Map(liveVersions).set(id, tick.event_sequence);
  }
  return {
    ...state,
    liveVersions,
    items: replaceTick(state.items, id, history && visible && matchesTopics ? tick : undefined),
    active: replaceTick(state.active, id, active && matchesTopics ? tick : undefined),
    decisions: replaceTick(state.decisions, id, awaiting && matchesTopics ? tick : undefined),
  };
}

export function updateFeedTick(state: FeedState, tick: Tick, filters: FeedFilters, now = Date.now()): FeedState {
  return orderChanged(state, applyTick(state, tick, filters, failureCutoff(now + state.clockOffset), "live"));
}

export function feedSnapshotDisposition(
  kind: FeedLoad, rendered: number, incoming: number, minimum: number, minimumAtStart: number,
): "apply" | "reload" | "restore" {
  if (incoming < minimum) {
    // A first page requested after the latest observed commit normally sees
    // that commit. A lower revision on this fresh read indicates a restored DB.
    return kind === "first" && minimumAtStart === minimum ? "restore" : "reload";
  }
  return kind !== "first" && incoming !== rendered ? "reload" : "apply";
}

export function feedCalendarChanged(state: FeedState, page: FeedSnapshot): boolean {
  return JSON.stringify(state.dateRanges) !== JSON.stringify(page.date_ranges);
}

export function reconcileFeedPage(state: FeedState, page: FeedSnapshot, filters: FeedFilters, events: Iterable<Tick>, kind: FeedLoad, now = Date.now()): FeedState {
  const cutoff = page.failed_cutoff ?? failureCutoff(now + state.clockOffset);
  const clockOffset = page.failed_cutoff ? Date.parse(page.failed_cutoff) + hour - now : state.clockOffset;
  let next: FeedState;
  if (kind === "first") {
    next = {
      ...emptyFeed(), clockOffset, historyRevision: page.history_revision ?? 0, filterKey: page.filter_key ?? "", watermark: page.event_sequence, activeWatermark: page.event_sequence,
      dateRanges: page.date_ranges ?? null, timeZone: page.time_zone, items: page.items, active: page.active, decisions: page.decisions,
      nextCursor: page.next_cursor, oldest: page.items.at(-1),
    };
  } else if (kind === "older") {
    next = { ...state, nextCursor: page.next_cursor, oldest: page.items.at(-1) ?? state.oldest };
    for (const tick of page.items) next = applyTick(next, tick, filters, cutoff, "history");
  } else {
    const actionable = new Set([...page.active, ...page.decisions].map((tick) => tick.id));
    next = {
      ...state, clockOffset, timeZone: page.time_zone, activeWatermark: page.event_sequence, active: page.active, decisions: page.decisions,
      items: state.items.filter((tick) => !actionable.has(tick.id)),
    };
    for (const tick of state.active) {
      if (!actionable.has(tick.id) && tick.progress.status === "failed" && !isActive(tick, cutoff)) {
        next = applyTick(next, tick, filters, cutoff, "history");
      }
    }
  }

  for (const event of events) {
    if (event.event_sequence > page.event_sequence) next = applyTick(next, event, filters, cutoff, "replay");
  }
  return orderChanged(state, next);
}
