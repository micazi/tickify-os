import { createMemo, For, Show } from "solid-js";
import Activity from "lucide-solid/icons/activity";
import Check from "lucide-solid/icons/check";
import X from "lucide-solid/icons/x";
import { feedDayLabel } from "./format";
import { hasFeedFilters } from "./FeedFilters";
import { progressDescription, childProgressDescription, childProgressPercent, progressStatus } from "./progress";
import { Button } from "@/presentation/components/ui/button";
import { Card } from "@/presentation/components/ui/card";
import { Checkbox, CheckboxLabel } from "@/presentation/components/ui/checkbox";
import { Progress } from "@/presentation/components/ui/progress";
import { Accordion, AccordionItem, AccordionTrigger, AccordionContent } from "@/presentation/components/ui/accordion";
import { AlertDialog, AlertDialogContent, AlertDialogHeader, AlertDialogTitle, AlertDialogDescription, AlertDialogFooter, AlertDialogCancel } from "@/presentation/components/ui/alert-dialog";
import { Spinner } from "@/presentation/components/ui/spinner";

import type { Tick } from "../../domain/models";
import type { createFeedController } from "./feed-controller";
import type { DashboardFeedback } from "../shell/feedback";
import { PriorityText, safeWebLink, TopicBadges } from "./tick-display";
import type { HistorySelector } from "../../domain/feed/repository";

