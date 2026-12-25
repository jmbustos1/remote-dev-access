"use client";

import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api";
import AuthLayout from "@/components/auth-layout";
import { useLang, useTitle } from "@/components/providers";
import { ErrorNotice } from "@/components/ui";

export default function Page() {
  const { t } = useLang();
  useTitle("forgot.title");
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [done, setDone] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true); setError(null);
    try {
      await api.forgotPassword(email.trim());
      setDone(true);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <AuthLayout kicker={t("forgot.kicker")} title={done ? t("forgot.done.h") : t("forgot.title")}>
      {done ? (
        <div className="result">
          <svg className="result-mark" viewBox="0 0 48 48" aria-hidden="true"><rect x="2" y="10" width="44" height="28" fill="none" stroke="#f5f5f7" strokeWidth="2" /><path d="M2 10l22 16 22-16" fill="none" stroke="#e0202f" strokeWidth="2" /></svg>
          <p role="status">{t("forgot.done.p", { email: email.trim() })}</p>
        </div>
      ) : (
        <>
          <p className="lede">{t("forgot.p")}</p>
          <form className="form" onSubmit={submit} aria-busy={busy}>
            <div className="field">
              <label htmlFor="email">{t("auth.email")}</label>
              <input id="email" className="input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="email" required disabled={busy} autoFocus />
            </div>
            <ErrorNotice error={error} />
            <button className="btn btn-primary btn-block" type="submit" disabled={busy}>{busy ? t("forgot.busy") : t("forgot.submit")}</button>
          </form>
        </>
      )}
      <ul className="auth-links"><li><Link href="/login/">{t("forgot.back")}</Link></li></ul>
    </AuthLayout>
  );
}
