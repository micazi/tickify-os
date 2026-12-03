import type { AccountRepository, AdminSession, AppearanceRepository } from "../domain/admin";
import { api } from "./http";

export const accountRepository: AccountRepository = {
  signIn: (username, password, code) => api("/api/v1/session", {
    method: "POST", body: JSON.stringify({ username, password, code }),
  }),
  system: () => api("/api/v1/admin/system"),
  account: () => api("/api/v1/admin/account"),
  sessions: async () => (await api<{ sessions: AdminSession[] }>("/api/v1/admin/sessions")).sessions,
  savePreferences: (language, theme_mode, time_zone) =>
    api("/api/v1/admin/preferences", { method: "PUT", body: JSON.stringify({ language, theme_mode, time_zone }) }),
  changePassword: (current_password, new_password) =>
    api("/api/v1/admin/account/password", { method: "PUT", body: JSON.stringify({ current_password, new_password }) }),
  startTwoFactor: (password) =>
    api("/api/v1/admin/2fa/setup", { method: "POST", body: JSON.stringify({ password }) }),
  confirmTwoFactor: (code) =>
    api("/api/v1/admin/2fa/confirm", { method: "POST", body: JSON.stringify({ code }) }),
  disableTwoFactor: (password, code) =>
    api("/api/v1/admin/2fa", { method: "DELETE", body: JSON.stringify({ password, code }) }),
  regenerateRecoveryCodes: (password, code) =>
    api("/api/v1/admin/2fa/recovery-codes", { method: "POST", body: JSON.stringify({ password, code }) }),
  revokeOtherSessions: () => api("/api/v1/admin/sessions/revoke-others", { method: "POST" }),
  signOut: () => api("/api/v1/session/logout", { method: "POST" }),
};

const logoPath = (mode: string) => `/api/v1/admin/appearance/logo/${mode}`;

export const appearanceRepository: AppearanceRepository = {
  appearance: () => api("/api/v1/appearance"),
  saveColors: (light_primary, dark_primary) =>
    api("/api/v1/admin/appearance/colors", { method: "PUT", body: JSON.stringify({ light_primary, dark_primary }) }),
  saveLogo: (mode, mime_type, data) =>
    api(logoPath(mode), { method: "PUT", body: JSON.stringify({ mime_type, data }) }),
  resetLogo: (mode) => api(logoPath(mode), { method: "DELETE" }),
  logoURL: (mode, version = 0) => `/api/v1/appearance/logo/${mode}?v=${version}`,
};
