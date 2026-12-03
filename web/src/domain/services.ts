import type { FeedRepository } from "./feed/repository";
import type { DeviceRepository } from "./devices";
import type { AccountRepository, AppearanceRepository, LocalSettings, ReleaseRepository } from "./admin";
import type { CatalogRepository } from "./catalog";

export interface DashboardServices {
  account: AccountRepository;
  appearance: AppearanceRepository;
  catalog: CatalogRepository;
  feed: FeedRepository;
  devices: DeviceRepository;
  release: ReleaseRepository;
  settings: LocalSettings;
}
