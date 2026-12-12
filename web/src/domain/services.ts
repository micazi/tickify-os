import type { FeedRepository } from "./feed/repository";
import type { DeviceRepository } from "./devices";
import type { PushRepository } from "./push";
import type { AccountRepository, AppearanceRepository, LocalSettings, ReleaseRepository } from "./admin";
import type { CatalogRepository } from "./catalog";

export interface DashboardServices {
  account: AccountRepository;
  appearance: AppearanceRepository;
  catalog: CatalogRepository;
  feed: FeedRepository;
  devices: DeviceRepository;
  push: PushRepository;
  release: ReleaseRepository;
  settings: LocalSettings;
}
