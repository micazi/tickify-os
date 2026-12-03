import type { Ticker, Topic } from "./models";

export type TopicScope = Pick<Ticker, "topics_restricted" | "allowed_topics">;
export type NewTicker = TopicScope & {
  name: string;
  description: string;
  allowed_types: string[];
};

export interface CatalogRepository {
  topics(): Promise<Topic[]>;
  createTopic(name: string, description: string): Promise<void>;
  deleteTopic(name: string): Promise<void>;
  tickers(): Promise<Ticker[]>;
  createTicker(input: NewTicker): Promise<Ticker & { key: string }>;
  updateTickerTopics(id: string, scope: TopicScope): Promise<Ticker>;
  revokeTicker(id: string): Promise<void>;
}
