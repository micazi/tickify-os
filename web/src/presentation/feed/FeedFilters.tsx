import { createEffect, createMemo, createSignal, For, type JSX, Show } from "solid-js";
import ChevronDown from "lucide-solid/icons/chevron-down";
import ListFilter from "lucide-solid/icons/list-filter";
import Search from "lucide-solid/icons/search";
import X from "lucide-solid/icons/x";
import { emptyFeedFilters, type FeedFilters as Filters } from "../../domain/feed/state";
import { feedDayKey } from "./format";
import type { Ticker, TickType, Topic } from "../../domain/models";
import { Button } from "@/presentation/components/ui/button";
import { Checkbox, CheckboxLabel } from "@/presentation/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/presentation/components/ui/dialog";
import { Field, FieldLabel } from "@/presentation/components/ui/field";
import { Input } from "@/presentation/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/presentation/components/ui/popover";

type Translate = (key: string, values?: Record<string, string | number>) => string;
type Props = {
  filters: Filters;
  tickers: Ticker[];
  topics: Topic[];
  topicsStatus: "loading" | "ready" | "error";
  onRetryTopics: () => void;
  timeZone: string;
  locale: string;
  now: number;
  t: Translate;
  onApply: (filters: Filters) => void;
};

type Option = { value: string; label: string };
type Chip = { key: string; label: string; next: () => Filters };
type Preset = "today" | "week" | "month";

const types: TickType[] = ["notification", "decision", "progress"];
const LIST_LIMIT = 200;

export function hasFeedFilters(filters: Filters): boolean {
  return Boolean(filters.from || filters.to || filters.topics.length || filters.tickers.length || filters.types.length);
}

export function feedFilterCount(filters: Filters): number {
  return (filters.from || filters.to ? 1 : 0) + filters.types.length + filters.tickers.length + filters.topics.length;
}

function shiftDay(day: string, offset: number): string {
  const date = new Date(`${day}T00:00:00Z`);
  date.setUTCDate(date.getUTCDate() + offset);
  return date.toISOString().slice(0, 10);
}

export function presetRange(preset: Preset, now: number, timeZone: string): { from: string; to: string } {
  const today = feedDayKey(new Date(now).toISOString(), timeZone);
  return { from: shiftDay(today, preset === "today" ? 0 : preset === "week" ? -6 : -29), to: today };
}

function matchingPreset(filters: Filters, now: number, timeZone: string): Preset | undefined {
  return (["today", "week", "month"] as Preset[]).find((preset) => {
    const range = presetRange(preset, now, timeZone);
    return range.from === filters.from && range.to === filters.to;
  });
}

// A searchable Checkbox list. Used inside the toolbar Popovers and in the phone filter sheet.
function CheckList(props: { id: string; options: Option[]; selected: string[]; search?: string; empty: string; t: Translate; onChange: (values: string[]) => void }) {
  const [query, setQuery] = createSignal("");
  const shown = createMemo(() => {
    const needle = query().trim().toLocaleLowerCase();
    return props.options.filter((option) => !needle || option.label.toLocaleLowerCase().includes(needle)).slice(0, LIST_LIMIT);
  });
  const toggle = (value: string, checked: boolean) =>
    props.onChange(checked ? [...props.selected, value] : props.selected.filter((item) => item !== value));
  return (
    <div class="tickify-check-list">
      <Show when={props.search}>
        <Input id={`${props.id}-search`} type="search" placeholder={props.search} aria-label={props.search} value={query()} onInput={(event) => setQuery(event.currentTarget.value)} />
      </Show>
      <div class="tickify-check-options" role="group" aria-label={props.search}>
        <For each={shown()} fallback={<p class="tickify-zone-empty" role="status">{props.empty}</p>}>{(option) => (
          <Checkbox class="tickify-check-option" checked={props.selected.includes(option.value)} onChange={(checked) => toggle(option.value, checked)}>
            <CheckboxLabel class="min-w-0 truncate">{option.label}</CheckboxLabel>
          </Checkbox>
        )}</For>
      </div>
    </div>
  );
}

