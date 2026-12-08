import { TopicBadges } from "../feed/tick-display";
import { createSignal, For, Show } from "solid-js";
import { notify } from "../notifications";
import Copy from "lucide-solid/icons/copy";
import Plus from "lucide-solid/icons/plus";
import Ban from "lucide-solid/icons/ban";
import { FeedFilterCombobox } from "../feed/FeedFilterCombobox";
import { TickerFilterBar, TickerFilterChips, TickerFilterSheet } from "./TickerFilters";
import { emptyTickerFilters, filterTickers, hasTickerFilters } from "./filters";
import { curlExample } from "../admin/display";
import type { TickType } from "@/domain/models";
import { localizedError } from "../i18n";
import { Button } from "@/presentation/components/ui/button";
import { Badge } from "@/presentation/components/ui/badge";
import { Input } from "@/presentation/components/ui/input";
import { Field, FieldLabel, FieldDescription, FieldSet, FieldLegend } from "@/presentation/components/ui/field";
import { Checkbox, CheckboxLabel } from "@/presentation/components/ui/checkbox";
import { Alert, AlertDescription } from "@/presentation/components/ui/alert";
import { AlertDialog, AlertDialogTrigger, AlertDialogContent, AlertDialogHeader, AlertDialogTitle, AlertDialogDescription, AlertDialogFooter, AlertDialogCancel, AlertDialogAction } from "@/presentation/components/ui/alert-dialog";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/presentation/components/ui/dialog";
import { Textarea } from "@/presentation/components/ui/textarea";

import type { Ticker, Topic } from "../../domain/models";
import type { CatalogRepository, TopicScope } from "../../domain/catalog";
import type { DashboardFeedback } from "../shell/feedback";
import type { createSessionController } from "../shell/session";

const tickerTypeChoices = [
  { id: "notification", label: "tickers.notification" },
  { id: "progress", label: "tickers.progress" },
  { id: "decision", label: "tickers.decision" },
];


type Translate = (key: string, values?: Record<string, string | number>) => string;
const unrestrictedTopics = (): TopicScope => ({ topics_restricted: false, allowed_topics: [] });

function TopicRestriction(props: {
  scope: TopicScope;
  topics: Topic[];
  status: "loading" | "ready" | "error";
  mount?: HTMLElement;
  busy: boolean;
  t: Translate;
  onChange: (scope: TopicScope) => void;
  onRetry: () => void;
}) {
  const option = (name: string) => ({ value: name, label: name });
  return (
    <FieldSet disabled={props.busy} class="min-w-0 rounded-xl border border-border p-4">
      <FieldLegend>{props.t("tickers.topic_scope")}</FieldLegend>
      <Checkbox
        class="flex items-center gap-2"
        checked={props.scope.topics_restricted}
        onChange={(checked) => props.onChange({ topics_restricted: checked, allowed_topics: [] })}
      >
        <CheckboxLabel>{props.t("tickers.restrict_topics")}</CheckboxLabel>
      </Checkbox>
      <Show when={props.scope.topics_restricted}>
        <div class="mt-3 space-y-2">
          <FeedFilterCombobox
            id="ticker-allowed-topics"
            label={props.t("tickers.allowed_topics")}
            placeholder={props.t("topics.search")}
            options={props.topics.map(({ name }) => option(name))}
            selection={props.scope.allowed_topics.map(option)}
            limit={Math.max(200, props.topics.length)}
            mount={props.mount}
            empty={props.t(props.status === "loading" ? "topics.loading" : props.status === "error" ? "topics.load_error" : "topics.no_matches")}
            removeLabel={(label) => props.t("feed.filter_remove", { label })}
            onChange={(allowed_topics) => props.onChange({ topics_restricted: true, allowed_topics })}
          />
          <Show when={props.status === "error"}>
            <Button type="button" size="sm" variant="outline" onClick={props.onRetry}>{props.t("feed.retry")}</Button>
          </Show>
          <Show when={props.scope.allowed_topics.length === 0}>
            <p class="text-sm tickify-muted">{props.t("tickers.no_allowed_topics_help")}</p>
          </Show>
        </div>
      </Show>
    </FieldSet>
  );
}

type CatalogState = Pick<ReturnType<typeof createSessionController>, "setTickers" | "refreshTickers" | "refreshTopics" | "currentSession" | "sessionGeneration">;
type CatalogView = Pick<ReturnType<typeof createSessionController>, "topics" | "topicsStatus" | "tickers" | "system" | "refreshTopics">;
const tickerKinds = ["notification", "progress", "decision"];

