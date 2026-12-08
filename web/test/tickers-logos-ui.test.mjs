import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const root = new URL("../../", import.meta.url);
const read = (path) => readFileSync(new URL(path, root), "utf8");

test("ticker workspace keeps its list without a nested registered-tickers card", () => {
  const app = read("web/src/presentation/tickers/TickerPanel.tsx");
  assert.doesNotMatch(app, /tickers\.registered/);
  assert.match(app, /each=\{tickers\(\)\} fallback=/);
  assert.match(app, /tickers\.none/);
  assert.match(app, /tickers\.add/);
  assert.match(app, /border-b border-border py-4 last:border-0/);
});

test("button interactions avoid transforms and shadows while selected states remain", () => {
  const css = read("web/src/presentation/styles/base.css");
  const button = css.split("/* MARK: Button */")[1].split("/* MARK: Button Group */")[0];
  assert.doesNotMatch(button, /active:|transform|box-shadow/);
  assert.match(button, /aria-expanded:/);
  const tabs = read("web/src/presentation/components/ui/tabs.tsx");
  assert.doesNotMatch(tabs, /hover:text-foreground|transition-all/);
  assert.match(tabs, /data-selected/);
  const accordion = read("web/src/presentation/components/ui/accordion.tsx");
  assert.doesNotMatch(accordion, /accordion-trigger[^\n]*transition-all/);
  const base = read("web/src/presentation/styles/base.css");
  const accordionTrigger = base.split(".z-accordion-trigger {")[1].split("}")[0];
  const selectTrigger = base.split(".z-select-trigger {")[1].split("}")[0];
  assert.doesNotMatch(accordionTrigger, /hover:underline/);
  assert.doesNotMatch(selectTrigger, /hover:|transition/);
  assert.match(base, /\.z-accordion-content[\s\S]*data-expanded:animate-accordion-down/);
});

test("logo editor uses local drafts, shared controls, localized file labels, and explicit save", () => {
  const admin = read("web/src/presentation/admin/BrandingTab.tsx");
  assert.match(admin, /logoDrafts/);
  assert.match(admin, /logoFileRefs/);
  assert.match(admin, /admin\.choose_file/);
  assert.match(admin, /admin\.no_file_chosen/);
  assert.match(admin, /admin\.logo_save/);
  assert.equal([...admin.matchAll(/props\.t\("admin\.logo_save"\)/g)].length, 1);
  assert.match(admin, /disabled=\{!canSaveLogos\(\)\} onClick=\{saveLogos\}/);
  assert.match(admin, /logoDecoding\(\)\[choice\]/);
  assert.match(admin, /aria-describedby=\{`admin-\$\{choice\}-logo-status`\}/);
  assert.match(admin, /role="status" aria-live="polite"/);
  assert.match(admin, /variant="ghost"\s+size="sm"\s+disabled=\{busy\(\)\}\s+aria-describedby=/);
  assert.doesNotMatch(admin, /space-y-3 border-b border-border/);
  assert.match(admin, /accept="image\/png,image\/webp"/);
  assert.match(admin, /<Button[^>]*variant="ghost"[^>]*size="icon-sm"[^>]*aria-label=/s);
  assert.doesNotMatch(admin, /uploadLogo\(/);
  for (const locale of ["en", "es", "it"]) {
    const json = JSON.parse(read(`web/src/presentation/locales/${locale}.json`));
    for (const key of ["admin.choose_file", "admin.no_file_chosen", "admin.logo_save", "admin.logo_discard", "admin.logo_preview_loading"]) {
      assert.ok(json[key], `${locale} has ${key}`);
    }
  }
});

test("brand logo keeps a fixed height, automatic width, and left alignment", () => {
  const css = read("web/src/presentation/style.css");
  assert.match(css, /\.tickify-topbar-brand \.tickify-logo\s*\{[^}]*width:\s*auto[^}]*height:\s*\d+px/s);
  assert.match(css, /\.tickify-topbar-brand\s*\{[^}]*text-align:\s*left/s);
});

test("branding renders the Tickify name when a logo cannot load", () => {
  const app = read("web/src/presentation/shell/App.tsx");
  const admin = read("web/src/presentation/admin/BrandingTab.tsx");
  assert.match(app, /fallback=\{<span[^>]*>\{t\("app.name"\)\}/);
  assert.match(app, /<img[^>]*onError=/);
  assert.match(admin, /fallback=\{<span[^>]*>\{props.t\("app.name"\)\}/);
  assert.match(admin, /<img[^>]*onError=/);
});

test("mobile scales down the branding logo and centers top and admin tabbars", () => {
  const css = read("web/src/presentation/style.css");
  assert.match(css, /@media \(max-width:\s*640px\)[\s\S]*\.tickify-topbar-brand \.tickify-logo\s*\{\s*height:\s*32px;\s*\}/);
  assert.match(css, /@media \(max-width:\s*640px\)[\s\S]*\.tickify-topbar-actions:has\(\.tickify-topbar-nav\)\s*\{\s*width:\s*100%;\s*justify-content:\s*center;\s*\}/);
  assert.match(css, /@media \(max-width:\s*640px\)[\s\S]*\.tickify-topbar-nav\s*\{\s*justify-content:\s*center;\s*\}/);
  assert.match(css, /@media \(max-width:\s*719px\)[\s\S]*\.tickify-admin-nav\s*\{\s*justify-content:\s*center;\s*\}[\s\S]*\.tickify-admin-tab\s*\{\s*justify-content:\s*center;\s*\}/);
});
