import type { LocalSettings } from "../../domain/admin";

type StorageAccess = () => Pick<Storage, "getItem" | "setItem">;

const themeKey = "tickify-theme";
const widthKey = "tickify-layout-width";

export function createLocalSettings(storage: StorageAccess = () => window.localStorage): LocalSettings {
  function read(key: string) {
    try { return storage().getItem(key); }
    catch { return null; }
  }

  function write(key: string, value: string) {
    try { storage().setItem(key, value); }
    catch { /* The preference still applies for the current visit. */ }
  }

  return {
    readTheme: () => read(themeKey),
    readLayoutWidth: () => read(widthKey),
    writeTheme: (theme) => write(themeKey, theme),
    writeLayoutWidth: (width) => write(widthKey, String(width)),
  };
}
