import { batch, createEffect, createMemo, createSignal, on, onCleanup, onMount } from "solid-js";
import { notify } from "../notifications";
import { emptyFeed, emptyFeedFilters, feedCalendarChanged, feedSnapshotDisposition, reconcileFeedPage, updateFeedTick, type FeedFilters, type FeedLoad } from "../../domain/feed/state";
import { groupByDay, relativeTime } from "./format";
import { startFeedConnection } from "./connection";
import { localizedError } from "../i18n";

import type { Tick } from "../../domain/models";
import { isDashboardFailure } from "../../domain/failure";
import type { FeedRepository } from "../../domain/feed/repository";
import type { DashboardFeedback } from "../shell/feedback";
import type { createSessionController } from "../shell/session";
import { createHistoryControls } from "./history-controls";

type FeedSession = Pick<ReturnType<typeof createSessionController>,
  "authenticated" | "account" | "tickers" | "topics" | "topicsStatus" | "refreshTopics" |
  "invalidate" | "sessionGeneration" | "currentSession"
>;

export function createFeedController(repository: FeedRepository, session: FeedSession, feedback: DashboardFeedback) {
  const { t, language, setError, showError } = feedback;
  const { authenticated, account, tickers, topics, topicsStatus, refreshTopics, invalidate, sessionGeneration, currentSession } = session;
  const [feed, setFeed] = createSignal(emptyFeed());
  const [filters, setFilters] = createSignal(emptyFeedFilters());
  const [pendingFeed, setPendingFeed] = createSignal<FeedLoad | "catch-up">();
  const [feedError, setFeedError] = createSignal<"first" | "older">();
  const [pageAnnouncement, setPageAnnouncement] = createSignal("");
  const items = createMemo(() => feed().items);
  const historyByID = createMemo(() => new Map(items().map((tick) => [tick.id, tick])));
  const active = createMemo(() => feed().active);
  const decisions = createMemo(() => feed().decisions);
  const feedReady = () => feed().watermark >= 0;
  // Fast local fetches swap data in place; the loader and dimming only appear
  // once a snapshot load has taken longer than this.
  const SLOW_FEED_MS = 250;
  const [slowFeed, setSlowFeed] = createSignal(false);
  const waitingFeed = () => pendingFeed() === "first" || (!feedReady() && !feedError());
  createEffect(() => {
    if (!waitingFeed()) { setSlowFeed(false); return; }
    const timer = window.setTimeout(() => setSlowFeed(true), SLOW_FEED_MS);
    onCleanup(() => window.clearTimeout(timer));
  });
  let feedElement: HTMLDivElement | undefined;
  let filtersStale = false;
  // The feed stacks Needs you, Running and History. The switch narrows the page to one of them.
  const feedViews = ["all", "decisions", "running", "history"] as const;
  type FeedView = typeof feedViews[number];
  const [feedView, setFeedView] = createSignal<FeedView>("all");
  const showView = (view: Exclude<FeedView, "all">) => feedView() === "all" || feedView() === view;
  const RUNNING_PREVIEW = 5;
  const RUNNING_PREVIEW_PHONE = 3;
  const [showAllRunning, setShowAllRunning] = createSignal(false);
  const [showAllDecisions, setShowAllDecisions] = createSignal(false);
  // Search narrows what is already loaded (titles, messages and Ticker names); it does not query the server.
  const [search, setSearch] = createSignal("");
  const matchesSearch = (tick: Tick) => {
    const needle = search().trim().toLocaleLowerCase();
    return !needle || [tick.title, tick.message, tick.ticker_name].some((value) => value?.toLocaleLowerCase().includes(needle));
  };
  const shownDecisions = createMemo(() => decisions().filter(matchesSearch));
  const shownActive = createMemo(() => active().filter(matchesSearch));
  const shownItems = createMemo(() => items().filter(matchesSearch));
  const visibleRunning = createMemo(() => feedView() === "all" && !showAllRunning() ? shownActive().slice(0, RUNNING_PREVIEW) : shownActive());
  const [live, setLive] = createSignal(false);
  // The stream retries on its own; after a few seconds down (or a failed feed load) say so plainly.
  const STREAM_GRACE_MS = 5000;
  const [streamStalled, setStreamStalled] = createSignal(false);
  createEffect(() => {
    if (live()) { setStreamStalled(false); return; }
    const timer = window.setTimeout(() => setStreamStalled(true), STREAM_GRACE_MS);
    onCleanup(() => window.clearTimeout(timer));
  });
  const liveState = () => live() ? "live" : streamStalled() || feedError() === "first" ? "offline" : "reconnecting";
  let retryTimer: number | undefined;
  const [retrying, setRetrying] = createSignal(false);
  async function retryFeed() {
    if (retrying()) return;
    setRetrying(true);
    const started = Date.now();
    const epoch = sessionGeneration();
    try {
      await loadFeed("first");
    } finally {
      // Keep the busy state readable when the server refuses instantly.
      if (epoch === sessionGeneration()) {
        retryTimer = window.setTimeout(() => setRetrying(false), Math.max(0, 500 - (Date.now() - started)));
      }
    }
  }
  const [loadedAt, setLoadedAt] = createSignal<number>();
  const [answering, setAnswering] = createSignal("");
  const locale = () => language() === "en" ? "en-US" : language();
  const feedTimeZone = () => feed().timeZone ?? account()?.time_zone ?? "UTC";
  const date = (value?: string | null) => value ? new Date(value).toLocaleString(locale(), { timeZone: feedTimeZone() }) : "—";
  // History row id → the day it opens, for the Today / Yesterday / date headings.
  const shownDayStarts = createMemo(() => new Map(groupByDay(shownItems(), feedTimeZone()).map((group) => [group.items[0].id, group.day])));
  createEffect(on(feed, (current) => { if (current.watermark >= 0) setLoadedAt(Date.now()); }));
  createEffect(on(feedView, () => {
    // Subtle entrance for the zones a view switch reveals; the toolbar stays put.
    if (!feedElement || typeof feedElement.animate !== "function" || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    for (const section of feedElement.querySelectorAll<HTMLElement>(":scope > .tickify-feed-section")) {
      section.getAnimations().forEach((animation) => animation.cancel());
      section.animate([{ opacity: 0, transform: "translateY(4px)" }, { opacity: 1, transform: "none" }], { duration: 180, easing: "cubic-bezier(.2, 0, 0, 1)" });
    }
  }, { defer: true }));
  // One shared clock keeps relative times fresh without a timer per row.
  const [now, setNow] = createSignal(Date.now());
  onMount(() => {
    const clock = window.setInterval(() => setNow(Date.now()), 30_000);
    onCleanup(() => window.clearInterval(clock));
  });
  const ago = (value?: string | null) => relativeTime(value, now(), locale());
  // Rows show the long form on wide screens and the narrow one ("12 min. ago") on phones.
  function deadlineText(item: Tick) {
    const decision = item.decision;
    if (!decision) return "";
    if (Date.parse(decision.deadline_at) <= now()) return t("feed.deadline_passed");
    const option = decision.options.find((choice) => choice.id === decision.default_option)?.label;
    const time = ago(decision.deadline_at);
    return option ? t("feed.deadline_default", { option, time }) : t("feed.deadline_none", { time });
  }
  // A one-second clock runs only while a decision is under an hour from its deadline.
  const [secondNow, setSecondNow] = createSignal(Date.now());
  createEffect(() => {
    const soon = decisions().some((item) => item.decision && Date.parse(item.decision.deadline_at) - now() < 3_600_000);
    if (!soon) return;
    const timer = window.setInterval(() => setSecondNow(Date.now()), 1000);
    onCleanup(() => window.clearInterval(timer));
  });
  const deadlineLeft = (item: Tick) => item.decision ? Date.parse(item.decision.deadline_at) - Math.max(now(), secondNow()) : 0;
  function timeLeft(item: Tick) {
    const left = deadlineLeft(item);
    if (left <= 0) return t("feed.deadline_passed");
    const seconds = Math.floor(left / 1000);
    const pad = (value: number) => String(value).padStart(2, "0");
    const time = seconds < 3600 ? `${pad(Math.floor(seconds / 60))}:${pad(seconds % 60)}`
      : seconds < 86_400 ? `${Math.floor(seconds / 3600)}h ${Math.floor(seconds % 3600 / 60)}m`
      : `${Math.floor(seconds / 86_400)}d ${Math.floor(seconds % 86_400 / 3600)}h`;
    return t("feed.time_left", { time });
  }
  const deadlineTone = (item: Tick) => deadlineLeft(item) < 3_600_000 ? "soon" : undefined;
  const clockTime = (value?: string | null) => value ? new Date(value).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", timeZone: feedTimeZone() }) : "";
  const filterProps = () => ({ filters: filters(), tickers: tickers(), topics: topics(), topicsStatus: topicsStatus(), onRetryTopics: () => void refreshTopics(), timeZone: feedTimeZone(), locale: locale(), now: now(), t, onApply: applyFilters });
  let feedRequest: { abort: AbortController; kind: FeedLoad; minimumAtStart: number; events: Map<string, Tick> } | undefined;
  let streamConnected = false;
  let catchUpAfterRequest = false;
  let retryFirstSnapshot = false;
  let minimumHistoryRevision = 0;
  const historyReady = () => feedReady() && feedError() !== "first" &&
    pendingFeed() !== "first" && pendingFeed() !== "catch-up";
  const history = createHistoryControls(repository, { historyReady, sessionGeneration, invalidate, loadFeed, observeHistoryRevision, notifySuccess: (message) => notify.success(message), t });
  const { clearHistorySelection, setHistoryError, historyError, refs } = history;

  function observeHistoryRevision(revision: number) {
    minimumHistoryRevision = Math.max(minimumHistoryRevision, revision);
    if (feed().historyRevision >= minimumHistoryRevision || feedRequest?.kind === "first") return;
    void loadFeed("first");
  }

  function applyLiveTick(tick: Tick) {
    if (feedRequest) {
      const previous = feedRequest.events.get(tick.id);
      if (!previous || tick.event_sequence > previous.event_sequence) feedRequest.events.set(tick.id, tick);
    }
    setFeed((current) => updateFeedTick(current, tick, filters()));
  }

  async function loadFeed(kind: FeedLoad, catchUp = false) {
    const cursor = kind === "older" ? feed().nextCursor : "";
    if (kind === "older" && (!cursor || (feedRequest && feedRequest.kind !== "active"))) return;
    if (kind === "active" && feedRequest) return;
    feedRequest?.abort.abort();
    const request = { abort: new AbortController(), kind, minimumAtStart: minimumHistoryRevision, events: new Map<string, Tick>() };
    feedRequest = request;
    setPendingFeed(catchUp && feedReady() ? "catch-up" : kind);
    if (kind !== "active") {
      // A failed first load keeps its banner while retrying, so it doesn't vanish and reappear.
      if (!(kind === "first" && feedError() === "first")) setFeedError(undefined);
      setPageAnnouncement("");
    }
    const currentFilters = filters();
    const loadSession = sessionGeneration();

    try {
      const page = await repository.page(currentFilters, cursor, kind === "active", request.abort.signal);
      if (request !== feedRequest || !currentSession(loadSession)) return;
      const current = feed();
      const revision = page.history_revision ?? 0;
      minimumHistoryRevision = Math.max(minimumHistoryRevision, revision);
      const disposition = feedSnapshotDisposition(kind, current.historyRevision, revision, minimumHistoryRevision, request.minimumAtStart);
      if (disposition === "restore") {
        minimumHistoryRevision = revision;
        clearHistorySelection(true);
      }
      if (disposition !== "apply") {
        // Start after the restored snapshot so buffered events from the old DB
        // cannot be replayed into the restored feed.
        void loadFeed("first");
        return;
      }
      if (current.filterKey && current.filterKey !== page.filter_key && kind !== "older") {
        const notice = historyError();
        clearHistorySelection(true);
        setHistoryError(notice);
      }
      if (kind === "active" && feedCalendarChanged(current, page)) {
        void loadFeed("first");
        return;
      }
      const next = reconcileFeedPage(current, page, currentFilters, request.events.values(), kind);
      if (kind === "first") { retryFirstSnapshot = false; filtersStale = false; }
      const moveFocus = kind === "older" && document.activeElement === refs.loadMoreButton;
      batch(() => {
        setFeed(next);
        if (kind === "first") setFeedError(undefined);
        if (kind === "older") {
          const previous = new Set(current.items.map((tick) => tick.id));
          const added = next.items.filter((tick) => !previous.has(tick.id));
          setPageAnnouncement(added.length ? t("feed.loaded_older", { count: added.length }) : t("feed.no_more"));
          if (moveFocus) {
            queueMicrotask(() => {
              const target = added.length ? document.getElementById(`history-tick-${added[0].id}`) : document.getElementById("history-heading");
              if (loadSession === sessionGeneration()) (target ?? refs.loadMoreButton)?.focus({ preventScroll: true });
            });
          }
        }
      });
    } catch (cause) {
      if (request !== feedRequest || !currentSession(loadSession)) return;
      if (isDashboardFailure(cause, "unauthorized")) {
        invalidate();
      } else if (kind === "older" && isDashboardFailure(cause, "conflict")) {
        void loadFeed("first");
      } else if (kind !== "active") {
        if (kind === "first") {
          retryFirstSnapshot = true;
          // Rows kept from the previous filters no longer match; don't present them as results.
          if (filtersStale) { filtersStale = false; setFeed(emptyFeed()); }
        }
        setFeedError(kind);
      } else {
        showError(localizedError(language(), cause));
      }
    } finally {
      if (request === feedRequest) {
        feedRequest = undefined;
        setPendingFeed(undefined);
        if (catchUpAfterRequest) {
          catchUpAfterRequest = false;
          if (streamConnected) void loadFeed("first", true);
        }
      }
    }
  }

  function applyFilters(next: FeedFilters) {
    clearHistorySelection(true);
    batch(() => {
      setFilters(next);
      // Keep the current rows on screen until the filtered snapshot replaces them.
      filtersStale = feedReady();
      void loadFeed("first");
    });
  }


  createEffect(on(() => account()?.time_zone, (zone) => {
    if (zone && authenticated() && (filters().from || filters().to)) applyFilters(filters());
  }, { defer: true }));


  function refreshFeedIfIdle() {
    if (feedRequest) return;
    const refreshActive = feedReady() && streamConnected && !retryFirstSnapshot;
    void loadFeed(refreshActive ? "active" : "first");
  }

  function startFeed() {
    const disconnect = startFeedConnection(repository.subscribe, {
      loadInitial: () => loadFeed("first"),
      setConnected: (connected) => { streamConnected = connected; setLive(connected); },
      reconcile: (firstConnection, revision) => {
        if (revision !== undefined) {
          observeHistoryRevision(revision);
          return;
        }
        if (firstConnection && feedRequest) {
          catchUpAfterRequest = true;
          return;
        }
        catchUpAfterRequest = false;
        void loadFeed("first", firstConnection);
      },
      receive: applyLiveTick,
    });
    return () => {
      disconnect();
      streamConnected = false;
      setLive(false);
      catchUpAfterRequest = false;
      retryFirstSnapshot = false;
      minimumHistoryRevision = 0;
      history.reset();
      setLoadedAt(undefined);
      setAnswering("");
      if (retryTimer !== undefined) window.clearTimeout(retryTimer);
      setRetrying(false);
      feedRequest?.abort.abort();
      feedRequest = undefined;
      batch(() => {
        setFeed(emptyFeed());
        setFilters(emptyFeedFilters());
        setPendingFeed(undefined);
        setFeedError(undefined);
        setPageAnnouncement("");
      });
    };
  }

  async function acknowledge(runID: string) {
    setError("");
    const epoch = sessionGeneration();
    try {
      const tick = await repository.acknowledge(runID);
      if (!currentSession(epoch)) return;
      notify.success(t("notifications.acknowledged"));
      applyLiveTick(tick);
    } catch (cause) {
      if (!currentSession(epoch)) return;
      showError(localizedError(language(), cause));
    }
  }

  async function answerDecision(id: string, optionID: string) {
    setAnswering(id);
    setError("");
    const epoch = sessionGeneration();
    try {
      const decision = await repository.answer(id, optionID);
      if (!currentSession(epoch)) return;
      notify.success(t("notifications.decision_saved"));
      applyLiveTick(decision);
    } catch (cause) {
      if (!currentSession(epoch)) return;
      showError(localizedError(language(), cause));
      await loadFeed("first");
    } finally {
      if (currentSession(epoch)) setAnswering("");
    }
  }

  return {
    feed, items, historyByID, active, decisions,
    feedReady, feedError, pendingFeed, pageAnnouncement, slowFeed,
    feedViews, setFeedView, feedView, showView, RUNNING_PREVIEW_PHONE,
    showAllRunning, setShowAllRunning, showAllDecisions, setShowAllDecisions, search,
    setSearch, shownDecisions, shownActive, shownItems, visibleRunning,
    liveState, retrying, retryFeed, loadedAt, answering,
    locale, feedTimeZone, date, shownDayStarts, now,
    ago, deadlineText, timeLeft, deadlineTone, clockTime,
    filterProps, loadFeed, startFeed, refreshFeedIfIdle, acknowledge,
    answerDecision, historyReady, history, refs,
    RUNNING_PREVIEW, filters, applyFilters,
    setFeedElement: (element: HTMLDivElement) => { feedElement = element; },
  };
}
