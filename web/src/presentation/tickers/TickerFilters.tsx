import { createMemo, createSignal, For, type JSX, Show } from "solid-js";
import ChevronDown from "lucide-solid/icons/chevron-down";
import ListFilter from "lucide-solid/icons/list-filter";
import Search from "lucide-solid/icons/search";
import X from "lucide-solid/icons/x";
import { emptyTickerFilters, tickerFilterCount, type TickerFilters } from "./filters";
import type { Ticker, TickType, Topic } from "../../domain/models";
import { Button } from "@/presentation/components/ui/button";
import { Checkbox, CheckboxLabel } from "@/presentation/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/presentation/components/ui/dialog";
import { Field, FieldLabel } from "@/presentation/components/ui/field";
import { Input } from "@/presentation/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/presentation/components/ui/popover";

type Translate = (key: string, values?: Record<string, string | number>) => string;
type Props = {
  filters: TickerFilters;
  tickers: Ticker[];
  topics: Topic[];
  topicsStatus: "loading" | "ready" | "error";
  onRetryTopics: () => void;
  t: Translate;
  onChange: (filters: TickerFilters) => void;
};

type Option = { value: string; label: string };
type Chip = { key: string; label: string; next: () => TickerFilters };

const types: TickType[] = ["notification", "decision", "progress"];
const LIST_LIMIT = 200;

