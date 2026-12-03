import type { DashboardServices } from "../../domain/services";
import { createEffect, createSignal, onCleanup, onMount } from "solid-js";
import { resolveTheme, toggleTheme, type TickifyTheme } from "./theme";
import { normalizeLayoutWidth } from "./layout";
import { localizedError } from "../i18n";

import type { createSessionController } from "./session";

type SessionSettings = Pick<ReturnType<typeof createSessionController>,
  "account" | "appearance" | "language" | "updateAccount" | "sessionGeneration" | "currentSession"
>;

export function createShellSettings(services: Pick<DashboardServices, "account" | "settings">, session: SessionSettings, showError: (message: string) => void) {
  const { account, appearance, language, updateAccount, sessionGeneration, currentSession } = session;
  const [theme, setTheme] = createSignal<TickifyTheme>(document.documentElement.dataset.theme as TickifyTheme || "tickify-light");
  const [layoutWidth, setLayoutWidth] = createSignal(normalizeLayoutWidth(services.settings.readLayoutWidth()));
  createEffect(() => {
    const selected = account()?.theme_mode;
    if (selected) {
      const resolved = resolveTheme(selected, window.matchMedia("(prefers-color-scheme: dark)").matches);
      document.documentElement.dataset.theme = resolved;
      document.documentElement.classList.toggle("dark", resolved === "tickify-dark");
      setTheme(resolved);
    }
  });
  createEffect(() => {
    const current = appearance();
    if (!current) return;
    const dark = theme() === "tickify-dark";
    document.documentElement.style.setProperty("--primary", dark ? current.dark_primary : current.light_primary);
    document.documentElement.style.setProperty("--primary-foreground", dark ? current.dark_content : current.light_content);
  });
  createEffect(() => { document.documentElement.lang = language(); document.documentElement.dir = "ltr"; });

  function changeLayoutWidth(value: number) {
    const width = normalizeLayoutWidth(value);
    setLayoutWidth(width);
    services.settings.writeLayoutWidth(width);
  }

  async function switchTheme() {
    const next = toggleTheme(theme());
    document.documentElement.dataset.theme = next;
    document.documentElement.classList.toggle("dark", next === "tickify-dark");
    setTheme(next);
    services.settings.writeTheme(next);
    const current = account();
    if (!current) return;
    // Signed in, the header toggle and the Preferences theme mode are the same setting.
    const epoch = sessionGeneration();
    try {
      const saved = await services.account.savePreferences(current.language, next === "tickify-dark" ? "dark" : "light", current.time_zone);
      if (currentSession(epoch)) updateAccount(saved);
    } catch (cause) {
      if (currentSession(epoch)) showError(localizedError(language(), cause));
    }
  }

  onMount(() => {
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const update = () => {
      if (account()?.theme_mode !== "system") return;
      const resolved = resolveTheme("system", media.matches);
      document.documentElement.dataset.theme = resolved;
      document.documentElement.classList.toggle("dark", resolved === "tickify-dark");
      setTheme(resolved);
    };
    media.addEventListener("change", update);
    onCleanup(() => media.removeEventListener("change", update));
  });
  return { theme, layoutWidth, changeLayoutWidth, switchTheme };
}
