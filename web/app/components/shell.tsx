"use client";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useState } from "react";
import { api, type Account } from "@/lib/api";
import { useLang } from "./providers";
import { Brand, ErrorNotice, LangToggle, Spinner } from "./ui";

type Props = { account: Account | null; error: unknown; retry: () => void; children: React.ReactNode };

/** Marco del panel: barra lateral fija + contenido. En pantallas angostas la barra pasa arriba. */
export default function Shell({ account, error, retry, children }: Props) {
  const { t } = useLang();
  const path = (usePathname() || "/").replace(/\/+$/, "") || "/";
  const router = useRouter();
  const [leaving, setLeaving] = useState(false);

  const logout = async () => {
    setLeaving(true);
    try { await api.logout(); } catch { /* si falla, igual salimos de la vista */ }
    router.replace("/login/");
  };

  const items = [
    { href: "/", label: t("nav.devices"), shape: <rect x="2" y="2" width="12" height="12" /> },
    { href: "/activate/", label: t("nav.activate"), shape: <path d="M8 2 14.5 14h-13z" /> },
  ];

  return (
    <div className="shell">
      <a className="skip" href="#main">{t("skip")}</a>
      <aside className="side">
        <Link href="/" className="side-brand" aria-label="NetSpider"><Brand /></Link>
        <nav aria-label={t("nav.label")}>
          <ul className="side-nav">
            {items.map((it) => {
              const on = path === (it.href.replace(/\/+$/, "") || "/");
              return (
                <li key={it.href}>
                  <Link href={it.href} aria-current={on ? "page" : undefined}>
                    <svg viewBox="0 0 16 16" aria-hidden="true">{it.shape}</svg>
                    {it.label}
                  </Link>
                </li>
              );
            })}
          </ul>
        </nav>
        <div className="side-foot">
          {account && (
            <div className="who">
              <span className="who-k">{t("nav.signedin")}</span>
              <span className="who-n">{account.name}</span>
              <span className="who-e" title={account.email}>{account.email}</span>
            </div>
          )}
          <div className="side-row">
            <button type="button" className="btn btn-ghost btn-sm" onClick={logout} disabled={leaving || !account}>{t("nav.logout")}</button>
            <LangToggle />
          </div>
        </div>
      </aside>
      <main id="main" className="main">
        {error ? (
          <div className="state-block">
            <ErrorNotice error={error} />
            <button type="button" className="btn btn-ghost" onClick={retry}>{t("retry")}</button>
          </div>
        ) : !account ? (
          <Spinner label={t("loading")} />
        ) : children}
      </main>
    </div>
  );
}
