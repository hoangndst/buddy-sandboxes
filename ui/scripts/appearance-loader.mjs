// Finishes the Tailwind output from lib/appearance/registry.json.
// 1. Gives Tailwind utilities one twin per style (`mira~p-2`) inside the same rule. Twins keep the
//    utility's place in the cascade and its specificity, so lib/utils.ts can merge classes for every
//    style at once and the page shows the active one.
// 2. Adds the color and shape tokens of every theme and style.
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { twMerge } from "cn";
import { appearanceCss, styleScope } from "../lib/appearance/css.mjs";

const ident = String.raw`(?:\\[0-9a-fA-F]{1,6} ?|\\.|[\w-]|[^\x00-\x7f])+`;
const token = new RegExp(String.raw`\[(?:\\.|[^\]\\])*\]|(?<!\\)\.(${ident})`, "g");

function unescape(name) {
  return name.replace(/\\([0-9a-fA-F]{1,6}) ?|\\(.)/g, (_, hex, ch) => (hex ? String.fromCodePoint(parseInt(hex, 16)) : ch));
}

function twinName(name) {
  // After a prefix, a leading digit or dash needs no escape.
  return name.replace(/^\\([0-9a-fA-F]{1,6}) ?/, (_, hex) => String.fromCodePoint(parseInt(hex, 16))).replace(/^\\-/, "-");
}

function expand(selector, wanted, twins) {
  return selector.replace(token, (match, name) => {
    if (!name) return match;
    const raw = unescape(name);
    if (!wanted(raw)) return match;
    const twin = twinName(name);
    return `:is(.${name},${twins.map(({ id, scope }) => `.${id}\\~${twin}${scope}`).join(",")})`;
  });
}

function addTwins(css, wanted, twins = []) {
  const start = css.indexOf("@layer utilities {");
  if (start < 0) return css;
  let i = css.indexOf("{", start) + 1;
  let out = css.slice(0, i);
  let last = i;
  let seg = i;
  let atRules = 0;
  let depth = 0;
  while (i < css.length) {
    const ch = css[i];
    if (ch === "\\") { i += 2; continue; }
    if (ch === '"' || ch === "'") {
      i++;
      while (i < css.length && css[i] !== ch) i += css[i] === "\\" ? 2 : 1;
      i++;
      continue;
    }
    if (ch === "{") {
      if (depth > 0) depth++;
      else {
        const head = css.slice(seg, i);
        if (head.trim().startsWith("@")) atRules++;
        else {
          out += css.slice(last, seg) + expand(head, wanted, twins);
          last = i;
          depth = 1;
        }
      }
      seg = i + 1;
    } else if (ch === "}") {
      if (depth > 0) depth--;
      else if (atRules > 0) atRules--;
      else break;
      seg = i + 1;
    } else if (ch === ";") seg = i + 1;
    i++;
  }
  return out + css.slice(last);
}

function differing(table, ids, fallback) {
  const diff = new Set();
  for (const entry of Object.values(table)) {
    const lists = ids.map((id) => new Set((entry[id] ?? entry[fallback]).split(" ").filter(Boolean)));
    for (const list of lists) for (const name of list) if (lists.some((other) => !other.has(name))) diff.add(name);
  }
  return diff;
}

// A class needs twins when the styles disagree on it, or when such a class can replace it in a merge.
function withConflicts(diff, names) {
  const wanted = new Set(diff);
  let frontier = [...diff];
  while (frontier.length) {
    const later = twMerge(frontier.join(" "));
    frontier = [];
    for (const name of names) {
      if (wanted.has(name)) continue;
      if (twMerge(name, later).split(" ")[0] !== name) {
        wanted.add(name);
        frontier.push(name);
      }
    }
  }
  return wanted;
}

export default function appearanceLoader(css) {
  if (!css.includes("@layer utilities {")) return css;
  const root = this.rootContext || process.cwd();
  const read = (name) => {
    const file = path.join(root, "lib", "appearance", name);
    this.addDependency(file);
    return JSON.parse(fs.readFileSync(file, "utf8"));
  };
  this.addDependency(path.join(root, "lib", "appearance", "css.mjs"));
  const registry = read("registry.json");
  const twins = registry.styles.map(({ id }) => ({ id, scope: styleScope(registry, id) }));
  const names = new Set();
  addTwins(css, (name) => {
    names.add(name);
    return false;
  });
  const diff = differing(read("classes.json"), twins.map(({ id }) => id), registry.preferences.style.default);
  const wanted = withConflicts(diff, names);
  const result = `${addTwins(css, (name) => wanted.has(name), twins)}\n${appearanceCss(registry)}`;
  if (process.env.NODE_ENV !== "production") return result;
  // Minify the way @tailwindcss/turbopack would have, using its own copy of @tailwindcss/node.
  const from = fs.realpathSync(createRequire(import.meta.url).resolve("@tailwindcss/turbopack"));
  const { optimize } = createRequire(from)("@tailwindcss/node");
  return optimize(result, { minify: true }).code;
};