export function createTickerControls(repository: CatalogRepository, catalog: CatalogState, feedback: DashboardFeedback) {
  const { setTickers, refreshTickers, refreshTopics, currentSession, sessionGeneration } = catalog;
  const { t, language, busy, setBusy, setError, showError } = feedback;
  const [tickerName, setTickerName] = createSignal("");
  const [allowedTypes, setAllowedTypes] = createSignal(["notification", "progress", "decision"]);
  const [createdKey, setCreatedKey] = createSignal("");
  const [createdTypes, setCreatedTypes] = createSignal<string[]>([]);
  const [tickerDescription, setTickerDescription] = createSignal("");
  const [tickerDialogOpen, setTickerDialogOpen] = createSignal(false);
  const [topicScope, setTopicScope] = createSignal(unrestrictedTopics());
  const [createdScope, setCreatedScope] = createSignal(unrestrictedTopics());
  const [editTicker, setEditTicker] = createSignal<Ticker>();
  const [topicDropdownMount, setTopicDropdownMount] = createSignal<HTMLElement>();
  const [curlKind, setCurlKind] = createSignal<TickType>("notification");
  const [editTickerTriggerID, setEditTickerTriggerID] = createSignal("");
  const [filters, setFilters] = createSignal(emptyTickerFilters());
  async function updateTickerTopics(event: SubmitEvent) {
    event.preventDefault();
    const ticker = editTicker();
    if (!ticker || busy()) return;
    setBusy(true);
    setError("");
    const epoch = sessionGeneration();
    try {
      const updated = await repository.updateTickerTopics(ticker.id, topicScope());
      if (!currentSession(epoch)) return;
      setTickers((list) => list.map((item) => item.id === updated.id ? updated : item));
      setEditTicker(undefined);
      notify.success(t("tickers.topics_saved"));
    } catch (cause) {
      if (!currentSession(epoch)) return;
      showError(localizedError(language(), cause));
      void refreshTopics();
    } finally {
      if (currentSession(epoch)) setBusy(false);
    }
  }

  async function addTicker(event: SubmitEvent) {
    event.preventDefault();
    if (allowedTypes().length === 0) { setError(t("tickers.choose_type")); notify.warning(t("tickers.choose_type")); return; }
    setBusy(true);
    setError("");
    const epoch = sessionGeneration();
    try {
      const submittedTypes = [...allowedTypes()];
      const submittedDescription = tickerDescription().trim();
      const submittedName = tickerName().trim();
      const ticker = await repository.createTicker({ name: submittedName, description: submittedDescription, allowed_types: submittedTypes, ...topicScope() });
      if (!currentSession(epoch)) return;
      setCreatedKey(ticker.key);
      notify.success(t("notifications.ticker_created"));
      setCreatedTypes(submittedTypes);
      setCreatedScope({ topics_restricted: ticker.topics_restricted, allowed_topics: ticker.allowed_topics });
      setCurlKind((submittedTypes[0] ?? "notification") as TickType);
      setTickerDescription("");
      setTickerDialogOpen(true);
      setTickerName("");
      setAllowedTypes(["notification", "progress", "decision"]);
      setBusy(false);
      requestAnimationFrame(() => document.getElementById("ticker-key-title")?.focus());
      await refreshTickers();
    } catch (cause) {
      if (!currentSession(epoch)) return;
      showError(localizedError(language(), cause));
    } finally {
      if (currentSession(epoch)) setBusy(false);
    }
  }

  function toggleTickerType(kind: string, checked: boolean) {
    setAllowedTypes((current) => checked ? [...current, kind] : current.filter((value) => value !== kind));
  }

  async function revokeTicker(id: string) {
    setError("");
    const epoch = sessionGeneration();
    try {
      await repository.revokeTicker(id);
      if (!currentSession(epoch)) return;
      notify.success(t("notifications.ticker_revoked"));
      const list = await repository.tickers();
      if (currentSession(epoch)) setTickers(list);
    } catch (cause) {
      if (!currentSession(epoch)) return;
      showError(localizedError(language(), cause));
    }
  }

  function openCreate() {
    setError("");
    setCreatedKey("");
    setTickerName("");
    setTickerDescription("");
    setTopicScope(unrestrictedTopics());
    setAllowedTypes(tickerKinds);
    setTickerDialogOpen(true);
  }

  function reset() {
    setCreatedKey("");
    setTickerDialogOpen(false);
    setEditTicker(undefined);
    setBusy(false);
    setTickerName("");
    setTickerDescription("");
    setTopicScope(unrestrictedTopics());
    setCreatedScope(unrestrictedTopics());
    setFilters(emptyTickerFilters());
  }

  return {
    tickerName, setTickerName, allowedTypes, setAllowedTypes, createdKey,
    setCreatedKey, createdTypes, tickerDescription, setTickerDescription, tickerDialogOpen,
    setTickerDialogOpen, topicScope, setTopicScope, createdScope, editTicker,
    setEditTicker, topicDropdownMount, setTopicDropdownMount, curlKind, setCurlKind,
    editTickerTriggerID, setEditTickerTriggerID, filters, setFilters,
    updateTickerTopics, addTicker, toggleTickerType,
    revokeTicker, openCreate, reset,
  };
}

