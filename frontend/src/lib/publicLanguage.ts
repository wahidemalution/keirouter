import { useSyncExternalStore } from "react";

export type PublicLanguage = "id" | "en";
export const PUBLIC_LANGUAGE_KEY = "keirouter-public-language";

function readLanguage(): PublicLanguage {
  try {
    return typeof window !== "undefined" && window.localStorage.getItem(PUBLIC_LANGUAGE_KEY) === "en" ? "en" : "id";
  } catch {
    return "id";
  }
}

let language: PublicLanguage = readLanguage();
const listeners = new Set<() => void>();

function notify() {
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  const handleStorage = (event: StorageEvent) => {
    if (event.key === PUBLIC_LANGUAGE_KEY) {
      language = readLanguage();
      notify();
    }
  };
  if (typeof window !== "undefined") window.addEventListener("storage", handleStorage);
  return () => {
    listeners.delete(listener);
    if (typeof window !== "undefined") window.removeEventListener("storage", handleStorage);
  };
}

export function setPublicLanguage(next: PublicLanguage) {
  language = next;
  try {
    window.localStorage.setItem(PUBLIC_LANGUAGE_KEY, next);
  } catch {
    // The language still works for the current session if storage is blocked.
  }
  notify();
}

export function usePublicLanguage(): PublicLanguage {
  return useSyncExternalStore(subscribe, () => language, () => "id");
}

export function publicCopy(language: PublicLanguage) {
  const locale = language === "en" ? "en-US" : "id-ID";
  const t = (id: string, en: string) => language === "en" ? en : id;
  const count = (n: number) => n.toLocaleString(locale);
  const rate = (n: number) => `$${n.toLocaleString(locale, { maximumFractionDigits: 6 })}`;
  const idr = (n: number) => language === "en" ? `IDR ${count(n)}` : `Rp${count(n)}`;
  return { language, locale, t, count, rate, idr };
}

export function usePublicCopy() {
  return publicCopy(usePublicLanguage());
}

export function getPublicLanguage(): PublicLanguage {
  return language;
}
