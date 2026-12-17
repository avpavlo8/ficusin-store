import { useEffect } from "react";

export function usePageTitle(title: string) {
  useEffect(() => {
    // Keep the search title on a direct visit to a public page. Private
    // routes and client-side navigation still need a browser title.
    const canonical = document.querySelector<HTMLLinkElement>('link[rel="canonical"]');
    if (canonical && new URL(canonical.href).pathname === window.location.pathname) return;
    document.title = `${title} — Фикусин`;
  }, [title]);
}
