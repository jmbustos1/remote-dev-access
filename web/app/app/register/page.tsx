"use client";

import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api";
import AuthLayout, { PasswordField } from "@/components/auth-layout";
import { useLang, useTitle } from "@/components/providers";
import { ErrorNotice, Notice } from "@/components/ui";

export default function Page() {
  const { t } = useLang();
  useTitle("register.title");
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [short, setShort] = useState(false);
  const [done, setDone] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    if (password.length < 8 || new TextEncoder().encode(password).length > 72) { setShort(true); return; }
    setShort(false); setBusy(true);
    try {
      await api.register(email.trim(), name.trim(), password);
      setDone(true);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  if (done) {
    return (
      <AuthLayout kicker={t("register.kicker")} title={t("register.done.h")}>
        <div className="result">
          <svg className="result-mark" viewBox="0 0 48 48" aria-hidden="true"><rect x="2" y="10" width="44" height="28" fill="none" stroke="#f5f5f7" strokeWidth="2" /><path d="M2 10l22 16 22-16" fill="none" stroke="#e0202f" strokeWidth="2" /></svg>
          <p role="status">{t("register.done.p", { email: email.trim() })}</p>
        </div>
        <ul className="auth-links"><li><Link href="/login/">{t("forgot.back")}</Link></li></ul>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout kicker={t("register.kicker")} title={t("register.title")}>
      <form className="form" onSubmit={submit} aria-busy={busy}>
        <div className="field">
          <label htmlFor="name">{t("auth.name")}</label>
          <input id="name" className="input" type="text" value={name} onChange={(e) => setName(e.target.value)} autoComplete="name" required disabled={busy} autoFocus />
        </div>
        <div className="field">
          <label htmlFor="email">{t("auth.email")}</label>
          <input id="email" className="input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="email" required disabled={busy} />
        </div>
        <PasswordField id="password" label={t("auth.password")} value={password} onChange={setPassword} autoComplete="new-password" hint={t("register.pwhint")} disabled={busy} />
        {short && <Notice>{t("register.err.short")}</Notice>}
        <ErrorNotice error={error} over={{ 409: "register.err.taken" }} />
        <button className="btn btn-primary btn-block" type="submit" disabled={busy}>{busy ? t("register.busy") : t("register.submit")}</button>
      </form>
      <ul className="auth-links">
        <li>{t("register.have")} <Link href="/login/">{t("register.login")}</Link></li>
      </ul>
    </AuthLayout>
  );
}
