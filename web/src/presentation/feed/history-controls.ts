import { batch, createSignal } from "solid-js";
import type { FeedLoad } from "../../domain/feed/state";

import { isDashboardFailure } from "../../domain/failure.ts";
import type { FeedRepository, HistorySelector, PreparedHistory } from "../../domain/feed/repository";
import type { DashboardFeedback } from "../shell/feedback";

type HistoryControlsOptions = {
  historyReady: () => boolean;
  sessionGeneration: () => number;
  invalidate: () => void;
  loadFeed: (kind: FeedLoad) => Promise<void>;
  observeHistoryRevision: (revision: number) => void;
  notifySuccess: (message: string) => void;
  t: DashboardFeedback["t"];
};

export function createHistoryControls(repository: FeedRepository, controls: HistoryControlsOptions) {
  const { historyReady, invalidate, loadFeed, observeHistoryRevision, notifySuccess, t } = controls;
  const refs: {
    historyDeleteButton?: HTMLButtonElement;
    historySelectButton?: HTMLButtonElement;
    historyHeading?: HTMLHeadingElement;
    loadMoreButton?: HTMLButtonElement;
  } = {};

  const [selectingHistory, setSelectingHistory] = createSignal(false);
  const [selectedHistory, setSelectedHistory] = createSignal<string[]>([]);
  const [allHistory, setAllHistory] = createSignal<PreparedHistory>();
  // After "Select all", rows unticked by hand are kept out of the deletion.
  const [excludedHistory, setExcludedHistory] = createSignal<string[]>([]);
  const historyPicked = (id: string) => allHistory() ? !excludedHistory().includes(id) : selectedHistory().includes(id);
  const allHistoryCount = () => Math.max(0, (allHistory()?.count ?? 0) - excludedHistory().length);
  const [confirmHistory, setConfirmHistory] = createSignal<PreparedHistory>();
  const [historyPreviewing, setHistoryPreviewing] = createSignal(false);
  const [historyDeleting, setHistoryDeleting] = createSignal(false);
  const [historyError, setHistoryError] = createSignal("");
  let historyPreviewRequest: AbortController | undefined;
  function clearHistorySelection(exit = false) {
    historyPreviewRequest?.abort();
    historyPreviewRequest = undefined;
    batch(() => {
      if (exit) setSelectingHistory(false);
      setSelectedHistory([]);
      setAllHistory(undefined);
      setExcludedHistory([]);
      setConfirmHistory(undefined);
      setHistoryPreviewing(false);
      setHistoryError("");
    });
  }

  function toggleHistoryTick(id: string, checked: boolean) {
    if (allHistory()) {
      if (!checked && excludedHistory().length >= 1000) {
        setHistoryError(t("history.selection_limit"));
        return;
      }
      setHistoryError("");
      setExcludedHistory((ids) => checked ? ids.filter((excluded) => excluded !== id) : [...ids, id]);
      return;
    }
    if (checked && selectedHistory().length >= 1000) {
      setHistoryError(t("history.selection_limit"));
      return;
    }
    setHistoryError("");
    setSelectedHistory((ids) => checked ? [...ids, id] : ids.filter((selected) => selected !== id));
  }

  async function previewHistory(selector: HistorySelector, confirm: boolean) {
    if (!historyReady() || historyPreviewRequest || historyDeleting()) return;
    const epoch = controls.sessionGeneration();
    const request = new AbortController();
    historyPreviewRequest = request;
    setHistoryPreviewing(true);
    setHistoryError("");
    try {
      const preview = await repository.previewHistory(selector, request.signal);
      if (historyPreviewRequest !== request || epoch !== controls.sessionGeneration()) return;
      if (!preview.confirmation) {
        setHistoryError(t("history.none"));
        return;
      }
      const prepared = { selector, count: preview.count, confirmation: preview.confirmation };
      if (confirm) setConfirmHistory(prepared);
      else {
        setSelectedHistory([]);
        setAllHistory(prepared);
        queueMicrotask(() => { if (epoch === controls.sessionGeneration()) refs.historyDeleteButton?.focus(); });
      }
    } catch (cause) {
      if (historyPreviewRequest !== request || epoch !== controls.sessionGeneration()) return;
      if (isDashboardFailure(cause, "unauthorized")) {
        invalidate();
      } else if (isDashboardFailure(cause, "conflict")) {
        clearHistorySelection();
        setHistoryError(t("history.changed"));
        void loadFeed("first");
      } else {
        setHistoryError(t("history.preview_error"));
      }
    } finally {
      if (historyPreviewRequest === request) {
        historyPreviewRequest = undefined;
        setHistoryPreviewing(false);
      }
    }
  }

  async function deleteHistory(prepared: PreparedHistory) {
    if (historyDeleting()) return;
    const session = controls.sessionGeneration();
    setHistoryDeleting(true);
    try {
      const result = await repository.deleteHistory(prepared);
      if (session !== controls.sessionGeneration()) return;
      clearHistorySelection(true);
      observeHistoryRevision(result.history_revision);
      notifySuccess(t(result.count === 1 ? "history.deleted_one" : "history.deleted_many", { count: result.count }));
      queueMicrotask(() => {
        if (session === controls.sessionGeneration()) (refs.historySelectButton?.isConnected ? refs.historySelectButton : refs.historyHeading)?.focus();
      });
    } catch (cause) {
      if (session !== controls.sessionGeneration()) return;
      clearHistorySelection();
      if (isDashboardFailure(cause, "unauthorized")) {
        invalidate();
      } else {
        setHistoryError(t(isDashboardFailure(cause, "conflict") ? "history.changed" : "history.delete_error"));
        void loadFeed("first");
      }
    } finally {
      if (session === controls.sessionGeneration()) setHistoryDeleting(false);
    }
  }

  function reset() {
    clearHistorySelection(true);
    setHistoryDeleting(false);
  }

  return {
    selectingHistory, setSelectingHistory, selectedHistory, allHistory, excludedHistory,
    historyPicked, allHistoryCount, confirmHistory, setConfirmHistory, historyPreviewing,
    historyDeleting, historyError, setHistoryError, clearHistorySelection, toggleHistoryTick,
    previewHistory, deleteHistory, reset, refs,
  };
}
