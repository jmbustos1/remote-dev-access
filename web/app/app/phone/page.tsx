"use client";

import { useEffect, useState } from "react";
import { useLang, useTitle } from "@/components/providers";
import { Brand, LangToggle } from "@/components/ui";

// Adonde lleva el QR del panel. Sin sesión: solo le pasa el ticket a la app de Android.
export default function Page() {
  const { t } = useLang();
  useTitle("phone.title");
  // undefined = aún no se leyó la URL (HTML estático); null = no vino ticket.
  const [ticket, setTicket] = useState<string | null | undefined>(undefined);
  const [origin, setOrigin] = useState("");
  useEffect(() => {
    setTicket(new URLSearchParams(window.location.search).get("ticket") || null);
    setOrigin(window.location.origin);
  }, []);

  const href = ticket
    ? `intent://enroll?ticket=${encodeURIComponent(ticket)}&api=${encodeURIComponent(origin)}#Intent;scheme=netspider;package=dev.jmbustos.rda;end`
    : undefined;

  return (
    <div className="phone">
      <header className="phone-top"><Brand /><LangToggle /></header>
      <main id="main" className="phone-main">
        {ticket === null ? (
          <>
            <svg className="phone-art" viewBox="0 0 96 96" aria-hidden="true">
              <rect x="2" y="2" width="92" height="92" fill="#f5f5f7" />
              <path d="M14 14h24v24H14zM58 14h24v24H58zM14 58h24v24H14z" fill="none" stroke="#050506" strokeWidth="6" />
              <rect x="58" y="58" width="12" height="12" fill="#e0202f" /><rect x="72" y="72" width="10" height="10" fill="#050506" />
            </svg>
            <p className="kicker">{t("phone.kicker")}</p>
            <h1>{t("phone.noticket.h")}</h1>
            <p className="lede">{t("phone.noticket.p")}</p>
          </>
        ) : (
          <>
            <p className="kicker">{t("phone.kicker")}</p>
            <h1>{t("phone.h")}</h1>
            <p className="lede">{t("phone.p")}</p>
            <a className="btn btn-primary btn-lg btn-block" href={href} aria-disabled={!href}>{t("phone.open")}</a>
            <p className="phone-valid">{t("phone.valid")}</p>
            <section className="phone-help" aria-labelledby="noapp">
              <h2 id="noapp">{t("phone.noapp.h")}</h2>
              <p>{t("phone.noapp.p")}</p>
              <p>{t("phone.android")}</p>
            </section>
          </>
        )}
      </main>
    </div>
  );
}
