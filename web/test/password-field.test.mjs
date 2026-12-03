import assert from "node:assert/strict";
import { test } from "node:test";
import { passwordPresentation } from "../src/presentation/components/password-field.ts";

test("password visibility changes its input type and accessible action", () => {
  assert.deepEqual(passwordPresentation(false, "Show password", "Hide password"), {
    type: "password", action: "Show password",
  });
  assert.deepEqual(passwordPresentation(true, "Show password", "Hide password"), {
    type: "text", action: "Hide password",
  });
});
