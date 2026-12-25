"use client";

import Link from "next/link";
import { Suspense, useEffect, useRef, useState } from "react";
import { useSearchParams } from "next/navigation";
import { api } from "@/lib/api";
import AuthLayout from "@/components/auth-layout";
import { useLang, useTitle } from "@/components/providers";
import { ErrorNotice, Notice, Spinner } from "@/components/ui";

function Verify() {
  const { t } = useLang();
  useTitle("verify.title");
  const token = useSearchParams().get("token") ?? "";
  const [state, setState] = useState<"busy" | "done" | "error">("busy");
  const [error, setError] = useState<unknown>(null);
  const sent = useRef(""); // el enlace sirve una sola vez: no repetir el pedido

  useEffect(() => {
    if (!token || sent.current === token) return;
    sent.current = token;
    api.verify(token).then(() => setState("done"), (e) => { setError(e); setState("error"); });
  }, [token]);

  if (!token) {
    return (
      <AuthLayout kicker={t("verify.kicker")} title={t("verify.err.h")}>
        <Notice>{t("verify.notoken.p")}</Notice>
        <ul className="auth-links"><li><Link href="/login/">{t("forgot.back")}</Link></li></ul>
      </AuthLayout>
    );
  }
  if (state === "busy") {
    return <AuthLayout kicker={t("verify.kicker")} title={t("verify.title")}><Spinner label={t("verify.busy")} /></AuthLayout>;
  }
  if (state === "error") {
    return (
      <AuthLayout kicker={t("verify.kicker")} title={t("verify.err.h")}>
        <ErrorNotice error={error} over={{ 400: "verify.err.token", 404: "verify.err.token", 403: "verify.err.token", 409: "verify.err.token" }} />
        <ul className="auth-links"><li><Link href="/login/">{t("forgot.back")}</Link></li></ul>
      </AuthLayout>
    );
  }
  return (
    <AuthLayout kicker={t("verify.kicker")} title={t("verify.done.h")}>
      <div className="result">
        <svg className="result-mark" viewBox="0 0 48 48" aria-hidden="true"><circle cx="24" cy="24" r="22" fill="#f5f5f7" /><path d="M14 25l7 7 14-15" fill="none" stroke="#050506" strokeWidth="3" /></svg>
        <p role="status">{t("verify.done.p")}</p>
      </div>
      <Link className="btn btn-primary btn-block" href="/">{t("verify.go")}</Link>
    </AuthLayout>
  );
}

export default function Page() {
  return <Suspense><Verify /></Suspense>;
}
