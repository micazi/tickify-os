import type { Ticker, TickType } from "../../domain/models";

export type TickerFilters = {
  search: string;
  topics: string[];
  types: TickType[];
  revokedOnly: boolean;
};

export const emptyTickerFilters = (): TickerFilters => ({
  search: "",
  topics: [],
  types: [],
  revokedOnly: false,
});

export function hasTickerFilters(filters: TickerFilters): boolean {
  return Boolean(filters.search.trim() || filters.topics.length || filters.types.length || filters.revokedOnly);
}

export function tickerFilterCount(filters: TickerFilters): number {
  return (filters.search.trim() ? 1 : 0) + filters.topics.length + filters.types.length + (filters.revokedOnly ? 1 : 0);
}

export function filterTickers(tickers: Ticker[], filters: TickerFilters): Ticker[] {
  const needle = filters.search.trim().toLocaleLowerCase();
  const selectedTopics = filters.topics.map((topic) => topic.toLocaleLowerCase());
  return tickers.filter((ticker) => {
    if (filters.revokedOnly ? !ticker.revoked_at : Boolean(ticker.revoked_at)) return false;
    if (needle) {
      const haystack = `${ticker.name}\n${ticker.description ?? ""}\n${ticker.key_prefix}`.toLocaleLowerCase();
      if (!haystack.includes(needle)) return false;
    }
    if (filters.types.length && !filters.types.some((type) => ticker.allowed_types.includes(type))) {
      return false;
    }
    if (selectedTopics.length && ticker.topics_restricted) {
      const allowed = new Set(ticker.allowed_topics.map((topic) => topic.toLocaleLowerCase()));
      if (!selectedTopics.some((topic) => allowed.has(topic))) return false;
    }
    return true;
  });
}
