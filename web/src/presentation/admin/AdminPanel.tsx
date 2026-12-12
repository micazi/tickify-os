import { I18nProvider } from "@kobalte/core/i18n";
import { createSignal, For, onCleanup, onMount } from "solid-js";
import { notify } from "../notifications";
import { animateNavigation } from "../shell/navigation-motion";
import { localizedError } from "../i18n";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/presentation/components/ui/tabs";
import { type AdminPanelProps } from "./types";
import { AccountTab, createAccountControls } from "./AccountTab";
import { PreferencesTab, createPreferencesControls } from "./PreferencesTab";
import { BrandingTab, createBrandingControls } from "./BrandingTab";
import { TopicsTab, createTopicsControls } from "./TopicsTab";
import { AboutTab } from "./AboutTab";
import { PushTab } from "./PushTab";
import { ConnectedDevices } from "../devices/ConnectedDevices";

export function AdminPanel(props: AdminPanelProps) {
  const [tab, setTab] = createSignal("account");
  const panes: Partial<Record<string, HTMLDivElement>> = {};
  const desktop = window.matchMedia("(min-width: 720px)");
  const [vertical, setVertical] = createSignal(desktop.matches);
  onMount(() => {
    const update = () => setVertical(desktop.matches);
    desktop.addEventListener("change", update);
    onCleanup(() => desktop.removeEventListener("change", update));
  });
  const [busy, setBusy] = createSignal(false);
  async function perform(action: () => Promise<void>) {
    setBusy(true);
    try { await action(); }
    catch (cause) { notify.error(localizedError(props.account.language, cause)); }
    finally { setBusy(false); }
  }

  const copyText = (text: string) => notify.copy(text, { success: props.t("common.copied"), error: props.t("notifications.copy_failed") });

  const account = createAccountControls(props, busy, setBusy, perform);
  const preferences = createPreferencesControls(props, perform);
  const branding = createBrandingControls(props, busy, perform, tab);
  const topics = createTopicsControls(props, preferences.language);
  const { language } = preferences;

  function openTab(value: string) {
    if (value === tab()) return;
    setTab(value);
    queueMicrotask(() => animateNavigation(panes[value]));
  }

  return <I18nProvider locale={language()}><Tabs value={tab()} onChange={openTab} orientation={vertical() ? "vertical" : "horizontal"} activationMode="manual" class="tickify-admin">
    <TabsList aria-label={props.t("admin.title")} class="tickify-admin-nav">
      <For each={["account", "devices", "push", "preferences", "branding", "topics", "about"] as const}>{(choice) =>
        <TabsTrigger value={choice} class="tickify-admin-tab">
          {props.t(`admin.${choice}_tab`)}
        </TabsTrigger>}
      </For>
    </TabsList>

    <TabsContent ref={(element) => { panes.account = element; }} value="account" class="tickify-admin-pane">
      <AccountTab account={props.account} t={props.t} controls={account} busy={busy} openTab={openTab} copyText={copyText} />
    </TabsContent>

    <TabsContent ref={(element) => { panes.preferences = element; }} value="preferences" class="tickify-admin-pane">
      <PreferencesTab account={props.account} t={props.t} controls={preferences} busy={busy} active={() => tab() === "preferences"} layoutWidth={props.layoutWidth} onLayoutWidth={props.onLayoutWidth} />
    </TabsContent>

    <TabsContent ref={(element) => { panes.branding = element; }} value="branding" class="tickify-admin-pane">
      <BrandingTab appearance={props.appearance} t={props.t} controls={branding} busy={busy} copyText={copyText} system={props.system} logoURL={props.services.appearance.logoURL} />
    </TabsContent>

    <TabsContent ref={(element) => { panes.devices = element; }} value="devices" class="tickify-admin-pane">
      <ConnectedDevices
        repository={props.services.devices}
        t={props.t}
        language={language()}
        timeZone={props.account.time_zone}
        publicURL={props.system.public_url}
      />
    </TabsContent>

    <TabsContent ref={(element) => { panes.push = element; }} value="push" class="tickify-admin-pane">
      <PushTab services={props.services} t={props.t} language={language()} />
    </TabsContent>

    <TabsContent ref={(element) => { panes.topics = element; }} value="topics" class="tickify-admin-pane">
      <TopicsTab t={props.t} controls={topics} topics={props.topics} topicsStatus={props.topicsStatus} onRefreshTopics={props.onRefreshTopics} />
    </TabsContent>

    <TabsContent ref={(element) => { panes.about = element; }} value="about" class="tickify-admin-pane">
      <AboutTab services={props.services} system={props.system} t={props.t} />
    </TabsContent>
  </Tabs></I18nProvider>;
}