export function HistorySection(props: { controller: ReturnType<typeof createFeedController>; t: DashboardFeedback["t"]; openTickers: () => void }) {
  const { t } = props;
  const {
    feed, items, historyByID, active, decisions,
    feedError, pendingFeed, pageAnnouncement, search, shownItems,
    locale, feedTimeZone, date, shownDayStarts, now,
    ago, clockTime, loadFeed, historyReady,
    refs, filters,
  } = props.controller;
  const {
    selectingHistory, setSelectingHistory, selectedHistory, allHistory, excludedHistory,
    historyPicked, allHistoryCount, confirmHistory, setConfirmHistory, historyPreviewing,
    historyDeleting, historyError, clearHistorySelection, toggleHistoryTick, previewHistory,
    deleteHistory,
  } = props.controller.history;
  return (
  <section class="tickify-feed-section" aria-labelledby="history-heading">
    <div class="tickify-zone-head">
      <h2 ref={(element) => { refs.historyHeading = element; }} id="history-heading" tabIndex={-1} class="tickify-section-heading">{t("feed.recent_activity")}</h2>
      <Show when={items().length > 0 || selectingHistory()}>
        <Button ref={(element) => { refs.historySelectButton = element; }} type="button" variant="link" size="xs" class="tickify-zone-link" aria-expanded={selectingHistory()}
          disabled={(!selectingHistory() && !historyReady()) || historyDeleting()}
          onClick={() => selectingHistory() ? clearHistorySelection(true) : setSelectingHistory(true)}>
          {t(selectingHistory() ? "common.cancel" : "history.select")}
        </Button>
      </Show>
    </div>
    <Show when={selectingHistory()}>
      <div class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-card px-3 py-2">
        <p class="text-sm" role="status">
          {t(allHistory() && excludedHistory().length === 0 ? (hasFeedFilters(filters()) ? "history.matching" : "history.all") : "history.selected",
            { count: allHistory() ? allHistoryCount() : selectedHistory().length })}
        </p>
        <div class="flex flex-wrap gap-2">
          <Show when={!allHistory()}>
            <Button type="button" variant="ghost" size="sm"
              disabled={!historyReady() || !feed().filterKey || items().length === 0 || historyPreviewing() || historyDeleting()}
              onClick={() => void previewHistory({ ...filters(), all: true, filter_key: feed().filterKey }, false)}>
              {t("history.select_all")}
            </Button>
          </Show>
          <Button type="button" variant="ghost" size="sm"
            disabled={(!allHistory() && selectedHistory().length === 0 && !historyPreviewing()) || historyDeleting()}
            onClick={() => {
              clearHistorySelection();
              queueMicrotask(() => refs.historySelectButton?.focus());
            }}>{t("history.clear")}</Button>
          <Button ref={(element) => { refs.historyDeleteButton = element; }} type="button" variant="destructive" size="sm"
            disabled={!historyReady() || historyPreviewing() || historyDeleting() || (allHistory() ? allHistoryCount() === 0 : selectedHistory().length === 0)}
            onClick={() => {
              const prepared = allHistory();
              const excluded = excludedHistory();
              // Exclusions change the selection, so they need a fresh signed preview.
              if (prepared && excluded.length) void previewHistory({ ...prepared.selector, exclude_ids: excluded } as HistorySelector, true);
              else if (prepared) setConfirmHistory(prepared);
              else void previewHistory({ ids: selectedHistory() }, true);
            }}>{t("history.delete")}</Button>
        </div>
      </div>
    </Show>
    <Show when={historyPreviewing()}><p class="text-sm tickify-muted" role="status">{t("history.previewing")}</p></Show>
    <Show when={historyError()}><p class="text-sm text-destructive" role="alert">{historyError()}</p></Show>
    <AlertDialog open={!!confirmHistory()} onOpenChange={(open) => {
      if (!open && !historyDeleting()) setConfirmHistory(undefined);
    }}>
      <AlertDialogContent onEscapeKeyDown={(event) => {
        if (historyDeleting()) event.preventDefault();
      }} onCloseAutoFocus={(event) => {
        event.preventDefault();
        queueMicrotask(() => {
          if (selectingHistory() && refs.historyDeleteButton?.isConnected && !refs.historyDeleteButton.disabled) refs.historyDeleteButton.focus();
          else if (refs.historySelectButton?.isConnected && !refs.historySelectButton.disabled) refs.historySelectButton.focus();
          else refs.historyHeading?.focus();
        });
      }}>
        <AlertDialogHeader>
          <AlertDialogTitle>{t(confirmHistory()?.count === 1 ? "history.confirm_one" : "history.confirm_many", { count: confirmHistory()?.count ?? 0 })}</AlertDialogTitle>
          <AlertDialogDescription>{t("all" in (confirmHistory()?.selector ?? {}) ?
            (hasFeedFilters(filters()) ? "history.confirm_matching" : "history.confirm_all") : "history.confirm_selected")}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={historyDeleting()}>{t("common.cancel")}</AlertDialogCancel>
          <Button type="button" variant="destructive" class="tickify-danger" disabled={historyDeleting()} onClick={() => {
            const prepared = confirmHistory();
            if (prepared) void deleteHistory(prepared);
          }}>{t(historyDeleting() ? "history.deleting" : "history.delete")}</Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
    <Show when={shownItems().length > 0} fallback={
        <Show when={active().length === 0 && decisions().length === 0 && !search().trim()} fallback={<p class="tickify-zone-empty">{t(search().trim() ? "feed.no_search_results" : "feed.no_history")}</p>}>
          <Card class="tickify-empty items-center px-6 py-16 text-center">
            <Show when={hasFeedFilters(filters())} fallback={
              <>
                <h3 class="font-display text-lg font-semibold">{t("feed.no_ticks")}</h3>
                <p class="mt-2 text-sm tickify-muted">{t("feed.no_ticks_help")}</p>
                <Button class="mt-5" onClick={props.openTickers}>{t("feed.create_ticker")}</Button>
              </>
            }>
              <h3 class="font-display text-lg font-semibold">{t("feed.no_filtered_ticks")}</h3>
            </Show>
          </Card>
        </Show>
      }>
    <Accordion multiple collapsible class="tickify-list" data-picking={selectingHistory() ? "" : undefined}>
      <For each={shownItems().map((item) => item.id)}>{(id) => {
      const item = createMemo<Tick>((previous) => historyByID().get(id) ?? previous, historyByID().get(id)!);
      const state = () => item().type === "notification" ? "note" : item().type === "decision" ? "decision"
        : item().progress?.status === "failed" ? "failed" : item().progress?.status === "completed" ? "done" : "job";
      const summary = () => item().type === "notification" ? item().message
        : item().type === "decision" ? `${t(`status.${item().decision?.status}`)} · ${item().decision?.options.find((option) => option.id === item().decision?.selected_option)?.label ?? t("decision.no_selection")}`
        : [t(`status.${progressStatus(item())}`), progressDescription(item()), item().message].filter(Boolean).join(" · ");
      return <>
      <Show when={shownDayStarts().get(id)}>{(day) => <h3 class="tickify-day-heading">{feedDayLabel(day(), now(), feedTimeZone(), locale())}</h3>}</Show>
      <AccordionItem value={id} class="tickify-row-item">
        <Show when={selectingHistory()}>
          <Checkbox class="tickify-row-pick" checked={historyPicked(id)}
            disabled={historyPreviewing() || historyDeleting()} onChange={(checked) => toggleHistoryTick(id, checked)}>
            <CheckboxLabel class="sr-only">{t("history.select_named", { title: item().title })}</CheckboxLabel>
          </Checkbox>
        </Show>
        <AccordionTrigger id={`history-tick-${id}`} class="tickify-row" data-kind="history">
          <span class="tickify-mark" data-state={state()} aria-hidden="true">{state() === "note" ? <span class="tickify-mark-dot" /> : state() === "decision" ? "?" : state() === "failed" ? <X /> : state() === "done" ? <Check /> : <Activity />}</span>
          <span class="tickify-row-line">
            <span class="tickify-row-head"><span class="tickify-row-name">{item().title}</span><PriorityText priority={item().priority} t={t} /></span>
            <span class="tickify-row-text">{summary()}</span>
          </span>
          <time class="tickify-row-time" dateTime={item().created_at} title={`${ago(item().created_at)} · ${date(item().created_at)}`}>{clockTime(item().created_at)}</time>
        </AccordionTrigger>
        <AccordionContent class="tickify-row-detail">
          <Show when={item().message}><p class="whitespace-pre-wrap">{item().message}</p></Show>
          <Show when={safeWebLink(item().image_url)}>{(url) => <img src={url()} alt="" loading="lazy" referrerPolicy="no-referrer" class="max-h-48 max-w-full rounded-lg object-contain" />}</Show>
          <Show when={item().type === "progress"}><p class="tickify-row-facts"><span dir="ltr">{item().progress?.external_id}</span> · {t(`status.${progressStatus(item())}`)} · {progressDescription(item())}</p></Show>
          <Show when={item().progress?.children?.length}>
            <ul class="tickify-steps" aria-label={t("feed.steps", { count: item().progress?.children?.length ?? 0 })}>
              <For each={item().progress?.children}>{(child) => <li><span class="tickify-step-name"><span class="truncate">{child.title}</span><PriorityText priority={child.priority} t={t} /></span><Progress value={childProgressPercent(child)} aria-label={t("feed.progress", { title: child.title })} class="tickify-step-bar" /><span class="tickify-row-pct">{childProgressDescription(child, t)}</span><Show when={child.message}><span class="tickify-step-note">{child.message}</span></Show></li>}</For>
            </ul>
          </Show>
          <Show when={item().type === "decision"}><p class="tickify-row-facts">{t(`status.${item().decision?.status}`)} · {item().decision?.options.find((option) => option.id === item().decision?.selected_option)?.label ?? t("decision.no_selection")} · {t(`decision.reason.${item().decision?.resolution_reason}`)} · {item().decision?.resolved_by} · {date(item().decision?.resolved_at)}</p></Show>
          <p class="tickify-row-facts">{item().ticker_name} · <time dateTime={item().created_at}>{date(item().created_at)}</time></p>
          <Show when={item().topics?.length}><div class="flex flex-wrap gap-1"><TopicBadges topics={item().topics} /></div></Show>
          <Show when={safeWebLink(item().url)}>{(link) => <Button as="a" variant="link" class="h-auto self-start p-0" href={link()} target="_blank" rel="noopener noreferrer">{t("feed.open_link")}</Button>}</Show>
        </AccordionContent>
      </AccordionItem>
      </>;
    }}</For>
    <Show when={feed().nextCursor}>
      <Button ref={(element) => { refs.loadMoreButton = element; }} type="button" variant="ghost" class="tickify-list-more" aria-disabled={pendingFeed() === "older" || pendingFeed() === "first" || pendingFeed() === "catch-up"} onClick={() => void loadFeed("older")}>
        <Show when={pendingFeed() === "older"}><Spinner class="text-primary motion-reduce:animate-none" role="presentation" aria-hidden="true" /></Show>
        {t(pendingFeed() === "older" ? "feed.loading_older" : feedError() === "older" ? "feed.retry" : "feed.load_older")}
      </Button>
    </Show>
    </Accordion>
    </Show>
    <p class="sr-only" role="status">{pendingFeed() === "older" ? t("feed.loading_older") : pageAnnouncement()}</p>
    <Show when={feedError() === "older"}>
      <p class="text-sm text-destructive" role="alert">{t("feed.older_error")}</p>
    </Show>
  </section>
  );
}
