import { getPublicLanguage, usePublicLanguage } from "./publicLanguage";
export { usePublicLanguage } from "./publicLanguage";

// Use the same preference as the public site, including before sign-in.
// Labels and transactional copy do not alter model IDs or API payloads.
export function copy(id: string, en: string): string {
  // Shared UI primitives are also used by admin pages, which retain English.
  const customer = typeof window === "undefined" || /^\/(?:portal(?:\/|$)|ketentuan(?:\/|$))/.test(window.location.pathname);
  return !customer || getPublicLanguage() === "en" ? en : id;
}

export function Copy({ id, en }: { id: string; en: string }) {
  return usePublicLanguage() === "en" ? en : id;
}
