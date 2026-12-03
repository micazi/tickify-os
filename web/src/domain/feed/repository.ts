import type { FeedSnapshot, Tick } from "../models";
import type { FeedFilters } from "./state";

export type HistorySelector = { ids: string[] } | (FeedFilters & {
  all: true;
  filter_key: string;
  exclude_ids?: string[];
});
export type HistoryPreview = { count: number; confirmation?: string };
export type PreparedHistory = { selector: HistorySelector; count: number; confirmation: string };
export type HistoryDeletion = { count: number; history_revision: number };

export type FeedEvent =
  | { type: "open" }
  | { type: "error" }
  | { type: "refresh"; historyRevision?: number }
  | { type: "tick"; tick: Tick };

export interface FeedRepository {
  page(filters: FeedFilters, cursor: string, activeOnly: boolean, signal: AbortSignal): Promise<FeedSnapshot>;
  subscribe(receive: (event: FeedEvent) => void): () => void;
  previewHistory(selector: HistorySelector, signal: AbortSignal): Promise<HistoryPreview>;
  deleteHistory(prepared: PreparedHistory): Promise<HistoryDeletion>;
  acknowledge(id: string): Promise<Tick>;
  answer(id: string, option: string): Promise<Tick>;
}
