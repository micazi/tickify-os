import type { CatalogRepository } from "../domain/catalog";
import type { Ticker, Topic } from "../domain/models";
import { api } from "./http";

export const catalogRepository: CatalogRepository = {
  topics: async () => (await api<{ topics: Topic[] }>("/api/v1/topics")).topics,
  createTopic: (name, description) =>
    api("/api/v1/topics", { method: "POST", body: JSON.stringify({ name, description }) }),
  deleteTopic: (name) => api(`/api/v1/topics/${encodeURIComponent(name)}`, { method: "DELETE" }),
  tickers: async () => (await api<{ tickers: Ticker[] }>("/api/v1/tickers")).tickers,
  createTicker: (input) => api("/api/v1/tickers", { method: "POST", body: JSON.stringify(input) }),
  updateTickerTopics: (id, scope) =>
    api(`/api/v1/tickers/${encodeURIComponent(id)}/topics`, { method: "PUT", body: JSON.stringify(scope) }),
  revokeTicker: (id) => api(`/api/v1/tickers/${id}`, { method: "DELETE" }),
};
