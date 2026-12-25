"use client";

import { useState, type FormEvent } from "react";
import type { Key } from "./i18n";

// URL de la Lambda del formulario (la misma pieza que usa aetern.dev). Se define al
// compilar: NEXT_PUBLIC_WAITLIST_URL=https://… npm run build. Sin ella, el formulario avisa.
const ENDPOINT = process.env.NEXT_PUBLIC_WAITLIST_URL ?? "";

const WANTS: { value: string; label: Key; on?: boolean }[] = [
  { value: "beta", label: "f.beta", on: true },
  { value: "iphone", label: "f.ios" },
  { value: "windows", label: "f.win" },
  { value: "ayuda", label: "f.help" },
];

export default function Waitlist({ t, lang }: { t: (k: Key) => string; lang: string }) {
  const [msg, setMsg] = useState<{ text: string; kind: "" | "good" | "bad" }>({ text: "", kind: "" });
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = e.currentTarget;
    const data = new FormData(form);
    const email = String(data.get("email") ?? "").trim();
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/.test(email)) return setMsg({ text: t("msg.email"), kind: "bad" });
    if (data.get("website")) return setMsg({ text: t("msg.ok"), kind: "good" }); // bot: no se envía nada
    if (!ENDPOINT) return setMsg({ text: t("msg.off"), kind: "bad" });
    const want = data.getAll("want").join(",") || "-";
    setBusy(true);
    setMsg({ text: t("msg.sending"), kind: "" });
    try {
      const r = await fetch(ENDPOINT, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email, message: `lista de espera NetSpider · interés: ${want} · idioma: ${lang}` }),
      });
      if (!r.ok) throw new Error(String(r.status));
      setMsg({ text: t("msg.ok"), kind: "good" });
      form.reset();
    } catch {
      setMsg({ text: t("msg.bad"), kind: "bad" });
    }
    setBusy(false);
  }

  return (
    <form className="form glass" onSubmit={submit} noValidate>
      <label htmlFor="email">{t("f.email")}</label>
      <input id="email" name="email" type="email" inputMode="email" autoComplete="email" required placeholder={t("ph.email")} />
      <fieldset>
        <legend>{t("f.want")}</legend>
        {WANTS.map((w) => (
          <label className="chk" key={w.value}>
            <input type="checkbox" name="want" value={w.value} defaultChecked={w.on} />
            <span>{t(w.label)}</span>
          </label>
        ))}
      </fieldset>
      {/* Trampa para bots: los humanos no la ven */}
      <input className="hp" type="text" name="website" tabIndex={-1} autoComplete="off" aria-hidden="true" />
      <button className="btn btn-primary" type="submit" disabled={busy}>{t("f.send")}</button>
      <p className="fine">{t("f.fine")}</p>
      <p className={`msg ${msg.kind}`} role="status" aria-live="polite">{msg.text}</p>
    </form>
  );
}
