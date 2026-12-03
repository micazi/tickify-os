import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { preferredTheme, resolveTheme, toggleTheme } from "../src/presentation/shell/theme.ts";

const root = new URL("../../", import.meta.url);
const read = (path) => readFileSync(new URL(path, root), "utf8");

function luminance(hex) {
  const channels = hex.match(/[0-9a-f]{2}/gi).map((part) => parseInt(part, 16) / 255);
  const [r, g, b] = channels.map((value) => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a, b) {
  const values = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (values[0] + 0.05) / (values[1] + 0.05);
}

test("theme selection honors a saved choice and system preference", () => {
  assert.equal(preferredTheme("tickify-dark", false), "tickify-dark");
  assert.equal(preferredTheme("tickify-light", true), "tickify-light");
  assert.equal(preferredTheme(null, true), "tickify-dark");
  assert.equal(preferredTheme("invalid", false), "tickify-light");
  assert.equal(toggleTheme("tickify-dark"), "tickify-light");
  assert.equal(resolveTheme("system", true), "tickify-dark");
  assert.equal(resolveTheme("system", false), "tickify-light");
  assert.equal(resolveTheme("dark", false), "tickify-dark");
});

test("Zaidan theme tokens keep core text and actions readable", () => {
  const css = read("web/src/presentation/styles/tickify-theme.css");
  for (const [name, block] of [["light", css.split(".dark {")[0]], ["dark", css.split(".dark {")[1].split("@theme inline")[0]]]) {
    const color = (token) => block.match(new RegExp(`${token}:\\s*(#[0-9a-fA-F]{6})`))?.[1];
    assert.ok(contrast(color("--foreground"), color("--background")) >= 7, `${name} body contrast`);
    assert.ok(contrast(color("--card-foreground"), color("--card")) >= 7, `${name} card contrast`);
    for (const role of ["primary", "secondary", "accent", "destructive", "success", "warning", "info"]) {
      assert.ok(contrast(color(`--${role}-foreground`), color(`--${role}`)) >= 4.5, `${name} ${role} contrast`);
    }
    assert.notEqual(color("--card"), color("--background"));
  }
});

test("top navigation text stays readable on the bar and selected fill", () => {
  const css = read("web/src/presentation/styles/tickify-theme.css");
  const light = css.split(".dark {")[0];
  const dark = css.split(".dark {")[1].split("@theme inline")[0];
  for (const [name, block] of [["light", light], ["dark", dark]]) {
    const color = (token) => block.match(new RegExp(`${token}:\\s*(#[0-9a-fA-F]{6})`))?.[1];
    assert.ok(contrast(color("--muted-foreground"), color("--card")) >= 4.5, `${name} navigation text`);
    assert.ok(contrast(color("--foreground"), color("--secondary")) >= 4.5, `${name} selected navigation text`);
  }
});

test("logo variants are standalone SVGs with only the first i dot green", () => {
  for (const variant of ["light", "dark", "mono-light", "mono-dark"]) {
    const svg = read(`web/test/fixtures/brand/logos/tickify-wordmark-${variant}.svg`);
    assert.match(svg, /<svg[^>]+viewBox=/);
    assert.match(svg, /<path /);
    assert.doesNotMatch(svg, /<text|<image|href=/);
    assert.doesNotMatch(svg, /NaN|Infinity/);
    assert.match(svg, /aria-label="Tickify"/);
  }
  const light = read("web/test/fixtures/brand/logos/tickify-wordmark-light.svg");
  const dark = read("web/test/fixtures/brand/logos/tickify-wordmark-dark.svg");
  assert.match(light, /#00C65A/);
  assert.match(dark, /#00C65A/);
  assert.equal((light.match(/#00C65A/g) ?? []).length, 1);
  assert.equal((dark.match(/#00C65A/g) ?? []).length, 1);
  assert.doesNotMatch(read("web/test/fixtures/brand/logos/tickify-wordmark-mono-light.svg"), /#00C65A/);
  assert.doesNotMatch(read("web/test/fixtures/brand/logos/tickify-wordmark-mono-dark.svg"), /#00C65A/);
  assert.match(light, /#00345F/);
  assert.match(dark, /#F1F8FC/);
});

test("motion respects reduced-motion preferences", () => {
  assert.match(read("web/src/presentation/style.css"), /prefers-reduced-motion:\s*reduce/);
});
