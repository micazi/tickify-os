import type { FeedRepository } from "../../domain/feed/repository";
import { api } from "../http.ts";
import { feedURL } from "./query.ts";
import { createFeedSubscription } from "./stream.ts";

export const feedRepository: FeedRepository = {
  page: (filters, cursor, activeOnly, signal) =>
    api(feedURL(filters, cursor, activeOnly), { signal, cache: "no-store" }),
  subscribe: createFeedSubscription(),
  previewHistory: (selector, signal) => api("/api/v1/feed/history/preview", {
    method: "POST",
    body: JSON.stringify(selector),
    signal,
  }),
  deleteHistory: ({ selector, confirmation }) => api("/api/v1/feed/history/delete", {
    method: "POST",
    body: JSON.stringify({ ...selector, confirmation }),
  }),
  acknowledge: (id) => api(`/api/v1/progress/${id}/ack`, { method: "POST" }),
  answer: (id, option_id) => api(`/api/v1/decisions/${id}/respond`, {
    method: "POST",
    body: JSON.stringify({ option_id }),
  }),
};
