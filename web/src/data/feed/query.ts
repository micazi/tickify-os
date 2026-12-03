import type { FeedFilters } from "../../domain/feed/state";

export function feedURL(filters: FeedFilters, cursor = "", activeOnly = false): string {
  const params = new URLSearchParams();
  if (filters.from) params.set("from", filters.from);
  if (filters.to) params.set("to", filters.to);
  if (filters.topics.length) params.set("topics", JSON.stringify(filters.topics));
  if (filters.tickers.length) params.set("tickers", JSON.stringify(filters.tickers));
  if (filters.types.length) params.set("types", JSON.stringify(filters.types));
  if (cursor) params.set("cursor", cursor);
  if (activeOnly) params.set("active_only", "true");
  return params.size ? `/api/v1/feed?${params}` : "/api/v1/feed";
}
