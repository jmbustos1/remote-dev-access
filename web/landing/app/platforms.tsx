"use client";

import { useRef, useState } from "react";
import type { Key } from "./i18n";

type State = "ok" | "mid" | "wait";
const TABS: { id: string; name: string; state: State; label: Key; text: Key }[] = [
  { id: "linux", name: "Linux", state: "ok", label: "st.ok", text: "p.linux" },
  { id: "mac", name: "macOS", state: "ok", label: "st.ok", text: "p.mac" },
  { id: "win", name: "Windows", state: "mid", label: "st.wsl", text: "p.win" },
  { id: "android", name: "Android", state: "ok", label: "st.ok", text: "p.android" },
  { id: "ios", name: "iPhone", state: "wait", label: "st.wait", text: "p.ios" },
];

// Control segmentado con una píldora que se desliza (solo transform).
export default function Platforms({ t }: { t: (k: Key) => string }) {
  const [i, setI] = useState(0);
  const [live, setLive] = useState(false); // la entrada del panel se anima solo tras el primer cambio
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  const pick = (n: number, focus = false) => {
    setLive(true);
    setI(n);
    if (focus) refs.current[n]?.focus();
  };
  const tab = TABS[i];
  return (
    <div className="plat">
      <div className="seg glass" role="tablist" aria-label={t("aria.plat")}>
        <span className="seg-pill" aria-hidden="true" style={{ transform: `translateX(${i * 100}%)` }} />
        {TABS.map((x, n) => (
          <button
            key={x.id}
            ref={(el) => { refs.current[n] = el; }}
            role="tab"
            type="button"
            aria-selected={n === i}
            tabIndex={n === i ? 0 : -1}
            onClick={() => pick(n)}
            onKeyDown={(e) => {
              if (e.key === "ArrowRight") pick((n + 1) % TABS.length, true);
              if (e.key === "ArrowLeft") pick((n - 1 + TABS.length) % TABS.length, true);
            }}
          >
            {x.name}
          </button>
        ))}
      </div>
      <div className={live ? "panels live" : "panels"}>
        <div className="panel on" key={tab.id} role="tabpanel">
          <span className={`state ${tab.state}`}>{t(tab.label)}</span>
          <p>{t(tab.text)}</p>
        </div>
      </div>
    </div>
  );
}
