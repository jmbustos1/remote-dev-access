import { ApiError } from "./api";
import type { Key, Lang } from "./i18n";

/** "hace 3 min" / "3 min ago". Vacío si no hay fecha. */
export function ago(isoDate: string, lang: Lang): string {
  const t = Date.parse(isoDate);
  if (!isoDate || Number.isNaN(t)) return "";
  const s = Math.max(0, (Date.now() - t) / 1000);
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: "auto", style: "short" });
  if (s < 60) return rtf.format(0, "second");
  if (s < 3600) return rtf.format(-Math.floor(s / 60), "minute");
  if (s < 86400) return rtf.format(-Math.floor(s / 3600), "hour");
  if (s < 86400 * 30) return rtf.format(-Math.floor(s / 86400), "day");
  if (s < 86400 * 365) return rtf.format(-Math.floor(s / (86400 * 30)), "month");
  return rtf.format(-Math.floor(s / (86400 * 365)), "year");
}

/** Duración desde una fecha: "47 min", "3 h 05 min". */
export function since(isoDate: string): string {
  const t = Date.parse(isoDate);
  if (!isoDate || Number.isNaN(t)) return "—";
  const m = Math.max(0, Math.floor((Date.now() - t) / 60000));
  if (m < 1) return "< 1 min";
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h} h ${String(m % 60).padStart(2, "0")} min`;
  return `${Math.floor(h / 24)} d ${h % 24} h`;
}

export function day(isoDate: string, lang: Lang): string {
  const t = Date.parse(isoDate);
  if (!isoDate || Number.isNaN(t)) return "—";
  return new Intl.DateTimeFormat(lang, { year: "numeric", month: "short", day: "numeric" }).format(t);
}

export function full(isoDate: string, lang: Lang): string {
  const t = Date.parse(isoDate);
  if (!isoDate || Number.isNaN(t)) return "";
  return new Intl.DateTimeFormat(lang, { dateStyle: "medium", timeStyle: "short" }).format(t);
}

export const clock = (sec: number) => `${Math.floor(sec / 60)}:${String(Math.max(0, sec) % 60).padStart(2, "0")}`;

/** Normaliza un código de aprobación: "k7m42q" -> "K7M-42Q". */
export function formatCode(raw: string): string {
  const c = raw.toUpperCase().replace(/[^A-Z0-9]/g, "").slice(0, 6);
  return c.length > 3 ? `${c.slice(0, 3)}-${c.slice(3)}` : c;
}
export const codeOk = (code: string) => /^[A-Z0-9]{3}-[A-Z0-9]{3}$/.test(code);

/**
 * Solo rutas internas: evita que ?next= mande a otro sitio.
 *
 * Mirar el texto no basta: el navegador descarta tabulaciones y saltos de línea, y al
 * resolver "/./" o "/../" puede quedar una ruta que empieza con "//", que para el
 * navegador es OTRO sitio. Por eso se resuelve como lo hará el navegador, se exige el
 * mismo origen, y el resultado se vuelve a comprobar: tiene que ser una ruta con una
 * sola barra al inicio, sin barras invertidas, y que resuelta de nuevo siga en casa.
 */
export function safeNext(next: string | null): string {
  if (!next || typeof window === "undefined") return "/";
  const origin = window.location.origin;
  try {
    const u = new URL(next, origin);
    if (u.origin !== origin) return "/";
    const out = u.pathname + u.search + u.hash;
    if (!/^\/(?![\/\\])/.test(out) || out.includes("\\")) return "/";
    const again = new URL(out, origin);
    if (again.origin !== origin || again.pathname + again.search + again.hash !== out) return "/";
    return out;
  } catch {
    return "/";
  }
}

/** Texto para un error: por estado HTTP, con excepciones por pantalla. */
export function errKey(e: unknown, over: Partial<Record<number, Key>> = {}): Key {
  const status = e instanceof ApiError ? e.status : -1;
  if (over[status]) return over[status] as Key;
  switch (status) {
    case 0: return "err.network";
    case 400: return "err.400";
    case 401: return "err.401";
    case 403: return "err.403";
    case 404: return "err.404";
    case 409: return "err.409";
    case 429: return "err.429";
    default: return "err.generic";
  }
}
