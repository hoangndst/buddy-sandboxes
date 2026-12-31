"use client";

import { useSyncExternalStore } from "react";
import { allPreferences, switchingAttribute, type AppearanceOption, type Preference } from "@/lib/appearance";

const changeEvent = "buddy-appearance-change";
// Holds choices when the browser blocks storage.
const unsaved = new Map<string, string>();

function subscribe(notify: () => void) {
  window.addEventListener(changeEvent, notify);
  return () => window.removeEventListener(changeEvent, notify);
}

// Each choice is mirrored to a data attribute on <html>. The default leaves the attribute off.
function current<T extends AppearanceOption>(preference: Preference<T>) {
  return preference.find(document.documentElement.getAttribute(preference.attribute));
}

function apply(preference: Preference, id: string) {
  const root = document.documentElement;
  if (current(preference).id !== id) {
    root.setAttribute(switchingAttribute, "");
    if (id === preference.fallback) root.removeAttribute(preference.attribute);
    else root.setAttribute(preference.attribute, id);
    // Commit the new look before transitions come back.
    void getComputedStyle(document.body).color;
    requestAnimationFrame(() => root.removeAttribute(switchingAttribute));
  }
  window.dispatchEvent(new Event(changeEvent));
}

export function setAppearance(preference: Preference, value: unknown) {
  const { id } = preference.find(value);
  try {
    if (id === preference.fallback) localStorage.removeItem(preference.storageKey);
    else localStorage.setItem(preference.storageKey, id);
    unsaved.delete(preference.storageKey);
  } catch {
    unsaved.set(preference.storageKey, id);
  }
  apply(preference, id);
}

export function syncAppearance(key: string | null = null) {
  for (const preference of allPreferences) {
    if (key !== null && key !== preference.storageKey) continue;
    let saved = unsaved.get(preference.storageKey) ?? null;
    try {
      saved ??= localStorage.getItem(preference.storageKey);
    } catch {}
    apply(preference, preference.find(saved).id);
  }
}

export function useAppearance<T extends AppearanceOption>(preference: Preference<T>): T {
  return useSyncExternalStore(subscribe, () => current(preference), () => preference.find(preference.fallback));
}
