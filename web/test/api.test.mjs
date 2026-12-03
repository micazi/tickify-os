import assert from "node:assert/strict";
import { test } from "node:test";
import { ApiError } from "../src/data/http.ts";
import { authAfterLoadFailure } from "../src/domain/failure.ts";

test("a transient server error preserves an active session", () => {
  assert.equal(authAfterLoadFailure(true, new ApiError(500, "server error")), true);
  assert.equal(authAfterLoadFailure(true, new Error("network error")), true);
});

test("an unauthorized response ends the session", () => {
  assert.equal(authAfterLoadFailure(true, new ApiError(401, "expired")), false);
  assert.equal(authAfterLoadFailure(null, new Error("network error")), false);
});