function DateRange(props: { id: string; filters: Filters; now: number; timeZone: string; t: Translate; onApply: (filters: Filters) => void }) {
  const [from, setFrom] = createSignal("");
  const [to, setTo] = createSignal("");
  createEffect(() => { setFrom(props.filters.from); setTo(props.filters.to); });
  const badRange = () => !!from() && !!to() && from() > to();
  const active = () => matchingPreset(props.filters, props.now, props.timeZone);
  function change(which: "from" | "to", value: string) {
    if (which === "from") setFrom(value); else setTo(value);
    if (!badRange() && props.filters[which] !== value) props.onApply({ ...props.filters, [which]: value });
  }
  return (
    <div class="tickify-date-range">
      <div class="flex flex-wrap gap-1.5">
        <For each={["today", "week", "month"] as Preset[]}>{(preset) => (
          <Button type="button" size="sm" variant={active() === preset ? "secondary" : "outline"} aria-pressed={active() === preset}
            onClick={() => props.onApply({ ...props.filters, ...presetRange(preset, props.now, props.timeZone) })}>
            {props.t(`feed.date_${preset}`)}
          </Button>
        )}</For>
      </div>
      <div class="grid grid-cols-2 gap-2">
        <Field>
          <FieldLabel for={`${props.id}-from`}>{props.t("feed.filter_from")}</FieldLabel>
          <Input id={`${props.id}-from`} type="date" min="0002-01-01" max="9998-12-31" value={from()} aria-invalid={badRange() || undefined} onChange={(event) => change("from", event.currentTarget.value)} />
        </Field>
        <Field>
          <FieldLabel for={`${props.id}-to`}>{props.t("feed.filter_to")}</FieldLabel>
          <Input id={`${props.id}-to`} type="date" min="0002-01-01" max="9998-12-31" value={to()} aria-invalid={badRange() || undefined} onChange={(event) => change("to", event.currentTarget.value)} />
        </Field>
      </div>
      <Show when={badRange()} fallback={<p class="text-xs tickify-muted">{props.t("feed.filter_zone", { zone: props.timeZone })}</p>}>
        <p class="text-xs text-destructive" role="alert">{props.t("feed.filter_date_error")}</p>
      </Show>
      <Show when={props.filters.from || props.filters.to}>
        <Button type="button" size="sm" variant="ghost" class="self-start" onClick={() => props.onApply({ ...props.filters, from: "", to: "" })}>{props.t("feed.date_any")}</Button>
      </Show>
    </div>
  );
}

function Dropdown(props: { label: string; count: number; class?: string; children: JSX.Element }) {
  return (
    <Popover>
      <PopoverTrigger as={Button} type="button" variant="outline" size="sm" class={`tickify-filter-trigger ${props.class ?? ""}`} data-active={props.count ? "" : undefined}>
        {props.label}
        <Show when={props.count}><span class="tickify-count">{props.count}</span></Show>
        <ChevronDown aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent class="tickify-filter-popover" aria-label={props.label}>{props.children}</PopoverContent>
    </Popover>
  );
}

function useFilterOptions(props: Props) {
  const tickerOptions = createMemo<Option[]>(() => props.tickers.map((ticker) => ({
    value: ticker.id,
    label: ticker.revoked_at ? `${ticker.name} (${props.t("tickers.revoked")})` : ticker.name,
  })));
  const topicOptions = createMemo<Option[]>(() => {
    const names = new Set(props.topics.map(({ name }) => name));
    for (const name of props.filters.topics) names.add(name);
    return [...names].map((name) => ({ value: name, label: `#${name}` }));
  });
  const typeOptions = createMemo<Option[]>(() => types.map((type) => ({ value: type, label: props.t(`tickers.${type}`) })));
  const topicsEmpty = () => props.t(props.topicsStatus === "loading" ? "topics.loading" : props.topicsStatus === "error" ? "topics.load_error" : "topics.no_matches");
  return { tickerOptions, topicOptions, typeOptions, topicsEmpty };
}

