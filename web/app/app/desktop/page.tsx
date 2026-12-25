"use client";

import { useCallback, useEffect, useState } from "react";
import { api, ApiError, initLocalToken, type LocalStatus, type Session } from "@/lib/api";
import { since } from "@/lib/format";
import { useLang, useTitle } from "@/components/providers";
import { Brand, ErrorNotice, KindMark, LangToggle, Modal, Notice, Spinner, StatusLabel } from "@/components/ui";
import Enroll from "./enroll";

// Camino de la sesión: directo = dos nodos unidos; relay = pasa por un nodo intermedio (cuadrado).
function PathMark({ path }: { path: Session["path"] }) {
  return (
    <svg className={`path path-${path}`} viewBox="0 0 34 10" aria-hidden="true">
      <path d="M4 5h26" fill="none" strokeWidth="1.5" />
      <circle cx="4" cy="5" r="3" /><circle cx="30" cy="5" r="3" />
      {path === "relay" && <rect x="13" y="1" width="8" height="8" />}
    </svg>
  );
}

export default function Page() {
  const { t } = useLang();
  useTitle("desk.title");
  const [st, setSt] = useState<LocalStatus | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [stay, setStay] = useState(false); // sigue en la pantalla de "listo" hasta que la persona continúe
  const [toggling, setToggling] = useState(false);
  const [toggleError, setToggleError] = useState<unknown>(null);
  const [confirm, setConfirm] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const [leaveError, setLeaveError] = useState<unknown>(null);

  const load = useCallback(async () => {
    try { setSt(await api.localStatus()); setError(null); } catch (e) { setError(e); }
  }, []);
  useEffect(() => {
    initLocalToken();
    load();
    const id = setInterval(() => { if (!document.hidden) load(); }, 3000);
    return () => clearInterval(id);
  }, [load]);

  const toggle = async () => {
    if (!st) return;
    setToggling(true); setToggleError(null);
    try {
      const r = await api.localAccess(!st.access);
      setSt((cur) => (cur ? { ...cur, access: r.access } : cur));
      await load();
    } catch (e) {
      setToggleError(e);
    } finally {
      setToggling(false);
    }
  };
  const leave = async () => {
    setLeaving(true); setLeaveError(null);
    try {
      await api.localLogout();
      setConfirm(false); setStay(false);
      await load();
    } catch (e) {
      setLeaveError(e);
    } finally {
      setLeaving(false);
    }
  };
  const onApproved = useCallback(() => { setStay(true); load(); }, [load]);

  const sessions = st?.sessions ?? [];
  const peers = st?.peers ?? [];
  const tokenLost = error instanceof ApiError && (error.status === 401 || error.status === 403);

  return (
    <div className="desk">
      <header className="desk-top">
        <Brand />
        {st && <span className="ver">v{st.version}</span>}
        <LangToggle />
      </header>

      <main id="main" className="desk-main">
        {!st && !error && <section className="d-card"><Spinner label={t("loading")} /></section>}

        {!st && !!error && (
          <section className="d-card" aria-labelledby="err-h">
            <svg className="result-mark" viewBox="0 0 48 48" aria-hidden="true"><path d="M24 4 46 44H2z" fill="none" stroke="#f5f5f7" strokeWidth="2" /><path d="M24 20v12M24 37v2" stroke="#e0202f" strokeWidth="3" /></svg>
            <h1 id="err-h">{t("desk.err.h")}</h1>
            <Notice>{t(tokenLost ? "desk.err.token" : "desk.err.p")}</Notice>
            {!tokenLost && <button type="button" className="btn btn-ghost btn-block" onClick={load}>{t("retry")}</button>}
          </section>
        )}

        {st && (!st.enrolled || stay) && (
          <Enroll suggested={st.enrolled ? "" : st.device ?? ""} onApproved={onApproved} onContinue={() => { setStay(false); load(); }} />
        )}

        {st && st.enrolled && !stay && (
          <div className="desk-grid">
            <div className="desk-col">
              {!!error && <Notice>{t(tokenLost ? "desk.err.token" : "desk.stale")}</Notice>}

              <section className={`switch-card${st.access ? " is-on" : ""}`} aria-labelledby="acc-h">
                <div className="switch-text">
                  <h1 id="acc-h">{t("desk.access")}</h1>
                  <p className="switch-state" aria-hidden="true">{st.access ? t("desk.on") : t("desk.off")}</p>
                  <p className="switch-sub" id="acc-sub">{st.access ? t("desk.access.on") : t("desk.access.off")}</p>
                </div>
                <button type="button" className="switch" role="switch" aria-checked={st.access} aria-label={t("desk.access.aria")} aria-describedby="acc-sub" onClick={toggle} disabled={toggling}>
                  <span className="knob" />
                </button>
              </section>
              <ErrorNotice error={toggleError} over={{ 401: "desk.err.token", 0: "desk.err.p" }} />

              <dl className="d-facts">
                <div>
                  <dt>{t("desk.sig")}</dt>
                  <dd className={`sig sig-${st.signaling}`}>
                    <svg viewBox="0 0 12 12" aria-hidden="true">
                      {st.signaling === "connected" && <circle cx="6" cy="6" r="5" />}
                      {st.signaling === "connecting" && <path d="M6 1a5 5 0 0 1 0 10z" />}
                      {st.signaling !== "connected" && <circle cx="6" cy="6" r="4.25" fill="none" strokeWidth="1.5" />}
                    </svg>
                    {t(`desk.sig.${st.signaling}`)}
                  </dd>
                </div>
                <div><dt>{t("desk.device")}</dt><dd className="mono">{st.device}</dd></div>
                <div><dt>{t("desk.account")}</dt><dd className="clip" title={st.account_email}>{st.account_email}</dd></div>
              </dl>
            </div>

            <div className="desk-col">
              <section aria-labelledby="ses-h">
                <h2 id="ses-h" className="d-h">{t("desk.sessions")} <span className="d-n">{sessions.length}</span></h2>
                {sessions.length === 0 ? (
                  <p className="d-empty">{st.access ? t("desk.sessions.none") : t("desk.sessions.off")}</p>
                ) : (
                  <ul className="d-list">
                    {sessions.map((s, i) => (
                      <li key={`${s.from}-${s.since}-${i}`}>
                        <div className="d-row-main">
                          <span className="mono d-name">{s.from}</span>
                          <span className="d-meta">{t("desk.for", { t: since(s.since) })}</span>
                        </div>
                        <div className="d-row-side">
                          <span className={`pathtag pathtag-${s.path}`}><PathMark path={s.path} />{t(`desk.path.${s.path}`)}</span>
                          <span className="rtt" title={t("desk.rtt")}><span className="sr">{t("desk.rtt")}: </span>{Math.round(s.rtt_ms)} ms</span>
                        </div>
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              <section aria-labelledby="peer-h">
                <h2 id="peer-h" className="d-h">{t("desk.peers")} <span className="d-n">{peers.length}</span></h2>
                {peers.length === 0 ? (
                  <p className="d-empty">{t("desk.peers.none")}</p>
                ) : (
                  <ul className="d-list">
                    {peers.map((p) => (
                      <li key={p.name}>
                        <div className="d-row-main d-peer">
                          <KindMark kind={p.kind} />
                          <span className="mono d-name">{p.name}</span>
                          <span className="sr">{t(`kind.${p.kind}`)}</span>
                        </div>
                        <StatusLabel status={p.online ? "online" : "offline"} />
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              <footer className="desk-foot">
                <button type="button" className="link link-danger" onClick={() => { setLeaveError(null); setConfirm(true); }}>{t("desk.logout")}</button>
              </footer>
            </div>
          </div>
        )}
      </main>

      <Modal open={confirm} onClose={() => { if (!leaving) setConfirm(false); }} title={t("desk.logout.h")}>
        <p className="modal-lede">{t("desk.logout.p")}</p>
        <ErrorNotice error={leaveError} over={{ 401: "desk.err.token", 0: "desk.err.p" }} />
        <div className="modal-actions">
          <button type="button" className="btn btn-ghost" onClick={() => setConfirm(false)} disabled={leaving}>{t("cancel")}</button>
          <button type="button" className="btn btn-primary" onClick={leave} disabled={leaving}>{leaving ? t("desk.logout.busy") : t("desk.logout.ok")}</button>
        </div>
      </Modal>
    </div>
  );
}
