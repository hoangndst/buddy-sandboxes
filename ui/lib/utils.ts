import { clsx, twMerge, type ClassValue } from "cn"
import registry from "./appearance/registry.json"
import styleClasses from "./appearance/classes.json"

// Each `cn-*` name maps style ids to classes, taken from the shadcn registry.
// The default style comes first, and a style that omits a name uses the default's classes.
const table: Record<string, Record<string, string>> = styleClasses
const fallback = registry.preferences.style.default
const styles = [fallback, ...registry.styles.map((style) => style.id).filter((id) => id !== fallback)]
const separator = "~"
const twins = new Map(styles.map((id, index) => [id, index]))
const cache = new Map<string, string>()

function needsStyles(input: string) {
  return input.includes("cn-") || input.includes(separator)
}

function split(input: string) {
  const lists: string[][] = styles.map(() => [])
  for (const name of input.split(" ")) {
    if (!name) continue
    if (name.startsWith("cn-") && Object.hasOwn(table, name)) {
      const entry = table[name]
      styles.forEach((id, index) => lists[index].push(entry[id] ?? entry[fallback]))
      continue
    }
    const at = name.indexOf(separator)
    const owner = at > 0 ? twins.get(name.slice(0, at)) : undefined
    if (owner !== undefined) lists[owner].push(name.slice(at + 1))
    else for (const list of lists) list.push(name)
  }
  return lists.map((list) => list.join(" "))
}

// Shared classes stay plain. The rest get a twin prefix that scripts/appearance-loader.mjs scopes in CSS.
// Every list keeps its order, so merging the result again gives the same answer.
function join(merged: string[]) {
  if (merged.every((value) => value === merged[0])) return merged[0]
  const lists = merged.map((value) => value.split(" ").filter(Boolean))
  const twin = (index: number, name: string) => `${styles[index]}${separator}${name}`
  const cursors = lists.map(() => 0)
  const out: string[] = []
  for (const name of lists[0]) {
    const found = lists.map((list, index) => (index === 0 ? cursors[0] : list.indexOf(name, cursors[index])))
    // Do not skip ahead past classes another style still needs later.
    const shared = found.every((at, index) =>
      at >= 0 && !lists[index].slice(cursors[index], at).some((other) => lists[0].includes(other)))
    if (!shared) {
      out.push(twin(0, name))
      cursors[0]++
      continue
    }
    found.forEach((at, index) => {
      for (; cursors[index] < at; cursors[index]++) out.push(twin(index, lists[index][cursors[index]]))
      cursors[index]++
    })
    out.push(name)
  }
  lists.forEach((list, index) => {
    for (; cursors[index] < list.length; cursors[index]++) out.push(twin(index, list[cursors[index]]))
  })
  return out.join(" ")
}

function resolve(input: string, merge: boolean) {
  const key = (merge ? "m" : "j") + input
  const hit = cache.get(key)
  if (hit !== undefined) return hit
  const lists = split(input)
  const result = join(merge ? lists.map((list) => twMerge(list)) : lists.map((list) => clsx(list)))
  if (cache.size > 2000) cache.clear()
  cache.set(key, result)
  return result
}

export function cn(...inputs: ClassValue[]): string {
  const input = clsx(inputs)
  return needsStyles(input) ? resolve(input, true) : twMerge(input)
}

// Expands `cn-*` names without merging, for variant helpers that callers use directly.
export function styled<A extends unknown[]>(variants: (...args: A) => string) {
  return (...args: A) => resolve(clsx(variants(...args)), false)
}
