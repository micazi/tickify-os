export type FailureKind = "unauthorized" | "conflict" | "other";

export class DashboardFailure extends Error {
  readonly kind: FailureKind;

  constructor(kind: FailureKind, message: string) {
    super(message);
    this.kind = kind;
  }
}

export function isDashboardFailure(cause: unknown, kind: FailureKind): boolean {
  return cause instanceof DashboardFailure && cause.kind === kind;
}

export function authAfterLoadFailure(previous: boolean | null, cause: unknown): boolean {
  return previous === true && !isDashboardFailure(cause, "unauthorized");
}