// Desktop toolbar: search plus Ticker, Topic, Date and Type dropdowns. Every change applies at once.
export function FeedFilterBar(props: Props & { search: string; onSearch: (value: string) => void }) {
  const { tickerOptions, topicOptions, typeOptions, topicsEmpty } = useFilterOptions(props);
  const apply = (patch: Partial<Filters>) => props.onApply({ ...props.filters, ...patch });
  return (
    <div class="tickify-filter-bar">
      <div class="tickify-search">
        <Search aria-hidden="true" />
        <Input id="feed-search" type="search" placeholder={props.t("feed.search")} aria-label={props.t("feed.search")} value={props.search} onInput={(event) => props.onSearch(event.currentTarget.value)} />
      </div>
      <Dropdown label={props.t("feed.filter_ticker")} count={props.filters.tickers.length}>
        <CheckList id="feed-filter-tickers" options={tickerOptions()} selected={props.filters.tickers} search={props.t("feed.filter_search_tickers")} empty={props.t("feed.filter_no_tickers")} t={props.t} onChange={(tickers) => apply({ tickers })} />
      </Dropdown>
      <Dropdown label={props.t("feed.filter_topic")} count={props.filters.topics.length}>
        <CheckList id="feed-filter-topics" options={topicOptions()} selected={props.filters.topics} search={props.t("topics.search")} empty={topicsEmpty()} t={props.t} onChange={(topics) => apply({ topics })} />
        <Show when={props.topicsStatus === "error"}><Button type="button" size="sm" variant="outline" onClick={props.onRetryTopics}>{props.t("feed.retry")}</Button></Show>
      </Dropdown>
      <Dropdown label={props.t("feed.filter_date")} count={props.filters.from || props.filters.to ? 1 : 0}>
        <DateRange id="feed-filter-date" filters={props.filters} now={props.now} timeZone={props.timeZone} t={props.t} onApply={props.onApply} />
      </Dropdown>
      <Dropdown label={props.t("feed.filter_type")} count={props.filters.types.length}>
        <CheckList id="feed-filter-types" options={typeOptions()} selected={props.filters.types} empty="" t={props.t} onChange={(values) => apply({ types: values as TickType[] })} />
      </Dropdown>
    </div>
  );
}

