export type RelayCheckStatus = "ok" | "rejected" | "unreachable" | "rate_limited";

export type RelayCheck = {
  at: string;
  status: RelayCheckStatus;
  detail?: string;
  key_name?: string;
  platforms: string[];
  plan?: string;
  monthly_cap?: number;
  used_this_month: number;
};

export type PushRelayStatus = {
  configured: boolean;
  key_prefix?: string;
  relay_url: string;
  check?: RelayCheck;
  devices: { total: number; encrypted: number; ready: number; waiting: number };
};

export interface PushRepository {
  status(): Promise<PushRelayStatus>;
  saveKey(key: string): Promise<PushRelayStatus>;
  removeKey(): Promise<void>;
  test(): Promise<PushRelayStatus>;
}

/** Public sign-up page for relay keys. A plain link: the server never calls it. */
export const PUSH_RELAY_SIGNUP_URL = "https://tickify.dev/relay?ref=os";
