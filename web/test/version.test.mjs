import assert from "node:assert/strict";
import { test } from "node:test";
import { compareAppVersions, normalizeReleaseTag, ReleaseCheckError } from "../src/domain/version.ts";
import { createReleaseRepository } from "../src/data/release-repository.ts";

test("compareAppVersions strips v prefixes and +build metadata", () => {
  assert.equal(compareAppVersions("1.0.0+261201", "v1.0.0"), "up_to_date");
  assert.equal(compareAppVersions("1.0.0+261201", "v1.0.1"), "update_available");
  assert.equal(compareAppVersions("1.2.0", "v1.1.9"), "up_to_date");
  assert.equal(compareAppVersions("1.0.0-rc.1", "v1.0.0"), "update_available");
  assert.equal(compareAppVersions("1.0.0", "v1.0.0-rc.1"), "up_to_date");
  assert.equal(compareAppVersions("dev", "v1.0.0"), "unknown");
  assert.equal(compareAppVersions("1.0.0", "not-a-version"), "unknown");
});

test("normalizeReleaseTag trims whitespace and leading v", () => {
  assert.equal(normalizeReleaseTag("  v1.0.1 "), "1.0.1");
  assert.equal(normalizeReleaseTag("V2.0.0"), "2.0.0");
  assert.equal(normalizeReleaseTag("1.0.0"), "1.0.0");
});

test("releaseRepository fetches latest GitHub release without credentials", async () => {
  let calledURL = "";
  let calledInit;
  const repo = createReleaseRepository(async (url, init) => {
    calledURL = String(url);
    calledInit = init;
    return new Response(JSON.stringify({
      tag_name: "v1.1.0",
      html_url: "https://github.com/micazi/tickify-os/releases/tag/v1.1.0",
      published_at: "2026-12-02T00:00:00Z",
    }), { status: 200, headers: { "Content-Type": "application/json" } });
  });

  const release = await repo.latestRelease();
  assert.equal(calledURL, "https://api.github.com/repos/micazi/tickify-os/releases/latest");
  assert.equal(calledInit?.credentials, undefined);
  assert.deepEqual(release, {
    tag_name: "v1.1.0",
    html_url: "https://github.com/micazi/tickify-os/releases/tag/v1.1.0",
    published_at: "2026-12-02T00:00:00Z",
  });
});

test("releaseRepository classifies 404 and rate-limit responses", async () => {
  const notFound = createReleaseRepository(async () => new Response("{}", { status: 404 }));
  await assert.rejects(() => notFound.latestRelease(), (err) => err instanceof ReleaseCheckError && err.kind === "not_found");

  const rateLimited = createReleaseRepository(async () => new Response("{}", { status: 403 }));
  await assert.rejects(() => rateLimited.latestRelease(), (err) => err instanceof ReleaseCheckError && err.kind === "rate_limited");
});
