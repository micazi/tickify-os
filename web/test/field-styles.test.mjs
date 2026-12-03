import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");

test("text fields, select, and password frame consume the same control styling", () => {
  assert.match(read("../src/presentation/style.css"), /components\/ui\/field\.css/);
  const css = read("../src/presentation/components/ui/field.css");
  const [, frame, declarations] = css.match(/([^{}]+)\{(\s*border: var\(--field-border-width\) solid var\(--field-border\)[^{}]+)\}/) ?? [];
  for (const slot of ["input", "textarea", "select-trigger", "input-group"]) {
    assert.ok(frame?.includes(`data-slot="${slot}"`), `${slot} uses the shared frame`);
  }
  assert.match(declarations ?? "", /border-radius: var\(--field-radius\)/);
  assert.match(css, /data-slot="input-group"\]:has\(\[data-slot="input-group-control"\]:focus-visible\)/);
  assert.match(read("../src/presentation/components/PasswordField.tsx"), /<Field\b[\s\S]*<InputGroupInput\b/);
});

test("single-line fields share an exact height and multiline fields can grow", () => {
  const css = read("../src/presentation/components/ui/field.css");
  const single = css.match(/([^{}]+)\{\s*block-size: var\(--field-height\)/)?.[1];
  for (const slot of ["input", "select-trigger", "input-group"]) {
    assert.ok(single?.includes(`data-slot="${slot}"`), `${slot} uses the single-line height`);
  }
  assert.ok(!single?.includes('data-slot="textarea"'));
  assert.match(css, /min-block-size: var\(--field-textarea-min-height\)/);
  assert.doesNotMatch(read("../src/presentation/styles/base.css").match(/\.z-select-trigger \{[^}]+\}/)?.[0] ?? "", /h-7|rounded-/);
});

test("searchable dropdowns use the shared field frame and wrap selected chips", () => {
  const css = read("../src/presentation/components/ui/field.css");
  const [, frame] = css.match(/([^{}]+)\{(\s*border: var\(--field-border-width\) solid var\(--field-border\)[^{}]+)\}/) ?? [];
  assert.ok(frame?.includes('data-slot="combobox-chips"'));
  assert.match(css, /\[data-slot="combobox-chips"\]\s*\{\s*min-block-size: var\(--field-height\)/);
  assert.match(css, /\[data-slot="combobox-chip-input"\]\s*\{\s*font-size: var\(--field-font-size\)/);
  assert.match(css, /\[data-slot="combobox-chips"\]:has\(\[data-slot="combobox-chip-input"\]:focus-visible\)/);
  assert.match(css, /\[data-slot="combobox-chip-input"\]::placeholder\s*\{\s*color: var\(--muted-foreground\)/);
  const base = read("../src/presentation/styles/base.css").match(/\.z-combobox-chips \{[^}]+\}/)?.[0] ?? "";
  assert.match(base, /flex-wrap/);
  assert.doesNotMatch(base, /border-input|focus-within:|min-h-/);
  assert.doesNotMatch(read("../src/presentation/feed/FeedFilterCombobox.tsx"), /<ComboboxChips\s+class=/);
});

test("brand color swatch matches the shared single-line field height", () => {
  const style = read("../src/presentation/style.css");
  const swatchBlock = style.match(/\.tickify-color-swatch\s*\{[^}]+\}/)?.[0] ?? "";
  assert.match(swatchBlock, /width:\s*var\(--field-height\)/);
  assert.match(swatchBlock, /height:\s*var\(--field-height\)/);
  assert.match(swatchBlock, /border-radius:\s*50%/);
});
