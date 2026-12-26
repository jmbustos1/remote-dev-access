"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { api, type LocalEnrollStart, type LocalEnrollState } from "@/lib/api";
import { clock } from "@/lib/format";
import { useLang } from "@/components/providers";
import { ErrorNotice, Spinner } from "@/components/ui";

type Phase = "check" | "form" | LocalEnrollState;

/** "Agregar este computador": nombre -> código y espera -> listo. */
export default function Enroll({ suggested, onApproved, onContinue }: { suggested: string; onApproved: () => void; onContinue: () => void }) {
  const { t } = useLang();
  const [phase, setPhase] = useState<Phase>("check");
  const [name, setName] = useState(suggested);
  const [info, setInfo] = useState<Partial<LocalEnrollStart>>({});
  const [left, setLeft] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const approvedOnce = useRef(false);
  const [email, setEmail] = useState("");

  // Aprobado: a qué cuenta entró este computador (pudo aprobarlo otra persona con el código).
  useEffect(() => {
    if (phase !== "approved") return;
    let live = true;
    api.localStatus().then((st) => { if (live) setEmail(st.account_email); }, () => {});
    return () => { live = false; };
  }, [phase]);

  const apply = useCallback((state: LocalEnrollState) => {
    setPhase(state === "idle" ? "form" : state);
    if (state === "approved" && !approvedOnce.current) { approvedOnce.current = true; onApproved(); }
  }, [onApproved]);

  // Al abrir: puede haber un pedido en curso (la ventana se cerró y se volvió a abrir).
  useEffect(() => {
    let live = true;
    api.localEnrollStatus().then((r) => {
      if (!live) return;
      if (r.state === "pending") { setInfo(r); if (r.expires_in) setLeft(r.expires_in); }
      apply(r.state);
    }, () => { if (live) setPhase("form"); });
    return () => { live = false; };
  }, [apply]);

  // Mientras espera: pregunta el estado cada 2 s y descuenta el vencimiento.
  useEffect(() => {
    if (phase !== "pending") return;
    const poll = setInterval(() => { api.localEnrollStatus().then((r) => apply(r.state), () => {}); }, 2000);
    const tick = setInterval(() => setLeft((s) => Math.max(0, s - 1)), 1000);
    return () => { clearInterval(poll); clearInterval(tick); };
  }, [phase, apply]);

  const start = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true); setError(null);
    try {
      const r = await api.localEnrollStart(name.trim());
      setInfo(r); setLeft(r.expires_in); setPhase("pending");
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };
  const restart = () => { setError(null); setInfo({}); setPhase("form"); };

  if (phase === "check") return <section className="d-card"><Spinner label={t("loading")} /></section>;

  if (phase === "pending") {
    return (
      <section className="d-card enr" aria-labelledby="enr-h">
        <p className="kicker">{t("enr.kicker", { n: 2 })}</p>
        <h1 id="enr-h">{t("enr.wait.h")}</h1>
        <p className="d-p">{t("enr.wait.p")}</p>
        {info.user_code && (
          <div className="enr-block">
            <p className="d-label">{t("enr.code")}</p>
            <p className="enr-code">{info.user_code}</p>
          </div>
        )}
        <div className="enr-wait"><Spinner label={t("enr.waiting")} /></div>
        {left > 0 && <p className="d-fine">{t("enr.expires", { t: clock(left) })}</p>}
        <div className="enr-actions">
          {info.verify_url_complete && <a className="btn btn-ghost" href={info.verify_url_complete} target="_blank" rel="noreferrer">{t("enr.reopen")}</a>}
          <button type="button" className="link" onClick={restart}>{t("enr.restart")}</button>
        </div>
      </section>
    );
  }

  if (phase === "approved") {
    return (
      <section className="d-card enr" aria-labelledby="enr-h">
        <p className="kicker">{t("enr.kicker", { n: 3 })}</p>
        <svg className="result-mark" viewBox="0 0 48 48" aria-hidden="true"><circle cx="24" cy="24" r="22" fill="#f5f5f7" /><path d="M14 25l7 7 14-15" fill="none" stroke="#050506" strokeWidth="3" /></svg>
        <h1 id="enr-h" role="status">{t("enr.ok.h")}</h1>
        <p className="d-p">{t("enr.ok.p")}</p>
        <dl className="facts"><div><dt>{t("desk.account")}</dt><dd className="clip" title={email}>{email || "…"}</dd></div></dl>
        <button type="button" className="btn btn-primary btn-block" onClick={onContinue} autoFocus disabled={!email}>{t("continue")}</button>
      </section>
    );
  }

  if (phase === "denied" || phase === "expired") {
    return (
      <section className="d-card enr" aria-labelledby="enr-h">
        <svg className="result-mark" viewBox="0 0 48 48" aria-hidden="true"><rect x="2" y="2" width="44" height="44" fill="none" stroke="#f5f5f7" strokeWidth="2" /><path d="M15 15l18 18M33 15 15 33" fill="none" stroke="#e0202f" strokeWidth="3" /></svg>
        <h1 id="enr-h" role="alert">{t(`enr.${phase}.h`)}</h1>
        <p className="d-p">{t(`enr.${phase}.p`)}</p>
        <button type="button" className="btn btn-primary btn-block" onClick={restart}>{t("enr.restart")}</button>
      </section>
    );
  }

  return (
    <section className="d-card enr" aria-labelledby="enr-h">
      <p className="kicker">{t("enr.kicker", { n: 1 })}</p>
      <h1 id="enr-h">{t("enr.h")}</h1>
      <p className="d-p">{t("enr.p")}</p>
      <form className="form" onSubmit={start} aria-busy={busy}>
        <div className="field">
          <label htmlFor="dev-name">{t("enr.name")}</label>
          <input id="dev-name" className="input" value={name} onChange={(e) => setName(e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, "-").slice(0, 40))}
            placeholder={t("enr.name.ph")} autoComplete="off" spellCheck={false} aria-describedby="dev-name-hint" required disabled={busy} />
          <p className="hint" id="dev-name-hint">{t("enr.name.hint")}</p>
        </div>
        <ErrorNotice error={error} over={{ 409: "enr.err.409", 401: "desk.err.token", 0: "desk.err.p" }} />
        <button className="btn btn-primary btn-block" type="submit" disabled={busy}>{busy ? t("enr.starting") : t("enr.start")}</button>
      </form>
    </section>
  );
}
