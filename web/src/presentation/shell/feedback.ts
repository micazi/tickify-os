import type { Language } from "../../domain/admin";

export type DashboardFeedback = {
  t: (key: string, values?: Record<string, string | number>) => string;
  language: () => Language;
  busy: () => boolean;
  setBusy: (value: boolean) => void;
  error: () => string;
  setError: (value: string) => void;
  showError: (message: string) => void;
  copyText: (text: string) => Promise<unknown>;
};
