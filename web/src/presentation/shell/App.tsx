import { createSessionController } from "./session";
import { createSignIn, SignIn } from "../session/SignIn";
import { createTickerControls, TickerPanel } from "../tickers/TickerPanel";
import { createEffect, createSignal, on, Show } from "solid-js";
import type { DashboardServices } from "../../domain/services";
import { animateNavigation } from "./navigation-motion";
import { Portal } from "solid-js/web";
import { notify } from "../notifications";
import { Toaster, toastCloseClass } from "@/presentation/components/ui/toast";
import Activity from "lucide-solid/icons/activity";
import Bell from "lucide-solid/icons/bell";
import Moon from "lucide-solid/icons/moon";
import Plus from "lucide-solid/icons/plus";
import Settings2 from "lucide-solid/icons/settings-2";
import Sun from "lucide-solid/icons/sun";
import { FeedFilterSheet } from "../feed/FeedFilters";
import { AdminPanel } from "../admin/AdminPanel";
import { translate } from "../i18n";
import { Button } from "@/presentation/components/ui/button";

import { createShellSettings } from "./settings";
import { createFeedController } from "../feed/feed-controller";
import { FeedPanel } from "../feed/FeedPanel";

export function App(props: { services: DashboardServices }) {
  const [tab, setTab] = createSignal<"feed" | "tickers" | "admin">("feed");
  let workspace: HTMLElement | undefined;
  createEffect(on(tab, () => {
    if (authenticated()) animateNavigation(workspace);
  }, { defer: true }));
  const [error, setError] = createSignal("");
  function showError(message: string) {
    setError(message);
    if (message) notify.error(message, { id: "dashboard-error" });
  }
  const copyText = (text: string) => notify.copy(text, { success: t("common.copied"), error: t("notifications.copy_failed") });
  const [busy, setBusy] = createSignal(false);
  const session = createSessionController(props.services, { start: () => feed.startFeed(), refreshIfIdle: () => feed.refreshFeedIfIdle() }, showError);
  const { authenticated, account, appearance, system, language, topics, topicsStatus, setAppearance, updateAccount, refreshTopics, refreshTickers, invalidate } = session;
  const t = (key: string, values?: Record<string, string | number>) => translate(language(), key, values);
  const feedback = { t, language, busy, setBusy, error, setError, showError, copyText };
  const signIn = createSignIn(props.services.account, session.reloadSession, feedback);
  const tickerControls = createTickerControls(props.services.catalog, session, feedback);
  createEffect(on(authenticated, (signedIn) => { if (signedIn === false) tickerControls.reset(); }));
  const { theme, layoutWidth, changeLayoutWidth, switchTheme } = createShellSettings(props.services, session, showError);
  const feed = createFeedController(props.services.feed, session, feedback);
  const { liveState, filterProps, search, setSearch } = feed;
  const logo = () => props.services.appearance.logoURL(theme() === "tickify-dark" ? "dark" : "light", appearance()?.version);

  function adminWorkspace() {
    const epoch = session.sessionGeneration();
    const current = () => session.currentSession(epoch);
    return (
      <AdminPanel
        services={props.services}
        account={account()!}
        appearance={appearance()!}
        system={system()!}
        layoutWidth={layoutWidth()}
        onLayoutWidth={changeLayoutWidth}
        t={t}
        topics={topics()}
        topicsStatus={topicsStatus()}
        onRefreshTopics={async () => { if (current()) await refreshTopics(); }}
        onRefreshTickers={async () => { if (current()) await refreshTickers(); }}
        onAccount={(value) => { if (current()) updateAccount(value); }}
        onAppearance={(value) => { if (current()) setAppearance(value); }}
        onSignOut={() => {
          if (!current()) return;
          invalidate();
          setTab("feed");
        }}
      />
    );
  }
  return (
    <div class="tickify-shell" style={{ "--tickify-layout-width": layoutWidth() + "px" }}>
      <Portal><div data-kb-top-layer="true"><Toaster theme={theme() === "tickify-dark" ? "dark" : "light"} containerAriaLabel={t("notifications.region")} toastOptions={{ closeButtonAriaLabel: t("notifications.dismiss"), classes: { closeButton: toastCloseClass } }} /></div></Portal>
      <header class="tickify-topbar">
        <div class="tickify-topbar-brand">
          <Show when={logo()} keyed>{(src) => {
            const [failed, setFailed] = createSignal(false);
            return <Show when={!failed()} fallback={<span class="flex h-12 items-center font-display text-2xl font-bold">{t("app.name")}</span>}>
              <img src={src} class="tickify-logo" alt={t("app.name")} onError={() => setFailed(true)} />
            </Show>;
          }}</Show>
        </div>
        <div class="tickify-topbar-actions">
        <Show when={authenticated()}>
          <nav class="tickify-topbar-nav" aria-label={t("app.name")}>
            <Button type="button" variant="ghost" aria-current={tab() === "feed" ? "page" : undefined} class="tickify-nav-link" onClick={() => setTab("feed")}><Activity aria-hidden="true" class="size-4" />{t("nav.feed")}</Button>
            <Button type="button" variant="ghost" aria-current={tab() === "tickers" ? "page" : undefined} class="tickify-nav-link" onClick={() => setTab("tickers")}><Bell aria-hidden="true" class="size-4" />{t("nav.tickers")}</Button>
            <Button type="button" variant="ghost" aria-current={tab() === "admin" ? "page" : undefined} class="tickify-nav-link" onClick={() => setTab("admin")}><Settings2 aria-hidden="true" class="size-4" />{t("nav.admin")}</Button>
          </nav>
        </Show>
        <Button type="button" variant="ghost" size="icon-lg" class="tickify-theme-button" onClick={() => void switchTheme()} aria-label={theme() === "tickify-dark" ? t("app.light_mode") : t("app.dark_mode")}>{theme() === "tickify-dark" ? <Sun aria-hidden="true" /> : <Moon aria-hidden="true" />}</Button>
        </div>
      </header>

      <main ref={workspace} class="tickify-workspace" data-page={authenticated() ? tab() : undefined}>
        <Show when={authenticated() !== null} fallback={<p class="tickify-muted">{t("app.loading")}</p>}>
          <Show when={authenticated()} fallback={<SignIn controls={signIn} feedback={feedback} />}>
            <div class="tickify-page-heading">
              <div>
                <h1 class="font-display font-bold tracking-tight">{t(tab() === "feed" ? "feed.title" : tab() === "tickers" ? "tickers.title" : "admin.title")}</h1>
                <p class="mt-1 tickify-muted">{t(tab() === "feed" ? "feed.subtitle" : tab() === "tickers" ? "tickers.subtitle" : "admin.subtitle")}</p>
              </div>
              <Show when={tab() === "feed"}>
                <div class="tickify-feed-head-tools">
                  <span class="tickify-live" data-state={liveState()} role="status">{t(liveState() === "live" ? "feed.live" : liveState() === "offline" ? "feed.unreachable" : "feed.reconnecting")}</span>
                  <FeedFilterSheet {...filterProps()} search={search()} onSearch={setSearch} />
                </div>
              </Show>
              <Show when={tab() === "tickers"}>
                <Button id="add-ticker-trigger" type="button" onClick={tickerControls.openCreate}><Plus aria-hidden="true" class="size-4" />{t("tickers.add")}</Button>
              </Show>
            </div>

            <Show when={tab() !== "admin"} fallback={<Show when={account() && appearance() && system()}>{adminWorkspace()}</Show>}>
            <Show when={tab() === "feed"} fallback={<TickerPanel controls={tickerControls} catalog={session} feedback={feedback} />}>
              <FeedPanel controller={feed} t={t} openTickers={() => setTab("tickers")} />
            </Show>
            </Show>
          </Show>
        </Show>
      </main>
    </div>
  );
}
