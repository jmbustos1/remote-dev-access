"use client";

import Link from "next/link";
import { Suspense, useState } from "react";
import { useSearchParams } from "next/navigation";
import { api } from "@/lib/api";
import AuthLayout, { PasswordField } from "@/components/auth-layout";
import { useLang, useTitle } from "@/components/providers";
import { ErrorNotice, Notice } from "@/components/ui";

function Reset() {
  const { t } = useLang();
  useTitle("reset.title");
  const token = useSearchParams().get("token") ?? "";
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [local, setLocal] = useState<"" | "short" | "match">("");
  const [done, setDone] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    if (pw.length < 8 || new TextEncoder().encode(pw).length > 72) { setLocal("short"); return; }
    if (pw !== pw2) { setLocal("match"); return; }
    setLocal(""); setBusy(true);
    try {
      await api.resetPassword(token, pw);
      setDone(true);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  if (!token) {
    return (
      <AuthLayout kicker={t("reset.kicker")} title={t("reset.notoken.h")}>
        <p className="lede">{t("reset.notoken.p")}</p>
        <ul className="auth-links"><li><Link href="/forgot/">{t("reset.again")}</Link></li></ul>
      </AuthLayout>
    );
  }
  if (done) {
    return (
      <AuthLayout kicker={t("reset.kicker")} title={t("reset.done.h")}>
        <div className="result">
          <svg className="result-mark" viewBox="0 0 48 48" aria-hidden="true"><circle cx="24" cy="24" r="22" fill="#f5f5f7" /><path d="M14 25l7 7 14-15" fill="none" stroke="#050506" strokeWidth="3" /></svg>
          <p role="status">{t("reset.done.p")}</p>
        </div>
        <Link className="btn btn-primary btn-block" href="/login/">{t("login.submit")}</Link>
      </AuthLayout>
    );
  }
  return (
    <AuthLayout kicker={t("reset.kicker")} title={t("reset.title")}>
      <form className="form" onSubmit={submit} aria-busy={busy}>
        <PasswordField id="pw" label={t("reset.new")} value={pw} onChange={setPw} autoComplete="new-password" hint={t("register.pwhint")} disabled={busy} />
        <PasswordField id="pw2" label={t("reset.repeat")} value={pw2} onChange={setPw2} autoComplete="new-password" disabled={busy} />
        {local && <Notice>{t(local === "short" ? "register.err.short" : "reset.err.match")}</Notice>}
        <ErrorNotice error={error} over={{ 400: "reset.err.token", 404: "reset.err.token", 403: "reset.err.token" }} />
        <button className="btn btn-primary btn-block" type="submit" disabled={busy}>{busy ? t("reset.busy") : t("reset.submit")}</button>
      </form>
      <ul className="auth-links"><li><Link href="/forgot/">{t("reset.again")}</Link></li></ul>
    </AuthLayout>
  );
}

export default function Page() {
  return <Suspense><Reset /></Suspense>;
}
