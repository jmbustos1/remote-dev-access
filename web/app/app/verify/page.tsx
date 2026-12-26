"use client";

import Link from "next/link";
import { Suspense, useState, type FormEvent } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { api } from "@/lib/api";
import AuthLayout, { PasswordField } from "@/components/auth-layout";
import { useLang, useTitle } from "@/components/providers";
import { ErrorNotice, Notice } from "@/components/ui";

/**
 * Confirmar el correo: el enlace solo no hace nada, hay que escribir la contraseña con
 * que se pidió. Así, si alguien registró este correo por su cuenta, su enlace no le
 * sirve a quien lo recibe (no sabe esa contraseña), y abrir un enlace ajeno no inicia
 * ninguna sesión.
 */
function Verify() {
  const { t } = useLang();
  useTitle("verify.title");
  const router = useRouter();
  const token = useSearchParams().get("token") ?? "";
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  if (!token) {
    return (
      <AuthLayout kicker={t("verify.kicker")} title={t("verify.err.h")}>
        <Notice>{t("verify.notoken.p")}</Notice>
        <ul className="auth-links"><li><Link href="/login/">{t("forgot.back")}</Link></li></ul>
      </AuthLayout>
    );
  }

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      await api.verify(token, password);
      router.replace("/");
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };

  return (
    <AuthLayout kicker={t("verify.kicker")} title={t("verify.title")}>
      <form onSubmit={submit} noValidate>
        <p className="hint">{t("verify.lead")}</p>
        {error != null && (
          <ErrorNotice error={error} over={{ 400: "verify.err.token", 401: "verify.err.password", 404: "verify.err.token", 409: "verify.err.token" }} />
        )}
        <PasswordField id="password" label={t("auth.password")} value={password} onChange={setPassword} autoComplete="current-password" disabled={busy} />
        <button className="btn btn-primary btn-block" type="submit" disabled={busy || !password}>{busy ? t("verify.busy") : t("verify.go")}</button>
      </form>
      <ul className="auth-links">
        <li><Link href="/login/">{t("forgot.back")}</Link></li>
        <li><Link href="/register/">{t("verify.again")}</Link></li>
      </ul>
    </AuthLayout>
  );
}

export default function Page() {
  return <Suspense><Verify /></Suspense>;
}
