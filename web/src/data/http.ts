import { DashboardFailure } from "../domain/failure.ts";

export class ApiError extends DashboardFailure {
  readonly status: number;

  constructor(status: number, message: string) {
    super(status === 401 ? "unauthorized" : status === 409 ? "conflict" : "other", message);
    this.status = status;
  }
}

export async function api<T>(path: string, options?: RequestInit): Promise<T> {
  const response = await fetch(path, {
    credentials: "same-origin",
    ...options,
    headers: { "Content-Type": "application/json", ...options?.headers },
  });
  if (!response.ok) {
    const error = await response.json().catch(() => null);
    throw new ApiError(response.status, error?.detail ?? error?.title ?? `Request failed (${response.status})`);
  }
  return response.status === 204 ? (undefined as T) : response.json();
}
