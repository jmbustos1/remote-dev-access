"use client";

import { useEffect, useRef } from "react";
import type { Lang } from "./i18n";

type Step = ["cmd" | "host" | "dim" | "ok", string, number?];

// Una conexión real, paso a paso (tiempos medidos en una red 4G).
const SCRIPT: Record<Lang, Step[]> = {
  es: [
    ["cmd", "netspider ssh macbook"],
    ["dim", "→ buscando a macbook…"],
    ["dim", "→ abriendo camino · NAT simétrico · 6 disparos"],
    ["ok", "✓ conectado directo", 38],
    ["ok", "✓ terminal en macbook (tmux) en 3,1 s"],
    ["host", "claude --continue"],
  ],
  en: [
    ["cmd", "netspider ssh macbook"],
    ["dim", "→ looking for macbook…"],
    ["dim", "→ opening a path · symmetric NAT · 6 probes"],
    ["ok", "✓ connected directly", 38],
    ["ok", "✓ terminal on macbook (tmux) in 3.1 s"],
    ["host", "claude --continue"],
  ],
};

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

export default function Terminal({ lang, still, label, note, title }: { lang: Lang; still: boolean; label: string; note: string; title: string }) {
  const body = useRef<HTMLPreElement>(null);
  const lcd = useRef<HTMLElement>(null);

  useEffect(() => {
    const term = body.current;
    const out = lcd.current;
    if (!term || !out) return;
    let alive = true;
    const instant = still || matchMedia("(prefers-reduced-motion: reduce)").matches;

    const line = (cls: string) => {
      const s = document.createElement("span");
      s.className = `ln ${cls}${instant ? " on" : ""}`;
      term.appendChild(s);
      if (!instant) requestAnimationFrame(() => requestAnimationFrame(() => s.classList.add("on")));
      return s;
    };

    async function run() {
      term!.textContent = "";
      out!.textContent = "---";
      for (const [kind, text, rtt] of SCRIPT[lang]) {
        if (!alive) return;
        if (kind === "cmd" || kind === "host") {
          const el = line("");
          const p = document.createElement("span");
          p.className = kind === "host" ? "hi" : "p";
          p.textContent = kind === "host" ? "jose@macbook ~ % " : "$ ";
          const t = document.createElement("span");
          const caret = document.createElement("span");
          caret.className = "caret";
          el.append(p, t, caret);
          if (instant) t.textContent = text;
          else {
            await wait(600);
            for (const ch of text) {
              if (!alive) return;
              t.textContent += ch;
              await wait(34 + Math.random() * 40);
            }
            await wait(380);
          }
          if (kind === "cmd") caret.remove();
        } else {
          if (!instant) await wait(kind === "ok" ? 620 : 480);
          if (!alive) return;
          line(kind).textContent = text;
          if (rtt) {
            out!.textContent = String(rtt).padStart(3, "0");
            line("dim").textContent = `  RTT ${rtt} ms`;
          }
        }
      }
    }

    // Empieza cuando la terminal entra en pantalla.
    if (instant || !("IntersectionObserver" in window)) run();
    else {
      const io = new IntersectionObserver((es) => {
        if (es[0].isIntersecting) { io.disconnect(); run(); }
      }, { threshold: 0.4 });
      io.observe(term);
      return () => { alive = false; io.disconnect(); };
    }
    return () => { alive = false; };
  }, [lang, still]);

  return (
    <>
      <span className="sticker" aria-hidden="true">BETA</span>
      <div className="term" role="img" aria-label={label}>
        <div className="term-bar glass">
          <span className="lights" aria-hidden="true"><i /><i /><i /></span>
          <span className="term-title">{title}</span>
          <span className="lcd" aria-hidden="true"><em>RTT</em><b ref={lcd}>---</b><em>ms</em></span>
        </div>
        <pre className="term-body" ref={body} aria-hidden="true" />
      </div>
      <p className="term-note">{note}</p>
    </>
  );
}