export function TickerPanel(props: { controls: ReturnType<typeof createTickerControls>; catalog: CatalogView; feedback: DashboardFeedback }) {
  const {
    tickerName, setTickerName, allowedTypes, createdKey, setCreatedKey,
    createdTypes, tickerDescription, setTickerDescription, tickerDialogOpen, setTickerDialogOpen,
    topicScope, setTopicScope, createdScope, editTicker, setEditTicker,
    topicDropdownMount, setTopicDropdownMount, curlKind, setCurlKind, editTickerTriggerID,
    setEditTickerTriggerID, filters, setFilters, updateTickerTopics, addTicker, toggleTickerType, revokeTicker,
  } = props.controls;
  const { t, busy, error, copyText, setError } = props.feedback;
  const { topics, topicsStatus, tickers, system, refreshTopics } = props.catalog;
  const visibleTickers = () => filterTickers(tickers(), filters());
  return (
              <div class="space-y-6">
                <Dialog open={tickerDialogOpen()} onOpenChange={(open) => { if (!busy()) { setTickerDialogOpen(open); if (!open) setCreatedKey(""); } }}>
                <DialogContent ref={setTopicDropdownMount} onCloseAutoFocus={(event) => { event.preventDefault(); document.getElementById("add-ticker-trigger")?.focus(); }} onEscapeKeyDown={(event) => { if (busy()) event.preventDefault(); }} onPointerDownOutside={(event) => { if (busy()) event.preventDefault(); }} showCloseButton={false} class="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-2xl flex-col overflow-visible p-0">
                  <div class="min-h-0 overflow-y-auto overscroll-contain rounded-xl p-6">
                  <Show when={!createdKey()} fallback={<><DialogHeader class="mb-5"><DialogTitle id="ticker-key-title" tabIndex={-1}>{t("tickers.save_key")}</DialogTitle><DialogDescription>{t("tickers.curl_help")}</DialogDescription></DialogHeader><div class="rounded-lg border border-warning/40 bg-warning/10 p-4"><div class="flex flex-wrap items-center justify-between gap-3"><code class="min-w-0 flex-1 break-all text-sm" dir="ltr">{createdKey()}</code><Button type="button" variant="outline" size="sm" onClick={() => void copyText(createdKey())}><Copy class="size-4" />{t("common.copy")}</Button></div><Show when={createdScope().topics_restricted && !createdScope().allowed_topics.length}><p class="mt-3 text-sm">{t("tickers.no_allowed_topics_help")}</p></Show><Show when={system() && (!createdScope().topics_restricted || createdScope().allowed_topics.length)}><div class="mt-5"><h3 class="text-sm font-semibold text-foreground">{t("tickers.curl_title")}</h3><div class="mt-3 flex flex-wrap gap-2"><For each={createdTypes()}>{(kind) => <Button type="button" size="xs" variant={curlKind() === kind ? "default" : "ghost"} aria-pressed={curlKind() === kind} onClick={() => setCurlKind(kind as TickType)}>{t(tickerTypeChoices.find((choice) => choice.id === kind)?.label ?? kind)}</Button>}</For></div><pre class="mt-3 max-w-full overflow-x-auto whitespace-pre-wrap break-all rounded-lg bg-muted p-3 text-xs text-foreground" dir="ltr"><code>{curlExample(curlKind(), system()!.public_url, createdKey(), createdScope().allowed_topics)}</code></pre><Button type="button" variant="outline" size="sm" class="mt-2" onClick={() => void copyText(curlExample(curlKind(), system()!.public_url, createdKey(), createdScope().allowed_topics))}><Copy class="size-4" />{t("common.copy")}</Button></div></Show></div><DialogFooter class="mt-6 border-t border-border/60 pt-4 rtl:flex-row-reverse"><Button type="button" onClick={() => {setCreatedKey(""); setTickerDialogOpen(false); document.getElementById("add-ticker-trigger")?.focus();}}>{t("common.done")}</Button></DialogFooter></>}>
                  <DialogHeader class="mb-5"><DialogTitle>{t("tickers.add")}</DialogTitle><DialogDescription>{t("tickers.add_help")}</DialogDescription></DialogHeader><form class="space-y-5" onSubmit={addTicker}>
                    <Field><FieldLabel for="ticker-name">{t("tickers.name")}</FieldLabel><Input id="ticker-name" placeholder={t("tickers.name_placeholder")} value={tickerName()} onInput={(e) => setTickerName(e.currentTarget.value)} required disabled={busy()} /></Field>
                    <FieldSet disabled={busy()} class="rounded-xl border border-border p-4"><FieldLegend>{t("tickers.allowed_types")}</FieldLegend><FieldDescription>{t("tickers.allowed_types_help")}</FieldDescription><div class="mt-3 flex flex-wrap gap-x-6 gap-y-3"><For each={tickerTypeChoices}>{(choice) => <Checkbox checked={allowedTypes().includes(choice.id)} onChange={(checked) => toggleTickerType(choice.id, checked)} class="flex items-center gap-2"><CheckboxLabel>{t(choice.label)}</CheckboxLabel></Checkbox>}</For></div></FieldSet>
                    <TopicRestriction t={t} scope={topicScope()} topics={topics()} status={topicsStatus()} mount={topicDropdownMount()} busy={busy()} onChange={setTopicScope} onRetry={() => void refreshTopics()} />
                    <Field><FieldLabel for="ticker-description">{t("tickers.description")}</FieldLabel><Textarea id="ticker-description" aria-describedby="ticker-description-help" value={tickerDescription()} onInput={(e) => setTickerDescription(e.currentTarget.value)} disabled={busy()} /><FieldDescription id="ticker-description-help">{t("tickers.description_help")}</FieldDescription></Field>
                    <Show when={error()}><Alert variant="destructive"><AlertDescription>{error()}</AlertDescription></Alert></Show><DialogFooter class="border-t border-border/60 pt-4 rtl:flex-row-reverse"><Button type="button" variant="outline" disabled={busy()} onClick={() => {setTickerDialogOpen(false); setCreatedKey("");}}>{t("common.cancel")}</Button><Button type="submit" disabled={busy() || allowedTypes().length === 0}><Plus class="size-4" />{t("tickers.create")}</Button></DialogFooter>
                  </form>
                  </Show>
                  </div>
                </DialogContent></Dialog>
                <Dialog open={!!editTicker()} onOpenChange={(open) => { if (!open && !busy()) setEditTicker(undefined); }}>
                  <DialogContent
                    ref={setTopicDropdownMount}
                    showCloseButton={false}
                    class="flex max-h-[90dvh] w-[calc(100%-2rem)] max-w-lg flex-col overflow-visible p-0"
                    onCloseAutoFocus={(event) => { event.preventDefault(); document.getElementById(editTickerTriggerID())?.focus(); }}
                    onEscapeKeyDown={(event) => { if (busy()) event.preventDefault(); }}
                    onPointerDownOutside={(event) => { if (busy()) event.preventDefault(); }}
                  >
                    <div class="min-h-0 overflow-y-auto overscroll-contain rounded-xl p-6">
                      <DialogHeader>
                        <DialogTitle>{t("tickers.edit_topics")}</DialogTitle>
                        <DialogDescription class="wrap-anywhere">{editTicker()?.name}</DialogDescription>
                      </DialogHeader>
                      <form class="mt-4 space-y-4" onSubmit={updateTickerTopics}>
                        <TopicRestriction t={t} scope={topicScope()} topics={topics()} status={topicsStatus()} mount={topicDropdownMount()} busy={busy()} onChange={setTopicScope} onRetry={() => void refreshTopics()} />
                        <Show when={error()}><Alert variant="destructive"><AlertDescription>{error()}</AlertDescription></Alert></Show>
                        <DialogFooter class="border-t border-border pt-4">
                          <Button type="button" variant="outline" disabled={busy()} onClick={() => setEditTicker(undefined)}>{t("common.cancel")}</Button>
                          <Button type="submit" disabled={busy()}>{t("tickers.save_topics")}</Button>
                        </DialogFooter>
                      </form>
                    </div>
                  </DialogContent>
                </Dialog>
                <section aria-label={t("tickers.title")}>
                  <Show when={tickers().length > 0}>
                    <div class="mb-4 space-y-3">
                      <div class="tickify-feed-toolbar">
                        <TickerFilterBar filters={filters()} tickers={tickers()} topics={topics()} topicsStatus={topicsStatus()} onRetryTopics={() => void refreshTopics()} t={t} onChange={setFilters} />
                        <TickerFilterSheet filters={filters()} tickers={tickers()} topics={topics()} topicsStatus={topicsStatus()} onRetryTopics={() => void refreshTopics()} t={t} onChange={setFilters} />
                      </div>
                      <TickerFilterChips filters={filters()} tickers={tickers()} topics={topics()} topicsStatus={topicsStatus()} onRetryTopics={() => void refreshTopics()} t={t} onChange={setFilters} />
                    </div>
                  </Show>
                  <For each={visibleTickers()} fallback={<p class="py-6 text-sm tickify-muted">{t(!tickers().length ? "tickers.none" : hasTickerFilters(filters()) ? "feed.filter_no_tickers" : "tickers.none_active")}</p>}>
                    {(ticker) => <div class="flex flex-wrap items-center justify-between gap-4 border-b border-border py-4 last:border-0">
                      <div class="min-w-0 flex-1"><div class="font-semibold wrap-anywhere">{ticker.name}</div><Show when={ticker.description}>{(description) => <div class="mt-1 break-words text-sm tickify-muted">{description()}</div>}</Show><div class="mt-1 font-mono text-xs tickify-muted" dir="ltr">{ticker.key_prefix}…</div><div class="mt-2 flex flex-wrap gap-1"><For each={ticker.allowed_types}>{(kind) => <Badge variant="secondary">{t(tickerTypeChoices.find((choice) => choice.id === kind)?.label ?? kind)}</Badge>}</For></div>
                        <div class="mt-2 flex flex-wrap gap-1">
                          <Show when={ticker.topics_restricted} fallback={<Badge variant="outline">{t("tickers.all_topics")}</Badge>}>
                            <Show when={ticker.allowed_topics.length} fallback={<Badge variant="warning-light">{t("tickers.no_allowed_topics")}</Badge>}>
                              <TopicBadges topics={ticker.allowed_topics} />
                            </Show>
                          </Show>
                        </div>
                      </div>
                      <div class="flex flex-wrap items-center gap-1">
                      <Show when={!ticker.revoked_at}>
                        <Button id={`edit-ticker-topics-${ticker.id}`} type="button" variant="outline" size="sm" onClick={(event) => {
                          setEditTickerTriggerID(event.currentTarget.id);
                          setError("");
                          setTopicScope({ topics_restricted: ticker.topics_restricted, allowed_topics: ticker.allowed_topics });
                          setEditTicker(ticker);
                        }}>{t("tickers.edit_topics")}</Button>
                      </Show>
                      <Show when={ticker.revoked_at} fallback={<AlertDialog><AlertDialogTrigger as={Button} variant="ghost" size="sm" class="shrink-0 text-destructive"><Ban aria-hidden="true" class="size-4" />{t("tickers.revoke")}</AlertDialogTrigger><AlertDialogContent><AlertDialogHeader><AlertDialogTitle class="wrap-anywhere">{t("tickers.revoke_title", { name: ticker.name })}</AlertDialogTitle><AlertDialogDescription>{t("tickers.revoke_confirm")}</AlertDialogDescription></AlertDialogHeader><AlertDialogFooter><AlertDialogCancel aria-label={t("common.cancel")}>{t("common.cancel")}</AlertDialogCancel><AlertDialogAction aria-label={t("tickers.revoke")} onClick={() => void revokeTicker(ticker.id)} variant="destructive" class="tickify-danger"><Ban aria-hidden="true" class="size-4" />{t("tickers.revoke")}</AlertDialogAction></AlertDialogFooter></AlertDialogContent></AlertDialog>}><Badge variant="secondary">{t("tickers.revoked")}</Badge></Show>
                      </div>
                    </div>}
                  </For>
                </section>
              </div>
  );
}
