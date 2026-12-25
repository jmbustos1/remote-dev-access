"use client";

import { createContext, useCallback, useContext, useEffect, useMemo, useState } from "react";
import { dict, type Key, type Lang } from "@/lib/i18n";
import { isMock } from "@/lib/api";

export type T = (k: Key, vars?: Record<string, string | number>) => string;
type Ctx = { lang: Lang; t: T; toggle: () => void };

const LangCtx = createContext<Ctx>({ lang: "en", t: (k) => dict.en[k], toggle: () => {} });
export const useLang = () => useContext(LangCtx);

/** Pone el título de la pestaña en el idioma actual. */
export function useTitle(k: Key) {
  const { t } = useLang();
  useEffect(() => { document.title = `${t(k)} · ${t("meta.suffix")}`; }, [t, k]);
}

export default function Providers({ children }: { children: React.ReactNode }) {
  const [lang, setLang] = useState<Lang>("en"); // inglés por defecto; el español es opcional
  const [mock, setMock] = useState(false);

  // Idioma inicial: ?lang=, o el que la persona eligió antes. Si no, inglés.
  useEffect(() => {
    const q = new URLSearchParams(window.location.search);
    let saved: string | null = null;
    try { saved = localStorage.getItem("ns-lang"); } catch {}
    setLang((q.get("lang") || saved || "en") === "es" ? "es" : "en");
    setMock(isMock());
    if (q.has("still")) document.documentElement.classList.add("still");
  }, []);
  useEffect(() => { document.documentElement.lang = lang; }, [lang]);

  const toggle = useCallback(() => {
    setLang((cur) => {
      const next: Lang = cur === "en" ? "es" : "en";
      try { localStorage.setItem("ns-lang", next); } catch {}
      return next;
    });
  }, []);
  const t = useCallback<T>((k, vars) => {
    let s: string = dict[lang][k];
    if (vars) for (const [name, v] of Object.entries(vars)) s = s.replaceAll(`{${name}}`, String(v));
    return s;
  }, [lang]);
  const value = useMemo(() => ({ lang, t, toggle }), [lang, t, toggle]);

  return (
    <LangCtx.Provider value={value}>
      {mock && <div className="mock-flag" role="note">{t("mock.banner")}</div>}
      {children}
    </LangCtx.Provider>
  );
}
