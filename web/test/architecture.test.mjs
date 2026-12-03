import assert from "node:assert/strict";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { isAbsolute, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import ts from "typescript";

const web = fileURLToPath(new URL("../", import.meta.url));
const src = resolve(web, "src");
const config = ts.readConfigFile(resolve(web, "tsconfig.json"), ts.sys.readFile);
const { options } = ts.parseJsonConfigFileContent(config.config, ts.sys, web);
const allowed = {
  entry: new Set(["app"]),
  app: new Set(["app", "data", "domain", "presentation"]),
  data: new Set(["data", "domain"]),
  domain: new Set(["domain"]),
  presentation: new Set(["presentation", "domain"]),
};
const transportGlobals = new Set(["fetch", "EventSource", "XMLHttpRequest", "WebSocket", "localStorage", "sessionStorage"]);
const domainGlobals = new Set(["window", "document", "navigator", "globalThis", "FileReader", "Image", "setTimeout", "setInterval", "requestAnimationFrame"]);

function layer(path) {
  const name = relative(src, path).split(sep).join("/");
  if (name === "main.tsx") return "entry";
  const directory = name.split("/")[0];
  return Object.hasOwn(allowed, directory) && directory !== "entry" ? directory : undefined;
}

function resolveImport(specifier, file) {
  const resolved = ts.resolveModuleName(specifier, file, options, ts.sys).resolvedModule;
  if (resolved && !resolved.isExternalLibraryImport) return resolved.resolvedFileName;
  const local = specifier.startsWith("@/") ? resolve(src, specifier.slice(2))
    : specifier.startsWith(".") ? resolve(file, "..", specifier) : undefined;
  return local && existsSync(local) ? local : undefined;
}

function inspect(file, source, resolveModule = resolveImport) {
  const owner = layer(file);
  if (!owner) return ["unclassified source"];
  const violations = [];
  function importEdge(specifier) {
    const destination = resolveModule(specifier, file);
    if (destination) {
      if (!allowed[owner].has(layer(destination))) violations.push(`forbidden import ${specifier}`);
    } else if (owner === "domain" || owner === "data" || specifier.startsWith(".") || specifier.startsWith("@/") || isAbsolute(specifier)) {
      violations.push(`forbidden or unresolved import ${specifier}`);
    }
  }

  if (file.endsWith(".css")) {
    for (const match of source.matchAll(/@import\s+["']([^"']+)["']/g)) importEdge(match[1]);
  }
  if (!/\.[cm]?[jt]sx?$/.test(file)) return violations;
  const ast = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true);

  function checkName(name) {
    if (owner !== "data" && transportGlobals.has(name)) violations.push(`browser transport or storage ${name}`);
    if (owner === "domain" && domainGlobals.has(name)) violations.push(`domain platform dependency ${name}`);
  }

  function visit(node) {
    if ((ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) && node.moduleSpecifier) {
      importEdge(node.moduleSpecifier.text);
    } else if (ts.isImportTypeNode(node) && ts.isLiteralTypeNode(node.argument) && ts.isStringLiteral(node.argument.literal)) {
      importEdge(node.argument.literal.text);
    } else if (ts.isImportEqualsDeclaration(node)) {
      violations.push("import equals declaration");
    } else if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword) {
      const [target] = node.arguments;
      if (target && ts.isStringLiteralLike(target)) importEdge(target.text);
      else violations.push("nonliteral dynamic import");
    } else if (ts.isCallExpression(node) && ts.isIdentifier(node.expression) && node.expression.text === "require") {
      const [target] = node.arguments;
      if (target && ts.isStringLiteralLike(target)) importEdge(target.text);
      else violations.push("nonliteral require");
    }
    if (ts.isIdentifier(node)) checkName(node.text);
    if (ts.isStringLiteralLike(node) && (ts.isElementAccessExpression(node.parent) || ts.isBindingElement(node.parent) ||
      (ts.isComputedPropertyName(node.parent) && ts.isBindingElement(node.parent.parent)))) {
      checkName(node.text);
    }
    ts.forEachChild(node, visit);
  }

  visit(ast);
  return violations;
}

test("dashboard modules obey their layer boundaries", () => {
  const violations = readdirSync(src, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .flatMap((entry) => {
      const file = resolve(entry.parentPath, entry.name);
      return inspect(file, readFileSync(file, "utf8")).map((error) => `${relative(src, file)}: ${error}`);
    });
  assert.deepEqual(violations, []);
});

test("the guard catches forbidden architecture edges and browser dependencies", () => {
  const cases = [
    ["domain/fake.ts", 'import type { Accessor } from "solid-js";', /solid-js/],
    ["presentation/fake.js", 'export const request = () => fetch("/api/v1/admin/account");', /fetch/],
    ["presentation/fake.jsx", 'export { api } from "@/data/http";', /data\/http/],
    ["domain/fake.mjs", 'export { createSignal } from "solid-js";', /solid-js/],
    ["presentation/fake.cjs", 'const data = require("../data/http");', /data\/http/],
    ["domain/fake.ts", 'export type { ApiError } from "@/data/http";', /data\/http/],
    ["domain/fake.ts", 'type Edge = import("../data/http").ApiError;', /data\/http/],
    ["data/fake.ts", 'import { createSignal } from "solid-js";', /solid-js/],
    ["data/fake.ts", 'export { App } from "../presentation/shell/App";', /presentation/],
    ["presentation/fake.ts", 'const value = import("@/data/http");', /data\/http/],
    ["presentation/fake.ts", 'const value = import(path);', /nonliteral/],
    ["presentation/fake.ts", 'const value = window["localStorage"];', /localStorage/],
    ["presentation/fake.ts", 'const { fetch: request } = globalThis;', /fetch/],
    ["presentation/fake.ts", 'const { ["fetch"]: request } = globalThis;', /fetch/],
    ["domain/fake.ts", 'const value = window.document;', /platform dependency/],
    ["fake.ts", 'export {};', /unclassified/],
  ];
  for (const [file, code, error] of cases) {
    assert.match(inspect(resolve(src, file), code).join("\n"), error, code);
  }
});
