"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { codeOk, formatCode } from "@/lib/format";
import { useLang } from "./providers";
import PhoneEnroll from "./phone-enroll";
import { Modal } from "./ui";

/** Campo de código (K7M-42Q) + botón; al enviar va a /activate?code=… */
export function CodeForm({ submitLabel, autoFocus, initial = "" }: { submitLabel: string; autoFocus?: boolean; initial?: string }) {
  const { t } = useLang();
  const router = useRouter();
  const [code, setCode] = useState(formatCode(initial));
  return (
    <form
      className="code-form"
      onSubmit={(e) => { e.preventDefault(); if (codeOk(code)) router.push(`/activate/?code=${encodeURIComponent(code)}`); }}
    >
      <div className="field">
        <label htmlFor="device-code">{t("add.code")}</label>
        <input
          id="device-code" className="input input-code" value={code} onChange={(e) => setCode(formatCode(e.target.value))}
          placeholder="K7M-42Q" inputMode="text" autoCapitalize="characters" autoComplete="off" spellCheck={false}
          maxLength={7} aria-describedby="device-code-hint" autoFocus={autoFocus} required
        />
        <p className="hint" id="device-code-hint">{t("add.code.hint")}</p>
      </div>
      <button className="btn btn-primary" type="submit" disabled={!codeOk(code)}>{submitLabel}</button>
    </form>
  );
}

type Mode = "pc" | "phone";

export default function AddDeviceDialog({ open, onClose, onAdded, initial = "pc" }: { open: boolean; onClose: () => void; onAdded?: () => void; initial?: Mode }) {
  const { t } = useLang();
  const [mode, setMode] = useState<Mode>(initial);
  useEffect(() => { if (open) setMode(initial); }, [open, initial]);
  return (
    <Modal open={open} onClose={onClose} title={t("add.h")} wide>
      <p className="modal-lede">{t("add.p")}</p>
      <div className="seg seg-tabs" role="group" aria-label={t("add.tab")}>
        <button type="button" aria-pressed={mode === "pc"} onClick={() => setMode("pc")}>
          <svg viewBox="0 0 16 16" aria-hidden="true"><rect x="2" y="2" width="12" height="12" /></svg>{t("add.tab.pc")}
        </button>
        <button type="button" aria-pressed={mode === "phone"} onClick={() => setMode("phone")}>
          <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2 14.5 14h-13z" /></svg>{t("add.tab.phone")}
        </button>
      </div>
      {mode === "phone" ? (
        /* Solo existe mientras el diálogo está abierto en esta pestaña: al cerrar deja de rotar y de preguntar. */
        <PhoneEnroll onAdded={() => onAdded?.()} onDone={onClose} />
      ) : (
      <div className="ways">
        <section className="way" aria-labelledby="way-a">
          <p className="way-tag"><svg viewBox="0 0 12 12" aria-hidden="true"><circle cx="6" cy="6" r="6" /></svg>{t("add.a.tag")}</p>
          <h3 id="way-a">{t("add.a.h")}</h3>
          <ol className="steps">
            <li>
              <span className="n">1</span>
              <div>
                <p>{t("add.a.1")}</p>
                <pre className="cmd"><code><span aria-hidden="true">$ </span>rda login</code></pre>
              </div>
            </li>
            <li><span className="n">2</span><p>{t("add.a.2")}</p></li>
            <li><span className="n">3</span><p>{t("add.a.3")}</p></li>
          </ol>
        </section>
        <section className="way way-b" aria-labelledby="way-b">
          <p className="way-tag"><svg viewBox="0 0 12 12" aria-hidden="true"><rect width="12" height="12" /></svg>{t("add.b.tag")}</p>
          <h3 id="way-b">{t("add.b.h")}</h3>
          <p className="way-p">{t("add.b.p")}</p>
          <CodeForm submitLabel={t("add.go")} />
        </section>
      </div>
      )}
    </Modal>
  );
}
