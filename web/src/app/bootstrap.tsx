import { catalogRepository } from "../data/catalog-repository";
import "../presentation/style.css";
import { feedRepository } from "../data/feed/repository";
import { deviceRepository } from "../data/device-repository";
import { pushRepository } from "../data/push-repository";
import { render } from "solid-js/web";
import { App } from "../presentation/shell/App";
import { accountRepository, appearanceRepository } from "../data/admin-repositories";
import { releaseRepository } from "../data/release-repository";
import { createLocalSettings } from "../data/settings/local-settings";
import type { DashboardServices } from "../domain/services";
import { preferredTheme } from "../presentation/shell/theme";

export function mountDashboard(root: HTMLElement) {
  const services: DashboardServices = {
    account: accountRepository,
    appearance: appearanceRepository,
    catalog: catalogRepository,
    feed: feedRepository,
    devices: deviceRepository,
    push: pushRepository,
    release: releaseRepository,
    settings: createLocalSettings(),
  };
  const initialTheme = preferredTheme(services.settings.readTheme(), window.matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.dataset.theme = initialTheme;
  document.documentElement.classList.toggle("dark", initialTheme === "tickify-dark");
  return render(() => <App services={services} />, root);
}
