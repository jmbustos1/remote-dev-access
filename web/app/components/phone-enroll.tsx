"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { api, type TicketScan } from "@/lib/api";
import { clock } from "@/lib/format";
import { useLang } from "./providers";
import Qr from "./qr";
import { ErrorNotice, KindMark, Notice, Spinner } from "./ui";

const ROTATE_BEFORE = 5; // pide un QR nuevo cuando al actual le quedan 5 s
const GRACE_MS = 8000; // sigue preguntando por el QR anterior: un escaneo justo en el cambio no se pierde
const POLL_EVERY = 2; // segundos

type Phase = "loading" | "qr" | "error" | "scanned" | "approved";
type Ticket = { ticket: string; url: string; expiresAt: number; total: number };

/** Agregar un celular: QR que rota -> el celular lo escanea -> se compara el código y se aprueba. */
export default function PhoneEnroll({ onAdded, onDone }: { onAdded: () => void; onDone: () => void }) {
  const { t } = useLang();
  const [phase, setPhase] = useState<Phase>("loading");
  const [tk, setTk] = useState<Ticket | null>(null);
  const [left, setLeft] = useState(0);
  const [error, setError] = useState<unknown>(null);
  const [scan, setScan] = useState<TicketScan | null>(null);
  const [scanLeft, setScanLeft] = useState(0);
  const [busy, setBusy] = useState<"" | "approve" | "deny">("");
  const [actionError, setActionError] = useState<unknown>(null);

  const alive = useRef(true);
  const phaseRef = useRef<Phase>("loading");
  const cur = useRef<Ticket | null>(null);
  const prev = useRef<{ ticket: string; until: number } | null>(null);
  const fetching = useRef(false);
  const go = useCallback((p: Phase) => { phaseRef.current = p; setPhase(p); }, []);

  const newTicket = useCallback(async () => {
    if (fetching.current) return;
    fetching.current = true;
    try {
      const r = await api.enrollTicket();
      if (!alive.current) return;
      if (cur.current) prev.current = { ticket: cur.current.ticket, until: Date.now() + GRACE_MS };
      // El QR necesita una dirección completa: si la API manda una ruta, se completa con este origen.
      const next: Ticket = { ticket: r.ticket, url: new URL(r.url, window.location.origin).href, expiresAt: Date.now() + r.expires_in * 1000, total: r.expires_in };
      cur.current = next;
      setTk(next); setLeft(r.expires_in); setError(null);
      go("qr");
    } catch (e) {
      if (!alive.current) return;
      cur.current = null;
      setError(e);
      go("error");
    } finally {
      fetching.current = false;
    }
  }, [go]);

  const check = useCallback(async (ticket: string) => {
    try {
      const r = await api.enrollTicketStatus(ticket);
      if (!alive.current || phaseRef.current !== "qr") return;
      if (r.state === "scanned") {
        setScan(r); setScanLeft(r.expires_in); setActionError(null);
        go("scanned");
      } else if (r.state === "expired" && cur.current?.ticket === ticket) {
        newTicket();
      }
    } catch { /* un sondeo perdido no importa: viene otro en 2 s */ }
  }, [go, newTicket]);

  // Un solo reloj: cuenta regresiva, rotación y sondeo. Se detiene al cerrar el diálogo (desmontar)
  // y no hace nada mientras se confirma un celular o la pestaña está oculta.
  useEffect(() => {
    alive.current = true;
    newTicket();
    let n = 0;
    const id = setInterval(() => {
      n++;
      const c = cur.current;
      if (phaseRef.current !== "qr" || !c || document.hidden) return;
      const s = Math.max(0, Math.ceil((c.expiresAt - Date.now()) / 1000));
      setLeft(s);
      if (s <= ROTATE_BEFORE) newTicket();
      if (n % POLL_EVERY === 0) {
        check(c.ticket);
        const p = prev.current;
        if (p && Date.now() < p.until) check(p.ticket);
      }
    }, 1000);
    return () => { alive.current = false; clearInterval(id); };
  }, [newTicket, check]);

  // Vencimiento del pedido del celular mientras se confirma.
  useEffect(() => {
    if (phase !== "scanned") return;
    const id = setInterval(() => setScanLeft((s) => Math.max(0, s - 1)), 1000);
    return () => clearInterval(id);
  }, [phase]);

  const fresh = () => { setScan(null); prev.current = null; cur.current = null; go("loading"); newTicket(); };

  const act = async (what: "approve" | "deny") => {
    if (!scan) return;
    setBusy(what); setActionError(null);
    try {
      if (what === "approve") {
        const res = await api.enrollApprove(scan.code);
        if (!alive.current) return;
        if (res?.device) setScan({ ...scan, name: res.device }); // el nombre final
        go("approved");
        onAdded();
      } else {
        await api.enrollDeny(scan.code);
        if (alive.current) fresh();
      }
    } catch (e) {
      if (alive.current) setActionError(e);
    } finally {
      if (alive.current) setBusy("");
    }
  };

  if (phase === "approved" && scan) {
    return (
      <div className="qr-result">
        <svg className="result-mark" viewBox="0 0 48 48" aria-hidden="true"><circle cx="24" cy="24" r="22" fill="#f5f5f7" /><path d="M14 25l7 7 14-15" fill="none" stroke="#050506" strokeWidth="3" /></svg>
        <h3 role="status">{t("act.ok.h", { name: scan.name })}</h3>
        <p>{t("qr.ok.p")}</p>
        <div className="panel-actions">
          <button type="button" className="btn btn-primary" onClick={onDone}>{t("qr.done")}</button>
          <button type="button" className="btn btn-ghost" onClick={fresh}>{t("qr.another")}</button>
        </div>
      </div>
    );
  }

  if (phase === "scanned" && scan) {
    const expired = scanLeft <= 0;
    return (
      <div className="approve qr-approve">
        <section className="compare" aria-labelledby="qr-cmp">
          <p className="compare-kicker" role="status">{t("qr.scan.kicker")}</p>
          <h3 id="qr-cmp">{t("qr.scan.h")}</h3>
          <p className="compare-code" aria-label={scan.code}>{scan.code}</p>
          <p>{t("qr.scan.p")}</p>
        </section>
        <section className="panel approve-info">
          <dl className="facts">
            <div><dt>{t("act.name")}</dt><dd className="fact-name"><KindMark kind={scan.kind} />{scan.name}</dd></div>
            <div><dt>{t("act.kind")}</dt><dd>{t(`kind.${scan.kind}`)}</dd></div>
            <div><dt>{t("act.fp")}</dt><dd><code className="wrap-any">{scan.fingerprint}</code></dd></div>
          </dl>
          {expired
            ? <Notice>{t("act.expired")}</Notice>
            : <p className="expires">{t("act.expires", { t: clock(scanLeft) })}</p>}
          <ErrorNotice error={actionError} over={{ 404: "act.err.404" }} />
          <div className="panel-actions">
            {expired ? (
              <button type="button" className="btn btn-primary" onClick={fresh}>{t("retry")}</button>
            ) : (
              <>
                <button type="button" className="btn btn-primary btn-lg" onClick={() => act("approve")} disabled={!!busy}>{busy === "approve" ? t("act.approving") : t("act.approve")}</button>
                <button type="button" className="btn btn-ghost btn-lg" onClick={() => act("deny")} disabled={!!busy}>{busy === "deny" ? t("act.denying") : t("act.deny")}</button>
              </>
            )}
          </div>
        </section>
      </div>
    );
  }

  return (
    <div className="qr-way">
      <div className="qr-col">
        <div className="qr-box">
          {phase === "qr" && tk ? <Qr value={tk.url} label={t("qr.alt")} /> : phase === "loading" ? <Spinner label={t("qr.loading")} /> : null}
        </div>
        {phase === "qr" && tk && (
          <>
            <div className="qr-bar" aria-hidden="true"><i style={{ transform: `scaleX(${Math.min(1, left / tk.total)})` }} /></div>
            <p className="qr-next">{t("qr.next", { t: clock(left) })}</p>
          </>
        )}
      </div>
      <div className="qr-side">
        <h3>{t("qr.h")}</h3>
        <ol className="steps">
          <li><span className="n">1</span><p>{t("qr.1")}</p></li>
          <li><span className="n">2</span><p>{t("qr.2")}</p></li>
          <li><span className="n">3</span><p>{t("qr.3")}</p></li>
        </ol>
        {phase === "error" ? (
          <div className="state-block">
            <h3>{t("qr.err.h")}</h3>
            <ErrorNotice error={error} />
            <button type="button" className="btn btn-ghost" onClick={fresh}>{t("retry")}</button>
          </div>
        ) : (
          <>
            {phase === "qr" && <div className="enr-wait"><Spinner label={t("qr.waiting")} /></div>}
            <p className="hint">{t("qr.rotates")}</p>
          </>
        )}
      </div>
    </div>
  );
}