// Phone: the same filters in one sheet, opened from the "Filters · N" button.
export function FeedFilterSheet(props: Props & { search: string; onSearch: (value: string) => void }) {
  const [open, setOpen] = createSignal(false);
  const { tickerOptions, topicOptions, typeOptions, topicsEmpty } = useFilterOptions(props);
  const apply = (patch: Partial<Filters>) => props.onApply({ ...props.filters, ...patch });
  const count = () => feedFilterCount(props.filters) + (props.search.trim() ? 1 : 0);
  return (
    <Dialog open={open()} onOpenChange={setOpen}>
      <Button type="button" variant="outline" size="sm" class="tickify-filter-sheet-trigger" aria-haspopup="dialog" onClick={() => setOpen(true)}>
        <ListFilter aria-hidden="true" />{props.t("feed.filters")}<Show when={count()}>{(value) => <span class="tickify-count">{value()}</span>}</Show>
      </Button>
      <DialogContent class="tickify-filter-sheet">
        <DialogHeader>
          <DialogTitle>{props.t("feed.filters")}</DialogTitle>
          <DialogDescription class="sr-only">{props.t("feed.filter_zone", { zone: props.timeZone })}</DialogDescription>
        </DialogHeader>
        <div class="tickify-filter-sheet-body">
          <Field>
            <FieldLabel for="feed-search-sheet">{props.t("feed.search")}</FieldLabel>
            <Input id="feed-search-sheet" type="search" value={props.search} onInput={(event) => props.onSearch(event.currentTarget.value)} />
          </Field>
          <section><h3 class="tickify-filter-heading">{props.t("feed.filter_ticker")}</h3>
            <CheckList id="feed-sheet-tickers" options={tickerOptions()} selected={props.filters.tickers} search={props.t("feed.filter_search_tickers")} empty={props.t("feed.filter_no_tickers")} t={props.t} onChange={(tickers) => apply({ tickers })} /></section>
          <section><h3 class="tickify-filter-heading">{props.t("feed.filter_topic")}</h3>
            <CheckList id="feed-sheet-topics" options={topicOptions()} selected={props.filters.topics} search={props.t("topics.search")} empty={topicsEmpty()} t={props.t} onChange={(topics) => apply({ topics })} /></section>
          <section><h3 class="tickify-filter-heading">{props.t("feed.filter_date")}</h3>
            <DateRange id="feed-sheet-date" filters={props.filters} now={props.now} timeZone={props.timeZone} t={props.t} onApply={props.onApply} /></section>
          <section><h3 class="tickify-filter-heading">{props.t("feed.filter_type")}</h3>
            <CheckList id="feed-sheet-types" options={typeOptions()} selected={props.filters.types} empty="" t={props.t} onChange={(values) => apply({ types: values as TickType[] })} /></section>
        </div>
        <DialogFooter>
          <Show when={count()}><Button type="button" variant="ghost" onClick={() => { props.onSearch(""); props.onApply(emptyFeedFilters()); }}>{props.t("feed.filter_clear")}</Button></Show>
          <Button type="button" onClick={() => setOpen(false)}>{props.t("common.done")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// Applied filters as removable chips, with "Clear all".
export function FeedFilterChips(props: Props & { search: string; onSearch: (value: string) => void }) {
  const displayDate = (value: string) => new Date(`${value}T00:00:00Z`).toLocaleDateString(props.locale, { timeZone: "UTC", month: "short", day: "numeric" });
  const tickerName = (id: string) => props.tickers.find((ticker) => ticker.id === id)?.name ?? id;
  const chips = createMemo<Chip[]>(() => {
    const filters = props.filters;
    const list: Chip[] = [];
    if (props.search.trim()) list.push({ key: "search", label: `“${props.search.trim()}”`, next: () => { props.onSearch(""); return props.filters; } });
    for (const id of filters.tickers) list.push({ key: `ticker-${id}`, label: `${props.t("feed.filter_ticker")}: ${tickerName(id)}`, next: () => ({ ...props.filters, tickers: props.filters.tickers.filter((item) => item !== id) }) });
    for (const topic of filters.topics) list.push({ key: `topic-${topic}`, label: `${props.t("feed.filter_topic")}: #${topic}`, next: () => ({ ...props.filters, topics: props.filters.topics.filter((item) => item !== topic) }) });
    if (filters.from || filters.to) {
      const preset = matchingPreset(filters, props.now, props.timeZone);
      const label = preset ? props.t(`feed.date_${preset}`)
        : filters.from && filters.to ? `${displayDate(filters.from)} – ${displayDate(filters.to)}`
        : filters.from ? `${props.t("feed.filter_from")} ${displayDate(filters.from)}` : `${props.t("feed.filter_to")} ${displayDate(filters.to)}`;
      list.push({ key: "date", label, next: () => ({ ...props.filters, from: "", to: "" }) });
    }
    for (const type of filters.types) list.push({ key: `type-${type}`, label: props.t(`tickers.${type}`), next: () => ({ ...props.filters, types: props.filters.types.filter((item) => item !== type) }) });
    return list;
  });
  return (
    <Show when={chips().length}>
      <ul class="tickify-filter-chips" aria-label={props.t("feed.applied_filters")}>
        <For each={chips()}>{(chip) => (
          <li class="min-w-0">
            <span class="tickify-filter-chip">
              <span class="min-w-0 truncate">{chip.label}</span>
              <Button type="button" variant="ghost" size="icon-xs" class="tickify-filter-chip-remove" aria-label={props.t("feed.filter_remove", { label: chip.label })} onClick={() => {
                const next = chip.next();
                if (next !== props.filters) props.onApply(next);
              }}><X aria-hidden="true" /></Button>
            </span>
          </li>
        )}</For>
        <li><Button type="button" variant="link" size="xs" class="tickify-clear-all" onClick={() => { props.onSearch(""); props.onApply(emptyFeedFilters()); }}>{props.t("feed.clear_all")}</Button></li>
      </ul>
    </Show>
  );
}