function CheckList(props: { id: string; options: Option[]; selected: string[]; search?: string; empty: string; onChange: (values: string[]) => void }) {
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

function Dropdown(props: { label: string; count: number; children: JSX.Element }) {
  return (
    <Popover>
      <PopoverTrigger as={Button} type="button" variant="outline" size="sm" class="tickify-filter-trigger" data-active={props.count ? "" : undefined}>
        {props.label}
        <Show when={props.count}><span class="tickify-count">{props.count}</span></Show>
        <ChevronDown aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent class="tickify-filter-popover" aria-label={props.label}>{props.children}</PopoverContent>
    </Popover>
  );
}

function useFilterOptions(props: Props) {
  const topicOptions = createMemo<Option[]>(() => {
    const names = new Set(props.topics.map(({ name }) => name));
    for (const name of props.filters.topics) names.add(name);
    return [...names].map((name) => ({ value: name, label: `#${name}` }));
  });
  const typeOptions = createMemo<Option[]>(() => types.map((type) => ({ value: type, label: props.t(`tickers.${type}`) })));
  const topicsEmpty = () => props.t(props.topicsStatus === "loading" ? "topics.loading" : props.topicsStatus === "error" ? "topics.load_error" : "topics.no_matches");
  const revokedCount = createMemo(() => props.tickers.filter((ticker) => Boolean(ticker.revoked_at)).length);
  return { topicOptions, typeOptions, topicsEmpty, revokedCount };
}

export function TickerFilterBar(props: Props) {
  const { topicOptions, typeOptions, topicsEmpty, revokedCount } = useFilterOptions(props);
  const apply = (patch: Partial<TickerFilters>) => props.onChange({ ...props.filters, ...patch });
  return (
    <div class="tickify-filter-bar">
      <div class="tickify-search">
        <Search aria-hidden="true" />
        <Input id="ticker-search" type="search" placeholder={props.t("feed.filter_search_tickers")} aria-label={props.t("feed.filter_search_tickers")} value={props.filters.search} onInput={(event) => apply({ search: event.currentTarget.value })} />
      </div>
      <Dropdown label={props.t("feed.filter_topic")} count={props.filters.topics.length}>
        <CheckList id="ticker-filter-topics" options={topicOptions()} selected={props.filters.topics} search={props.t("topics.search")} empty={topicsEmpty()} onChange={(topics) => apply({ topics })} />
        <Show when={props.topicsStatus === "error"}><Button type="button" size="sm" variant="outline" onClick={props.onRetryTopics}>{props.t("feed.retry")}</Button></Show>
      </Dropdown>
      <Dropdown label={props.t("feed.filter_type")} count={props.filters.types.length}>
        <CheckList id="ticker-filter-types" options={typeOptions()} selected={props.filters.types} empty="" onChange={(values) => apply({ types: values as TickType[] })} />
      </Dropdown>
      <Button
        type="button"
        variant="outline"
        size="sm"
        class="tickify-filter-trigger"
        data-active={props.filters.revokedOnly ? "" : undefined}
        aria-pressed={props.filters.revokedOnly}
        onClick={() => apply({ revokedOnly: !props.filters.revokedOnly })}
      >
        {props.t("tickers.revoked")}
        <Show when={revokedCount() > 0}><span class="tickify-count">{revokedCount()}</span></Show>
      </Button>
    </div>
  );
}

export function TickerFilterSheet(props: Props) {
  const [open, setOpen] = createSignal(false);
  const { topicOptions, typeOptions, topicsEmpty, revokedCount } = useFilterOptions(props);
  const apply = (patch: Partial<TickerFilters>) => props.onChange({ ...props.filters, ...patch });
  const count = () => tickerFilterCount(props.filters);
  return (
    <Dialog open={open()} onOpenChange={setOpen}>
      <Button type="button" variant="outline" size="sm" class="tickify-filter-sheet-trigger" aria-haspopup="dialog" onClick={() => setOpen(true)}>
        <ListFilter aria-hidden="true" />{props.t("feed.filters")}<Show when={count()}>{(value) => <span class="tickify-count">{value()}</span>}</Show>
      </Button>
      <DialogContent class="tickify-filter-sheet">
        <DialogHeader>
          <DialogTitle>{props.t("feed.filters")}</DialogTitle>
          <DialogDescription class="sr-only">{props.t("tickers.subtitle")}</DialogDescription>
        </DialogHeader>
        <div class="tickify-filter-sheet-body">
          <Field>
            <FieldLabel for="ticker-search-sheet">{props.t("feed.filter_search_tickers")}</FieldLabel>
            <Input id="ticker-search-sheet" type="search" value={props.filters.search} onInput={(event) => apply({ search: event.currentTarget.value })} />
          </Field>
          <section><h3 class="tickify-filter-heading">{props.t("feed.filter_topic")}</h3>
            <CheckList id="ticker-sheet-topics" options={topicOptions()} selected={props.filters.topics} search={props.t("topics.search")} empty={topicsEmpty()} onChange={(topics) => apply({ topics })} /></section>
          <section><h3 class="tickify-filter-heading">{props.t("feed.filter_type")}</h3>
            <CheckList id="ticker-sheet-types" options={typeOptions()} selected={props.filters.types} empty="" onChange={(values) => apply({ types: values as TickType[] })} /></section>
          <Checkbox class="tickify-check-option" checked={props.filters.revokedOnly} onChange={(revokedOnly) => apply({ revokedOnly })}>
            <CheckboxLabel>{`${props.t("tickers.revoked")}${revokedCount() > 0 ? ` (${revokedCount()})` : ""}`}</CheckboxLabel>
          </Checkbox>
        </div>
        <DialogFooter>
          <Show when={count()}><Button type="button" variant="ghost" onClick={() => props.onChange(emptyTickerFilters())}>{props.t("feed.filter_clear")}</Button></Show>
          <Button type="button" onClick={() => setOpen(false)}>{props.t("common.done")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function TickerFilterChips(props: Props) {
  const chips = createMemo<Chip[]>(() => {
    const filters = props.filters;
    const list: Chip[] = [];
    if (filters.search.trim()) list.push({ key: "search", label: `“${filters.search.trim()}”`, next: () => ({ ...props.filters, search: "" }) });
    for (const topic of filters.topics) list.push({ key: `topic-${topic}`, label: `${props.t("feed.filter_topic")}: #${topic}`, next: () => ({ ...props.filters, topics: props.filters.topics.filter((item) => item !== topic) }) });
    for (const type of filters.types) list.push({ key: `type-${type}`, label: props.t(`tickers.${type}`), next: () => ({ ...props.filters, types: props.filters.types.filter((item) => item !== type) }) });
    if (filters.revokedOnly) list.push({ key: "revoked", label: props.t("tickers.revoked"), next: () => ({ ...props.filters, revokedOnly: false }) });
    return list;
  });
  return (
    <Show when={chips().length}>
      <ul class="tickify-filter-chips" aria-label={props.t("feed.applied_filters")}>
        <For each={chips()}>{(chip) => (
          <li class="min-w-0">
            <span class="tickify-filter-chip">
              <span class="min-w-0 truncate">{chip.label}</span>
              <Button type="button" variant="ghost" size="icon-xs" class="tickify-filter-chip-remove" aria-label={props.t("feed.filter_remove", { label: chip.label })} onClick={() => props.onChange(chip.next())}><X aria-hidden="true" /></Button>
            </span>
          </li>
        )}</For>
        <li><Button type="button" variant="link" size="xs" class="tickify-clear-all" onClick={() => props.onChange(emptyTickerFilters())}>{props.t("feed.clear_all")}</Button></li>
      </ul>
    </Show>
  );
}
