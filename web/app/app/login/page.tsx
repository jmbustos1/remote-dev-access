"use client";

import Link from "next/link";
import { Suspense, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { api } from "@/lib/api";
import { safeNext } from "@/lib/format";
import AuthLayout, { PasswordField } from "@/components/auth-layout";
import { useLang, useTitle } from "@/components/providers";
import { ErrorNotice, Notice } from "@/components/ui";

function Login() {
  const { t } = useLang();
  useTitle("login.title");
  const router = useRouter();
  const next = useSearchParams().get("next");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true); setError(null);
    try {
      await api.login(email.trim(), password);
      router.replace(safeNext(next));
    } catch (err) {
      setError(err); setBusy(false);
    }
  };

  return (
    <AuthLayout kicker={t("login.kicker")} title={t("login.title")}>
      {next && safeNext(next) !== "/" && <Notice tone="info">{t("login.next")}</Notice>}
      <form className="form" onSubmit={submit} aria-busy={busy}>
        <div className="field">
          <label htmlFor="email">{t("auth.email")}</label>
          <input id="email" className="input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="username" required disabled={busy} autoFocus />
        </div>
        <PasswordField id="password" label={t("auth.password")} value={password} onChange={setPassword} autoComplete="current-password" disabled={busy} />
        <ErrorNotice error={error} over={{ 401: "login.err.bad", 400: "login.err.bad", 403: "login.err.unverified" }} />
        <button className="btn btn-primary btn-block" type="submit" disabled={busy}>{busy ? t("login.busy") : t("login.submit")}</button>
      </form>
      <ul className="auth-links">
        <li><Link href="/forgot/">{t("login.forgot")}</Link></li>
        <li>{t("login.noaccount")} <Link href="/register/">{t("login.register")}</Link></li>
      </ul>
    </AuthLayout>
  );
}

export default function Page() {
  return <Suspense><Login /></Suspense>;
}
