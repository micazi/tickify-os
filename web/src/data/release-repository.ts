import type { ReleaseRepository } from "../domain/admin.ts";
import { GITHUB_RELEASES_URL, ReleaseCheckError, type LatestRelease } from "../domain/version.ts";

const LATEST_RELEASE_ENDPOINT = "https://api.github.com/repos/micazi/tickify-os/releases/latest";

function safeReleaseURL(raw: unknown): string {
  if (typeof raw !== "string") return GITHUB_RELEASES_URL;
  try {
    const parsed = new URL(raw);
    return parsed.protocol === "https:" ? parsed.toString() : GITHUB_RELEASES_URL;
  } catch {
    return GITHUB_RELEASES_URL;
  }
}

/** Create a ReleaseRepository backed by GitHub's public releases API. */
export function createReleaseRepository(fetchImpl: typeof fetch = fetch): ReleaseRepository {
  return {
    async latestRelease(signal?: AbortSignal): Promise<LatestRelease> {
      const response = await fetchImpl(LATEST_RELEASE_ENDPOINT, {
        headers: { Accept: "application/vnd.github+json" },
        signal,
      });
      if (response.status === 404) {
        throw new ReleaseCheckError("not_found", "No published releases found.");
      }
      if (response.status === 403 || response.status === 429) {
        throw new ReleaseCheckError("rate_limited", "GitHub API rate limit reached.");
      }
      if (!response.ok) {
        throw new ReleaseCheckError("other", `Release check failed (${response.status}).`);
      }
      const payload = (await response.json()) as Record<string, unknown>;
      const tagName = typeof payload.tag_name === "string" ? payload.tag_name.trim() : "";
      if (!tagName) {
        throw new ReleaseCheckError("other", "Release metadata is missing a tag name.");
      }
      return {
        tag_name: tagName,
        html_url: safeReleaseURL(payload.html_url),
        published_at: typeof payload.published_at === "string" ? payload.published_at : undefined,
      };
    },
  };
}

export const releaseRepository: ReleaseRepository = createReleaseRepository();
