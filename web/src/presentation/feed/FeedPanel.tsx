import { createMemo, For, Show } from "solid-js";
import X from "lucide-solid/icons/x";
import { relativeTime } from "./format";
import { FeedFilterBar, FeedFilterChips } from "./FeedFilters";
import { progressDescription, childProgressDescription, childProgressPercent, progressCounts, progressPercent, progressStatus } from "./progress";
import { Button } from "@/presentation/components/ui/button";
import { Card } from "@/presentation/components/ui/card";
import { Progress } from "@/presentation/components/ui/progress";
import { Accordion, AccordionItem, AccordionTrigger, AccordionContent } from "@/presentation/components/ui/accordion";
import { Spinner } from "@/presentation/components/ui/spinner";
import { ToggleGroup, ToggleGroupItem } from "@/presentation/components/ui/toggle-group";

import type { Tick } from "../../domain/models";
import type { createFeedController } from "./feed-controller";
import type { DashboardFeedback } from "../shell/feedback";
import { PriorityText, safeWebLink, TopicBadges } from "./tick-display";
import { HistorySection } from "./HistorySection";

export function FeedPanel(props: { controller: ReturnType<typeof createFeedController>; t: DashboardFeedback["t"]; openTickers: () => void }) {
  const { t } = props;
  const {
    RUNNING_PREVIEW,
    active, decisions, feedReady, feedError,
    slowFeed, feedViews, setFeedView, feedView, showView,
    RUNNING_PREVIEW_PHONE, showAllRunning, setShowAllRunning, showAllDecisions, setShowAllDecisions,
    search, setSearch, shownDecisions, shownActive, visibleRunning,
    retrying, retryFeed, loadedAt, answering, locale,
    date, now, ago, deadlineText, timeLeft,
    deadlineTone, clockTime, filterProps, acknowledge, answerDecision,
    setFeedElement,
  } = props.controller;
  // Rows show the long form on wide screens and the narrow one ("12 min. ago") on phones.
  const rowTime = (value?: string | null) => <><span class="tickify-time-long">{ago(value)}</span><span class="tickify-time-short">{relativeTime(value, now(), locale(), "narrow")}</span></>;
  return (
  <div class="tickify-feed" ref={setFeedElement} data-busy={slowFeed() && feedReady() ? "" : undefined} aria-busy={slowFeed() ? "true" : undefined}>
    <div class="tickify-feed-toolbar">
      <ToggleGroup class="tickify-view-switch" value={feedView()} onChange={(value: string | null) => { if (value) setFeedView(value as ReturnType<typeof feedView>); }} aria-label={t("feed.view")}>
        <For each={feedViews}>{(choice) => (
          <ToggleGroupItem value={choice} class="tickify-view-option">
            <Show when={choice === "decisions"} fallback={t(`feed.view_${choice}`)}>
              <span class="tickify-wide-only">{t("feed.view_decisions")}</span><span class="tickify-phone-only">{t("feed.view_decisions_short")}</span>
            </Show>
            <Show when={choice === "decisions" ? decisions().length : choice === "running" ? active().length : 0}>{(count) => <span class="tickify-view-count">{count()}</span>}</Show>
          </ToggleGroupItem>
        )}</For>
      </ToggleGroup>
      <FeedFilterBar {...filterProps()} search={search()} onSearch={setSearch} />
    </div>
    <FeedFilterChips {...filterProps()} search={search()} onSearch={setSearch} />
    <Show when={slowFeed() && !feedReady() && !feedError()}>
      <div class="tickify-feed-loading flex justify-center py-4" role="status">
        <Spinner class="size-6 text-primary motion-reduce:animate-none" role="presentation" aria-hidden="true" />
        <span class="sr-only">{t("feed.loading")}</span>
      </div>
    </Show>
    <Show when={feedError() === "first"}>
      <div class="tickify-inline-error" role="alert">
        <span class="tickify-inline-error-dot" aria-hidden="true" />
        <span class="min-w-0">{t("feed.load_error")} <Show when={feedReady() && loadedAt()}>{(at) => <span class="tickify-muted">{t("feed.showing_since", { time: clockTime(new Date(at()).toISOString()) })}</span>}</Show></span>
        <Button type="button" variant="outline" size="sm" class="tickify-retry" aria-disabled={retrying() || undefined} onClick={() => void retryFeed()}>
          <Show when={retrying()}><Spinner class="motion-reduce:animate-none" role="presentation" aria-hidden="true" /></Show>
          {t(retrying() ? "feed.retrying" : "feed.retry")}
        </Button>
      </div>
    </Show>
    <Show when={showView("decisions") && (shownDecisions().length > 0 || (feedView() === "decisions" && feedReady()))}>
      <section class="tickify-feed-section" aria-labelledby="decisions-heading">
        <div class="tickify-zone-head"><h2 id="decisions-heading" class="tickify-section-heading">{t("feed.awaiting_decisions")} <span>{shownDecisions().length}</span></h2></div>
        <Show when={shownDecisions().length} fallback={<p class="tickify-zone-empty">{t("feed.no_decisions")}</p>}>
        <div class="tickify-decision-grid" data-collapsed={showAllDecisions() ? undefined : ""}>
        <For each={shownDecisions()}>{(item) => <Card class="tickify-decision-card">
          <div class="tickify-decision-top">
            <span class="tickify-mark" data-state="decision" aria-hidden="true">?</span>
            <span class="min-w-0 truncate">{item.ticker_name}</span>
            <PriorityText priority={item.priority} t={t} />
            <time class="tickify-due" data-tone={deadlineTone(item)} dateTime={item.decision?.deadline_at} title={`${deadlineText(item)} · ${date(item.decision?.deadline_at)}`}>{timeLeft(item)}</time>
          </div>
          <h3 class="tickify-decision-title">{item.title}</h3>
          <Show when={safeWebLink(item.image_url)}>{(url) => <img src={url()} alt="" loading="lazy" referrerPolicy="no-referrer" class="max-h-40 max-w-full rounded-lg object-contain" />}</Show>
          <Show when={item.message}><p class="tickify-decision-message">{item.message}</p></Show>
          <div class="tickify-decision-options"><For each={item.decision?.options}>{(option) => {
            const isDefault = () => option.id === item.decision?.default_option;
            return <Button type="button" disabled={answering() === item.id} variant="outline" size="sm" class={isDefault() ? "tickify-option-default" : ""} title={isDefault() ? deadlineText(item) : undefined} onClick={() => void answerDecision(item.id, option.id)}>{option.label}<Show when={isDefault()}><span class="sr-only"> ({t("feed.default")})</span></Show></Button>;
          }}</For></div>
        </Card>}</For>
        </div>
        <Show when={shownDecisions().length > 1}>
          <Button type="button" variant="link" size="xs" class="tickify-phone-only tickify-zone-link self-center" aria-expanded={showAllDecisions()} onClick={() => setShowAllDecisions(!showAllDecisions())}>{showAllDecisions() ? t("feed.show_fewer") : t("feed.more", { count: shownDecisions().length - 1 })}</Button>
        </Show>
        </Show>
      </section>
    </Show>
    <Show when={showView("running") && (shownActive().length > 0 || (feedView() === "running" && feedReady()))}>
      <section class="tickify-feed-section" aria-labelledby="running-heading">
        <div class="tickify-zone-head">
          <h2 id="running-heading" class="tickify-section-heading">{t("feed.active_jobs")} <span>{shownActive().length}</span></h2>
          <Show when={feedView() === "all" && shownActive().length > RUNNING_PREVIEW_PHONE}>
            <Button type="button" size="xs" variant="link" class="tickify-zone-link tickify-running-toggle" data-many={shownActive().length > RUNNING_PREVIEW ? "" : undefined} aria-expanded={showAllRunning()} onClick={() => setShowAllRunning(!showAllRunning())}>{showAllRunning() ? t("feed.show_fewer") : t("feed.show_all", { count: shownActive().length })}</Button>
          </Show>
        </div>
        <Show when={shownActive().length} fallback={<p class="tickify-zone-empty">{t("feed.no_running")}</p>}>
        <Accordion multiple collapsible class="tickify-list" data-preview={feedView() === "all" && !showAllRunning() ? "" : undefined}>
        <For each={visibleRunning().map((job) => job.id)}>{(id) => {
          const item = createMemo<Tick>((previous) => active().find((job) => job.id === id) ?? previous, active().find((job) => job.id === id)!);
          const failed = () => item().progress?.status === "failed";
          return <AccordionItem value={id} class="tickify-row-item">
            <AccordionTrigger class="tickify-row" data-kind="job">
              <span class="tickify-mark" data-state={failed() ? "failed" : "running"} aria-hidden="true"><Show when={failed()} fallback={<Spinner class="motion-reduce:animate-none" role="presentation" />}><X /></Show></span>
              <span class="tickify-row-main">
                <span class="tickify-row-title"><span class="truncate">{item().title}</span><PriorityText priority={item().priority} t={t} /></span>
                <span class="tickify-row-sub">{[item().ticker_name, failed() ? t("status.failed") : "", progressCounts(item()), item().message].filter(Boolean).join(" · ")}</span>
              </span>
              <span class="tickify-row-bar" data-state={failed() ? "failed" : "running"}><Progress value={item().progress?.percentage ?? 0} aria-hidden="true" class="w-full" /></span>
              <span class="tickify-row-pct">{progressPercent(item())}</span>
              <Show when={!failed()} fallback={<span class="tickify-row-time" aria-hidden="true" />}>
                <time class="tickify-row-time" dateTime={item().updated_at} title={date(item().updated_at)}>{rowTime(item().updated_at)}</time>
              </Show>
            </AccordionTrigger>
            <Show when={failed()}><Button type="button" variant="outline" size="xs" class="tickify-row-action" onClick={() => void acknowledge(item().id)}>{t("feed.acknowledge")}</Button></Show>
            <AccordionContent class="tickify-row-detail">
              <Show when={item().message}><p class="whitespace-pre-wrap">{item().message}</p></Show>
              <Show when={safeWebLink(item().image_url)}>{(url) => <img src={url()} alt="" loading="lazy" referrerPolicy="no-referrer" class="max-h-48 max-w-full rounded-lg object-contain" />}</Show>
              <p class="tickify-row-facts">{item().ticker_name} · <span dir="ltr">{item().progress?.external_id}</span> · {t(`status.${progressStatus(item())}`)} · {progressDescription(item())} · <time dateTime={item().updated_at}>{date(item().updated_at)}</time></p>
              <Show when={item().progress?.children?.length}>
                <ul class="tickify-steps" aria-label={t("feed.steps", { count: item().progress?.children?.length ?? 0 })}>
                  <For each={item().progress?.children?.map((child) => child.id)}>{(childID) => {
                    const child = createMemo(() => item().progress?.children!.find((job) => job.id === childID)!);
                    return <li><span class="tickify-step-name"><span class="truncate">{child().title}</span><PriorityText priority={child().priority} t={t} /></span><Progress value={childProgressPercent(child())} aria-label={t("feed.progress", { title: child().title })} class="tickify-step-bar" /><span class="tickify-row-pct">{childProgressDescription(child(), t)}</span><Show when={child().message}><span class="tickify-step-note">{child().message}</span></Show></li>;
                  }}</For>
                </ul>
              </Show>
              <Show when={item().topics?.length}><div class="flex flex-wrap gap-1"><TopicBadges topics={item().topics} /></div></Show>
              <Show when={safeWebLink(item().url)}>{(link) => <Button as="a" variant="link" class="h-auto self-start p-0" href={link()} target="_blank" rel="noopener noreferrer">{t("feed.open_link")}</Button>}</Show>
            </AccordionContent>
          </AccordionItem>;
        }}</For>
        </Accordion>
        </Show>
      </section>
    </Show>
    <Show when={feedReady() && showView("history")}>
      <HistorySection controller={props.controller} t={t} openTickers={props.openTickers} />
    </Show>
  </div>
  );
}
