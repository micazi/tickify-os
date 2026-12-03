import type { LatestRelease } from "./version";

export type Language = string;
export type ThemeMode = "system" | "light" | "dark";
export type LogoMode = "light" | "dark";

export type AdminAccount = {
  username: string;
  language: Language;
  theme_mode: ThemeMode;
  time_zone: string;
  totp_enabled: boolean;
  recovery_codes_remaining: number;
};

export type Appearance = {
  light_primary: string;
  dark_primary: string;
  light_content: string;
  dark_content: string;
  light_logo: boolean;
  dark_logo: boolean;
  version: number;
};

export type SystemInfo = { public_url: string; version: string };

export interface ReleaseRepository {
  latestRelease(signal?: AbortSignal): Promise<LatestRelease>;
}

export type AdminSession = {
  user_agent: string;
  created_at: string;
  expires_at: string;
  current: boolean;
};

export interface AccountRepository {
  signIn(username: string, password: string, code: string): Promise<{ requires_2fa?: boolean }>;
  system(): Promise<SystemInfo>;
  account(): Promise<AdminAccount>;
  sessions(): Promise<AdminSession[]>;
  savePreferences(language: Language, mode: ThemeMode, timeZone: string): Promise<AdminAccount>;
  changePassword(current: string, next: string): Promise<void>;
  startTwoFactor(password: string): Promise<{ secret: string; uri: string }>;
  confirmTwoFactor(code: string): Promise<{ recovery_codes: string[] }>;
  disableTwoFactor(password: string, code: string): Promise<void>;
  regenerateRecoveryCodes(password: string, code: string): Promise<{ recovery_codes: string[] }>;
  revokeOtherSessions(): Promise<void>;
  signOut(): Promise<void>;
}

export interface AppearanceRepository {
  appearance(): Promise<Appearance>;
  saveColors(light: string, dark: string): Promise<Appearance>;
  saveLogo(mode: LogoMode, mime: string, base64: string): Promise<Appearance>;
  resetLogo(mode: LogoMode): Promise<Appearance>;
  logoURL(mode: LogoMode, version?: number): string;
}

export interface LocalSettings {
  readTheme(): string | null;
  readLayoutWidth(): string | null;
  writeTheme(theme: string): void;
  writeLayoutWidth(width: number): void;
}
