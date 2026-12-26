"use client";

import Link from "next/link";
import { Suspense, useCallback, useEffect, useState } from "react";
import { useSearchParams } from "next/navigation";
import { api, type EnrollLookup } from "@/lib/api";
import { clock, formatCode } from "@/lib/format";
import { CodeForm } from "@/components/add-device";
import { useLang, useTitle } from "@/components/providers";
import { useSession } from "@/components/session";
import Shell from "@/components/shell";
import { ErrorNotice, KindMark, Notice, Spinner } from "@/components/ui";

type Phase = "loading" | "ready" | "error" | "approved" | "denied";

function Pending({ code, guard, email }: { code: string; guard: (e: unknown) => boolean; email: string }) {
  const { t } = useLang();
  const [phase, setPhase] = useState<Phase>("loading");
  const [dev, setDev] = useState<EnrollLookup | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState<"" | "approve" | "deny">("");
  const [actionError, setActionError] = useState<unknown>(null);
  const [left, setLeft] = useState(0);

  const load = useCallback(async () => {
    setPhase("loading"); setError(null);
    try {
      const d = await api.enrollLookup(code);
      setDev(d); setLeft(d.expires_in); setPhase("ready");
    } catch (e) {
      if (!guard(e)) { setError(e); setPhase("error"); }
    }
  }, [code, guard]);
  useEffect(() => { load(); }, [load]);

  // Cuenta regresiva del código.
  useEffect(() => {
    if (phase !== "ready") return;
    const id = setInterval(() => setLeft((s) => Math.max(0, s - 1)), 1000);
    return () => clearInterval(id);
  }, [phase]);

  const act = async (what: "approve" | "deny") => {
    setBusy(what); setActionError(null);
    try {
      if (what === "approve") {
        const res = await api.enrollApprove(code);
        if (res?.device) setDev((d) => (d ? { ...d, name: res.device } : d)); // el nombre final
        setPhase("approved");
      }
      else { await api.enrollDeny(code); setPhase("denied"); }
    } catch (e) {
      if (!guard(e)) setActionError(e);
    } finally {
      setBusy("");
    }
  };

  if (phase === "loading") return <Spinner label={t("act.looking")} />;

  if (phase === "error") {
    return (
      <div className="panel">
        <ErrorNotice error={error} over={{ 404: "act.err.404", 400: "act.err.404" }} />
        <h2 className="panel-h">{t("act.enter.h")}</h2>
        <CodeForm submitLabel={t("act.lookup")} initial={code} />
        <p className="panel-foot"><button type="button" className="link" onClick={load}>{t("retry")}</button></p>
      </div>
    );
  }

  if (phase === "approved" || phase === "denied") {
    const ok = phase === "approved";
    return (
      <div className="panel result-panel">
        <svg className="result-mark" viewBox="0 0 48 48" aria-hidden="true">
          {ok
            ? <><circle cx="24" cy="24" r="22" fill="#f5f5f7" /><path d="M14 25l7 7 14-15" fill="none" stroke="#050506" strokeWidth="3" /></>
            : <><rect x="2" y="2" width="44" height="44" fill="none" stroke="#f5f5f7" strokeWidth="2" /><path d="M15 15l18 18M33 15 15 33" fill="none" stroke="#e0202f" strokeWidth="3" /></>}
        </svg>
        <h2 role="status">{ok ? t("act.ok.h", { name: dev?.name ?? "" }) : t("act.denied.h")}</h2>
        <p>{ok ? t("act.ok.p") : t("act.denied.p")}</p>
        <div className="panel-actions">
          <Link className="btn btn-primary" href="/">{t("back.devices")}</Link>
          <Link className="btn btn-ghost" href="/activate/">{t("act.another")}</Link>
        </div>
      </div>
    );
  }

  const d = dev as EnrollLookup;
  const expired = left <= 0;
  return (
    <div className="approve">
      <section className="compare" aria-labelledby="cmp-h">
        <h2 id="cmp-h">{t("act.compare.h")}</h2>
        <p className="compare-code" aria-label={code}>{code}</p>
        <p>{t("act.compare.p")}</p>
      </section>
      <section className="panel approve-info">
        <dl className="facts">
          <div><dt>{t("act.name")}</dt><dd className="fact-name"><KindMark kind={d.kind} />{d.name}</dd></div>
          <div><dt>{t("act.kind")}</dt><dd>{t(`kind.${d.kind}`)}</dd></div>
          <div><dt>{t("act.account")}</dt><dd>{email}</dd></div>
          <div><dt>{t("act.fp")}</dt><dd><code className="wrap-any">{d.fingerprint}</code></dd></div>
        </dl>
        {expired
          ? <Notice>{t("act.expired")}</Notice>
          : <p className="expires" aria-live="off">{t("act.expires", { t: clock(left) })}</p>}
        <ErrorNotice error={actionError} over={{ 404: "act.err.404" }} />
        <div className="panel-actions">
          <button type="button" className="btn btn-primary btn-lg" onClick={() => act("approve")} disabled={!!busy || expired}>{busy === "approve" ? t("act.approving") : t("act.approve")}</button>
          <button type="button" className="btn btn-ghost btn-lg" onClick={() => act("deny")} disabled={!!busy || expired}>{busy === "deny" ? t("act.denying") : t("act.deny")}</button>
        </div>
        <p className="panel-foot"><Link className="link" href="/activate/">{t("act.other")}</Link></p>
      </section>
    </div>
  );
}

function Activate({ guard, email }: { guard: (e: unknown) => boolean; email: string }) {
  const { t } = useLang();
  const code = formatCode(useSearchParams().get("code") ?? "");
  return (
    <>
      <header className="page-head">
        <div>
          <p className="kicker">{t("act.kicker")}</p>
          <h1>{t("act.title")}</h1>
          <p className="lede">{t("act.sub")}</p>
        </div>
      </header>
      {code ? <Pending key={code} code={code} guard={guard} email={email} /> : (
        <div className="panel">
          <h2 className="panel-h">{t("act.enter.h")}</h2>
          <p className="panel-p">{t("act.enter.p")}</p>
          <CodeForm submitLabel={t("act.lookup")} autoFocus />
        </div>
      )}
    </>
  );
}

export default function Page() {
  useTitle("act.title");
  const session = useSession();
  return (
    <Shell account={session.account} error={session.error} retry={session.retry}>
      <Suspense><Activate guard={session.guard} email={session.account?.email ?? ""} /></Suspense>
    </Shell>
  );
}
