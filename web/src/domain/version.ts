export const GITHUB_REPO_URL = "https://github.com/micazi/tickify-os";
export const GITHUB_RELEASES_URL = "https://github.com/micazi/tickify-os/releases";
export const TICKIFY_WEBSITE_URL = "https://tickify.dev";
export const AGPL_LICENSE_URL = "https://www.gnu.org/licenses/agpl-3.0.html";
export const AUTHOR_URL = "https://micazi.dev";

export type LatestRelease = {
  tag_name: string;
  html_url: string;
  published_at?: string;
};

export type ReleaseCheckErrorKind = "not_found" | "rate_limited" | "other";

export class ReleaseCheckError extends Error {
  readonly kind: ReleaseCheckErrorKind;

  constructor(kind: ReleaseCheckErrorKind, message: string) {
    super(message);
    this.kind = kind;
  }
}

export type UpdateCheckOutcome = "up_to_date" | "update_available" | "unknown";

type ParsedSemver = {
  major: number;
  minor: number;
  patch: number;
  prerelease: string[];
};

/** Normalize a release tag by trimming whitespace and stripping a leading v/V prefix. */
export function normalizeReleaseTag(tag: string): string {
  return tag.trim().replace(/^[vV]/, "");
}

/** Parse a SemVer string (ignoring leading v/V and +build metadata). */
export function parseSemver(raw: string): ParsedSemver | undefined {
  const withoutBuild = normalizeReleaseTag(raw).split("+", 1)[0];
  if (!withoutBuild) return undefined;
  const dashIndex = withoutBuild.indexOf("-");
  const core = dashIndex === -1 ? withoutBuild : withoutBuild.slice(0, dashIndex);
  const pre = dashIndex === -1 ? "" : withoutBuild.slice(dashIndex + 1);
  const parts = core.split(".");
  if (parts.length !== 3 || parts.some((part) => !/^\d+$/.test(part))) return undefined;
  const [major, minor, patch] = parts.map((part) => Number(part));
  const prerelease = pre ? pre.split(".").filter(Boolean) : [];
  if (dashIndex !== -1 && prerelease.length === 0) return undefined;
  return { major, minor, patch, prerelease };
}

function comparePrerelease(a: string[], b: string[]): number {
  if (a.length === 0 && b.length === 0) return 0;
  if (a.length === 0) return 1;
  if (b.length === 0) return -1;
  const limit = Math.max(a.length, b.length);
  for (let i = 0; i < limit; i++) {
    const left = a[i];
    const right = b[i];
    if (left === undefined) return -1;
    if (right === undefined) return 1;
    if (left === right) continue;
    const leftNum = /^\d+$/.test(left);
    const rightNum = /^\d+$/.test(right);
    if (leftNum && rightNum) return Number(left) - Number(right);
    if (leftNum !== rightNum) return leftNum ? -1 : 1;
    return left < right ? -1 : 1;
  }
  return 0;
}

/** Compare the running Tickify OS version against the latest GitHub release tag. */
export function compareAppVersions(current: string, latest: string): UpdateCheckOutcome {
  const parsedCurrent = parseSemver(current);
  const parsedLatest = parseSemver(latest);
  if (!parsedCurrent || !parsedLatest) return "unknown";

  if (parsedLatest.major !== parsedCurrent.major) {
    return parsedLatest.major > parsedCurrent.major ? "update_available" : "up_to_date";
  }
  if (parsedLatest.minor !== parsedCurrent.minor) {
    return parsedLatest.minor > parsedCurrent.minor ? "update_available" : "up_to_date";
  }
  if (parsedLatest.patch !== parsedCurrent.patch) {
    return parsedLatest.patch > parsedCurrent.patch ? "update_available" : "up_to_date";
  }
  return comparePrerelease(parsedLatest.prerelease, parsedCurrent.prerelease) > 0
    ? "update_available"
    : "up_to_date";
}
