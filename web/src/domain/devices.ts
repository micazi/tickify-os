export type DevicePlatform = "ios" | "android" | "unknown";

export type ConnectedDevice = {
  id: string;
  name: string;
  platform: DevicePlatform;
  platform_version: string;
  app_version: string;
  token_prefix: string;
  created_at: string;
  last_seen_at: string;
  /** Paired with an end-to-end encryption key (sealed-v1 push). */
  encrypted?: boolean;
  /** Relay push readiness. Older servers omit it. */
  push?: DevicePushState;
};

export type DevicePushState = "no_key" | "no_token" | "unsupported" | "ready";

export type CreatedPairing = {
  id: string;
  code: string;
  expires_at: string;
  expires_in_seconds: number;
  server_url: string;
  server_title?: string;
};

export type PairingStatus = "pending" | "paired" | "expired";

export type PairingStatusResponse = {
  id: string;
  status: PairingStatus;
  expires_at: string;
  device?: ConnectedDevice;
};

export interface DeviceRepository {
  list(): Promise<ConnectedDevice[]>;
  createPairing(password: string, signal: AbortSignal): Promise<CreatedPairing>;
  pairingStatus(id: string, signal: AbortSignal): Promise<PairingStatusResponse>;
  cancelPairing(id: string): Promise<void>;
  rename(id: string, name: string): Promise<void>;
  revoke(id: string): Promise<void>;
  revokeAll(): Promise<void>;
  testPush(id: string): Promise<void>;
}
