"use client";

import { useState } from "react";
import { useLang } from "./providers";
import { Brand, LangToggle } from "./ui";

/** Pantallas sin sesión: composición geométrica a la izquierda, formulario a la derecha. */
export default function AuthLayout({ kicker, title, children }: { kicker: string; title: string; children: React.ReactNode }) {
  const { t } = useLang();
  return (
    <div className="auth">
      <a className="skip" href="#main">{t("skip")}</a>
      <aside className="auth-art" aria-hidden="true">
        <svg viewBox="0 0 480 640" preserveAspectRatio="xMidYMid slice">
          <g stroke="rgba(255,255,255,0.14)" strokeWidth="1">
            <path d="M0 160h480M0 320h480M0 480h480M160 0v640M320 0v640" />
          </g>
          <rect x="160" y="160" width="160" height="160" fill="#3f6fb4" />
          <circle cx="320" cy="320" r="80" fill="#e0202f" />
          <path d="M160 480 240 320l80 160z" fill="#f5f5f7" />
          <path d="M0 640 160 480" stroke="#f5f5f7" strokeWidth="2" />
          <circle cx="160" cy="480" r="6" fill="#f5f5f7" />
          <circle cx="400" cy="80" r="40" fill="none" stroke="#f5f5f7" strokeWidth="2" />
          <rect x="40" y="40" width="40" height="40" fill="none" stroke="#6aa6e8" strokeWidth="2" />
        </svg>
        <div className="auth-tag">
          <p className="auth-h">{t("auth.tag1")}<br />{t("auth.tag2")}</p>
          <p className="auth-sub">{t("auth.sub")}</p>
        </div>
      </aside>
      <div className="auth-side">
        <header className="auth-top">
          <a href="/" aria-label="NetSpider"><Brand /></a>
          <LangToggle />
        </header>
        <main id="main" className="auth-main">
          <p className="kicker">{kicker}</p>
          <h1>{title}</h1>
          {children}
        </main>
      </div>
    </div>
  );
}

/** Campo de contraseña con botón para verla. */
export function PasswordField({ id, label, value, onChange, autoComplete, hint, disabled }: {
  id: string; label: string; value: string; onChange: (v: string) => void; autoComplete: string; hint?: string; disabled?: boolean;
}) {
  const { t } = useLang();
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <PasswordInput id={id} value={value} onChange={onChange} autoComplete={autoComplete} hintId={hint ? `${id}-hint` : undefined} disabled={disabled} show={t("auth.show")} hide={t("auth.hide")} />
      {hint && <p className="hint" id={`${id}-hint`}>{hint}</p>}
    </div>
  );
}

function PasswordInput({ id, value, onChange, autoComplete, hintId, disabled, show, hide }: {
  id: string; value: string; onChange: (v: string) => void; autoComplete: string; hintId?: string; disabled?: boolean; show: string; hide: string;
}) {
  const [seen, setSeen] = useState(false);
  return (
    <div className="pw">
      <input id={id} className="input" type={seen ? "text" : "password"} value={value} onChange={(e) => onChange(e.target.value)}
        autoComplete={autoComplete} aria-describedby={hintId} required disabled={disabled} />
      <button type="button" className="pw-btn" onClick={() => setSeen((s) => !s)} aria-pressed={seen} aria-controls={id}>{seen ? hide : show}</button>
    </div>
  );
}
