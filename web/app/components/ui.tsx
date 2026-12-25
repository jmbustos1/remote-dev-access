"use client";

import { useEffect, useId, useRef } from "react";
import type { Kind } from "@/lib/api";
import { errKey } from "@/lib/format";
import type { Key } from "@/lib/i18n";
import { useLang } from "./providers";

// Marca: la misma N de un trazo con nodo rojo de la landing.
export function Mark() {
  const id = useId();
  return (
    <svg className="mark" viewBox="0 0 32 32" aria-hidden="true">
      <defs>
        <linearGradient id={`${id}d`} gradientUnits="userSpaceOnUse" x1="9" y1="8" x2="23" y2="24">
          <stop offset="0.55" stopColor="currentColor" />
          <stop offset="1" stopColor="currentColor" stopOpacity="0" />
        </linearGradient>
        <linearGradient id={`${id}b`} gradientUnits="userSpaceOnUse" x1="23" y1="8" x2="23" y2="24">
          <stop offset="0.1" stopColor="currentColor" />
          <stop offset="0.8" stopColor="currentColor" stopOpacity="0" />
        </linearGradient>
      </defs>
      <g fill="none" strokeWidth="2.7" strokeLinecap="round" strokeLinejoin="round">
        <path d="M9 24V8l14 16" stroke={`url(#${id}d)`} />
        <path d="M23 8v16" stroke={`url(#${id}b)`} />
      </g>
      <circle cx="23" cy="8" r="3.3" fill="#e0202f" />
    </svg>
  );
}

export function Brand() {
  return <span className="brand"><Mark /><span>NetSpider</span></span>;
}

export function LangToggle() {
  const { lang, toggle, t } = useLang();
  return (
    <button className="lang" type="button" onClick={toggle} aria-label={t("lang.switch")}>
      {lang === "en" ? "ES" : "EN"}
    </button>
  );
}

/* ── Primitivas Bauhaus con función ──
   círculo = estado · cuadrado = computador · triángulo = celular */
export type Status = "online" | "offline" | "revoked";

export function StatusMark({ status }: { status: Status }) {
  return (
    <svg className={`st st-${status}`} viewBox="0 0 12 12" aria-hidden="true">
      {status === "online" && <circle cx="6" cy="6" r="5" />}
      {status === "offline" && <circle cx="6" cy="6" r="4.25" fill="none" strokeWidth="1.5" />}
      {status === "revoked" && <path d="M2 2l8 8M10 2l-8 8" fill="none" strokeWidth="1.8" strokeLinecap="square" />}
    </svg>
  );
}

export function StatusLabel({ status }: { status: Status }) {
  const { t } = useLang();
  return <span className={`status status-${status}`}><StatusMark status={status} />{t(`status.${status}`)}</span>;
}

export function KindMark({ kind }: { kind: Kind }) {
  return (
    <svg className={`kind kind-${kind}`} viewBox="0 0 16 16" aria-hidden="true">
      {kind === "phone" ? <path d="M8 1.5 15 14.5H1z" /> : <rect x="1.5" y="1.5" width="13" height="13" />}
    </svg>
  );
}

export function Spinner({ label }: { label?: string }) {
  return (
    <span className="spin-row" role="status">
      <span className="spin" aria-hidden="true"><i /><i /><i /></span>
      {label && <span>{label}</span>}
    </span>
  );
}

export function Notice({ tone = "bad", children }: { tone?: "bad" | "good" | "info"; children: React.ReactNode }) {
  return <p className={`notice notice-${tone}`} role={tone === "bad" ? "alert" : "status"}>{children}</p>;
}

/** Aviso de error con el texto según el estado HTTP. */
export function ErrorNotice({ error, over }: { error: unknown; over?: Partial<Record<number, Key>> }) {
  const { t } = useLang();
  if (!error) return null;
  return <Notice>{t(errKey(error, over))}</Notice>;
}

/** Diálogo modal nativo: atrapa el foco, cierra con Esc y devuelve el foco al cerrar. */
export function Modal({ open, onClose, title, wide, children }: { open: boolean; onClose: () => void; title: string; wide?: boolean; children: React.ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  const { t } = useLang();
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) d.showModal();
    if (!open && d.open) d.close();
  }, [open]);
  return (
    <dialog
      ref={ref}
      className={`modal${wide ? " modal-wide" : ""}`}
      aria-labelledby={id}
      onClose={onClose}
      onClick={(e) => { if (e.target === ref.current) onClose(); }}
    >
      {open && (
        <div className="modal-box">
          <header className="modal-head">
            <h2 id={id}>{title}</h2>
            <button type="button" className="x" onClick={onClose} aria-label={t("close")}>
              <svg viewBox="0 0 14 14" aria-hidden="true"><path d="M1 1l12 12M13 1 1 13" fill="none" stroke="currentColor" strokeWidth="1.6" /></svg>
            </button>
          </header>
          {children}
        </div>
      )}
    </dialog>
  );
}
