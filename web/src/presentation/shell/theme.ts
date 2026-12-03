export type TickifyTheme = "tickify-light" | "tickify-dark";

export function resolveTheme(mode: "system" | "light" | "dark", prefersDark: boolean): TickifyTheme {
  return mode === "system" ? (prefersDark ? "tickify-dark" : "tickify-light") : `tickify-${mode}`;
}

export function preferredTheme(saved: string | null, prefersDark: boolean): TickifyTheme {
  if (saved === "tickify-light" || saved === "tickify-dark") return saved;
  return prefersDark ? "tickify-dark" : "tickify-light";
}

export function toggleTheme(current: TickifyTheme): TickifyTheme {
  return current === "tickify-dark" ? "tickify-light" : "tickify-dark";
}
