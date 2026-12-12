import type { AdminAccount, Appearance, SystemInfo } from "../../domain/admin";
import type { DashboardServices } from "../../domain/services";
import type { Topic } from "../../domain/models";

export type AdminPanelProps = {
  services: Pick<DashboardServices, "account" | "appearance" | "catalog" | "devices" | "push" | "release">;
  account: AdminAccount;
  appearance: Appearance;
  system: SystemInfo;
  t: (key: string, values?: Record<string, string | number>) => string;
  layoutWidth: number;
  onLayoutWidth: (width: number) => void;
  onAccount: (account: AdminAccount) => void;
  onAppearance: (appearance: Appearance) => void;
  onSignOut: () => void;
  topics: Topic[];
  topicsStatus: "loading" | "ready" | "error";
  onRefreshTopics: () => Promise<void>;
  onRefreshTickers: () => Promise<void>;
};

export const sectionClass = "tickify-admin-section px-0 py-7";
