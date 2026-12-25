"use client";

import { useCallback, useEffect, useState, type CSSProperties } from "react";
import { dict, type Key, type Lang } from "./i18n";
import SpiderWeb from "./spider-web";
import Terminal from "./terminal";
import Platforms from "./platforms";
import Waitlist from "./waitlist";

const REPO = "https://github.com/jmbustos1/remote-dev-access";

/* Retardo de entrada: escalonado corto y no uniforme (30–80 ms entre vecinos). */
const d = (ms: number) => ({ "--d": `${ms}ms` }) as CSSProperties;

// Marca: una N de un solo trazo que se desvanece hacia abajo a la derecha y termina en un nodo rojo.
// Los degradados usan coordenadas del dibujo (userSpaceOnUse): con las relativas, una línea
// perfectamente vertical no se pinta.
function Mark() {
  return (
    <svg className="mark" viewBox="0 0 32 32" aria-hidden="true">
      <defs>
        <linearGradient id="mk-diag" gradientUnits="userSpaceOnUse" x1="9" y1="8" x2="23" y2="24">
          <stop offset="0.55" stopColor="currentColor" />
          <stop offset="1" stopColor="currentColor" stopOpacity="0" />
        </linearGradient>
        <linearGradient id="mk-bar" gradientUnits="userSpaceOnUse" x1="23" y1="8" x2="23" y2="24">
          <stop offset="0.1" stopColor="currentColor" />
          <stop offset="0.8" stopColor="currentColor" stopOpacity="0" />
        </linearGradient>
      </defs>
      <g fill="none" strokeWidth="2.7" strokeLinecap="round" strokeLinejoin="round">
        <path d="M9 24V8l14 16" stroke="url(#mk-diag)" />
        <path d="M23 8v16" stroke="url(#mk-bar)" />
      </g>
      <circle cx="23" cy="8" r="3.3" fill="#e0202f" />
    </svg>
  );
}

const TICKER = (ports: string) => ["P2P", "QUIC", "SSH", "tmux", "NAT traversal", ports, "open source", "Linux", "macOS", "Windows", "Android"];

export default function Page() {
  const [lang, setLang] = useState<Lang>("en"); // inglés por defecto; el español es opcional
  const [still, setStill] = useState(false); // ?still=1: todo visible de inmediato (capturas)
  const t = useCallback((k: Key) => dict[lang][k], [lang]);

  // Idioma inicial: ?lang=, o el que la persona eligió antes. Si no, inglés.
  useEffect(() => {
    const q = new URLSearchParams(location.search);
    setStill(q.has("still"));
    let saved: string | null = null;
    try { saved = localStorage.getItem("ns-lang"); } catch {}
    const want = q.get("lang") || saved || "en";
    setLang(want === "es" ? "es" : "en");
  }, []);
  useEffect(() => { document.documentElement.lang = lang; document.title = t("meta.title"); }, [lang, t]);
  const toggle = () => {
    const next: Lang = lang === "en" ? "es" : "en";
    setLang(next);
    try { localStorage.setItem("ns-lang", next); } catch {}
  };

  // Entradas al hacer scroll: una vez por elemento.
  useEffect(() => {
    if (new URLSearchParams(location.search).has("still") || !("IntersectionObserver" in window)) return;
    document.documentElement.classList.add("js");
    const io = new IntersectionObserver((es) => es.forEach((e) => {
      if (e.isIntersecting) { e.target.classList.add("in"); io.unobserve(e.target); }
    }), { rootMargin: "0px 0px -8% 0px", threshold: 0.08 });
    document.querySelectorAll("[data-reveal]").forEach((el) => io.observe(el));
    return () => io.disconnect();
  }, []);

  return (
    <>
      <a className="skip" href="#main">{t("skip")}</a>

      {/* Capa de controles: lo único con vidrio */}
      <header className="nav glass">
        <a className="brand" href="#top" aria-label="NetSpider"><Mark /><span className="word">NetSpider</span></a>
        <nav className="links" aria-label={t("aria.nav")}>
          <a href="#como">{t("nav.how")}</a>
          <a href="#casos">{t("nav.cases")}</a>
          <a href="#seguridad">{t("nav.security")}</a>
          <a href="#plataformas">{t("nav.platforms")}</a>
          <a href="#faq">FAQ</a>
        </nav>
        <div className="nav-end">
          <button className="lang" type="button" onClick={toggle} aria-label={lang === "en" ? "Cambiar a español" : "Switch to English"}>
            {lang === "en" ? "ES" : "EN"}
          </button>
          <a className="btn btn-primary btn-sm" href="#lista">{t("nav.cta")}</a>
        </div>
      </header>

      <main id="main">
        {/* ───────── Hero ───────── */}
        <section className="hero" id="top">
          <SpiderWeb />
          <div className="glow glow-red" aria-hidden="true" />
          <div className="glow glow-blue" aria-hidden="true" />
          <div className="wrap hero-grid">
            <div className="hero-copy" data-reveal>
              <p className="eyebrow"><span className="dot" /><span>{t("hero.eyebrow")}</span></p>
              <h1>
                {t("hero.h1a")}<br /><span className="chrome">{t("hero.h1b")}</span> {t("hero.h1c")}
              </h1>
              <p className="lede">{t("hero.lede")}</p>
              <div className="cta-row">
                <a className="btn btn-primary" href="#lista">{t("hero.cta1")}</a>
                <a className="btn btn-ghost" href={REPO} rel="noopener">
                  <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true"><path fill="currentColor" d="M12 .5a11.5 11.5 0 0 0-3.64 22.41c.58.1.79-.25.79-.56v-2c-3.2.7-3.88-1.37-3.88-1.37-.52-1.33-1.28-1.69-1.28-1.69-1.05-.72.08-.7.08-.7 1.16.08 1.77 1.19 1.77 1.19 1.03 1.77 2.7 1.26 3.36.96.1-.75.4-1.26.73-1.55-2.55-.29-5.24-1.28-5.24-5.68 0-1.26.45-2.28 1.19-3.09-.12-.29-.52-1.46.11-3.05 0 0 .97-.31 3.18 1.18a11 11 0 0 1 5.78 0c2.2-1.49 3.17-1.18 3.17-1.18.63 1.59.23 2.76.11 3.05.74.81 1.19 1.83 1.19 3.09 0 4.41-2.69 5.39-5.25 5.67.41.36.78 1.06.78 2.14v3.17c0 .31.21.67.8.56A11.5 11.5 0 0 0 12 .5Z" /></svg>
                  <span>{t("hero.cta2")}</span>
                </a>
              </div>
              <ul className="facts">
                <li><b>P2P</b><span>{t("fact.p2p")}</span></li>
                <li><b>QUIC + SSH</b><span>{t("fact.enc")}</span></li>
                <li><b>0</b><span>{t("fact.ports")}</span></li>
              </ul>
            </div>
            <div className="term-wrap" data-reveal style={d(120)}>
              <Terminal lang={lang} still={still} label={t("term.aria")} note={t("term.note")} title={t("term.title")} />
            </div>
          </div>
        </section>

        {/* Marquesina: guiño a los 2000 */}
        <div className="ticker" aria-hidden="true">
          <div className="ticker-track">
            {[...TICKER(t("ticker.ports")), ...TICKER(t("ticker.ports"))].map((x, i) => (
              <span key={i} style={{ display: "contents" }}><span>{x}</span><i>✦</i></span>
            ))}
          </div>
        </div>

        {/* ───────── Cómo funciona ───────── */}
        <section className="sec" id="como">
          <div className="wrap">
            <header className="sec-head" data-reveal>
              <p className="kicker">{t("how.kicker")}</p>
              <h2>{t("how.h2")}</h2>
              <p className="sub">{t("how.sub")}</p>
            </header>
            <div className="diagram" data-reveal>
              <svg viewBox="0 0 960 300" role="img" aria-label={t("how.aria")}>
                <defs>
                  <linearGradient id="thread" gradientUnits="userSpaceOnUse" x1="190" y1="200" x2="770" y2="200">
                    <stop offset="0" stopColor="#e0202f" /><stop offset="1" stopColor="#6aa6e8" />
                  </linearGradient>
                </defs>
                <g className="d-sig">
                  <rect x="400" y="18" width="160" height="56" rx="14" />
                  <text x="480" y="42" textAnchor="middle" className="d-t">{t("how.sig")}</text>
                  <text x="480" y="60" textAnchor="middle" className="d-s">{t("how.sigs")}</text>
                  <path d="M150 170 C 220 80, 330 50, 400 46" className="d-dot" />
                  <path d="M810 170 C 740 80, 630 50, 560 46" className="d-dot" />
                </g>
                <g className="d-nat">
                  <rect x="262" y="140" width="12" height="120" rx="6" /><text x="268" y="282" textAnchor="middle" className="d-s">NAT</text>
                  <rect x="686" y="140" width="12" height="120" rx="6" /><text x="692" y="282" textAnchor="middle" className="d-s">NAT</text>
                </g>
                <path d="M190 200 H770" className="d-thread-bg" />
                <path d="M190 200 H770" className="d-thread" />
                <g className="d-dev">
                  <rect x="110" y="150" width="80" height="100" rx="16" />
                  <rect x="136" y="160" width="28" height="5" rx="2.5" className="d-notch" />
                  <text x="150" y="208" textAnchor="middle" className="d-t">{t("how.phone")}</text>
                  <text x="150" y="226" textAnchor="middle" className="d-s">4G</text>
                </g>
                <g className="d-dev">
                  <rect x="770" y="150" width="110" height="74" rx="12" />
                  <path d="M800 250h50M825 224v26" className="d-stand" />
                  <text x="825" y="184" textAnchor="middle" className="d-t">{t("how.pc")}</text>
                  <text x="825" y="202" textAnchor="middle" className="d-s">{t("how.home")}</text>
                </g>
                <text x="480" y="188" textAnchor="middle" className="d-label">{t("how.direct")}</text>
              </svg>
            </div>
            <ol className="steps">
              <li data-reveal style={d(0)}><span className="n">01</span><h3>{t("s1.h")}</h3><p>{t("s1.p")}</p></li>
              <li data-reveal style={d(60)}><span className="n">02</span><h3>{t("s2.h")}</h3><p>{t("s2.p")}</p></li>
              <li data-reveal style={d(110)}><span className="n">03</span><h3>{t("s3.h")}</h3><p>{t("s3.p")}</p></li>
            </ol>
          </div>
        </section>

        {/* ───────── Casos ───────── */}
        <section className="sec sec-alt" id="casos">
          <div className="wrap">
            <header className="sec-head" data-reveal>
              <p className="kicker">{t("cases.kicker")}</p>
              <h2>{t("cases.h2")}</h2>
              <p className="sub">{t("cases.sub")}</p>
            </header>
            <div className="cards">
              <article className="card" data-reveal style={d(0)}><span className="tag tag-red">{t("c1.tag")}</span><h3>{t("c1.h")}</h3><p>{t("c1.p")}</p></article>
              <article className="card" data-reveal style={d(60)}><span className="tag tag-blue">{t("c2.tag")}</span><h3>{t("c2.h")}</h3><p>{t("c2.p")}</p></article>
              <article className="card" data-reveal style={d(110)}><span className="tag">{t("c3.tag")}</span><h3>{t("c3.h")}</h3><p>{t("c3.p")}</p></article>
            </div>
            <div className="agent" data-reveal>
              <div>
                <h3>{t("agent.h")}</h3>
                <p>{t("agent.p")}</p>
              </div>
              <pre className="snippet" aria-hidden="true">
                <span className="c">$</span> netspider ssh {t("snip.host")}{"\n"}
                <span className="ok">✓</span> {t("snip.ok")}{"\n"}
                <span className="c">$</span> claude --continue
              </pre>
            </div>
          </div>
        </section>

        {/* ───────── Seguridad ───────── */}
        <section className="sec" id="seguridad">
          <div className="wrap">
            <header className="sec-head" data-reveal>
              <p className="kicker">{t("sec.kicker")}</p>
              <h2>{t("sec.h2")}</h2>
            </header>
            <ul className="grid4">
              <li data-reveal style={d(0)}><h3>{t("g1.h")}</h3><p>{t("g1.p")}</p></li>
              <li data-reveal style={d(50)}><h3>{t("g2.h")}</h3><p>{t("g2.p")}</p></li>
              <li data-reveal style={d(90)}><h3>{t("g3.h")}</h3><p>{t("g3.p")}</p></li>
              <li data-reveal style={d(120)}><h3>{t("g4.h")}</h3><p>{t("g4.p")}</p></li>
            </ul>
          </div>
        </section>

        {/* ───────── Plataformas ───────── */}
        <section className="sec sec-alt" id="plataformas">
          <div className="wrap">
            <header className="sec-head" data-reveal>
              <p className="kicker">{t("plat.kicker")}</p>
              <h2>{t("plat.h2")}</h2>
            </header>
            <div data-reveal><Platforms t={t} /></div>
          </div>
        </section>

        {/* ───────── Lista de espera ───────── */}
        <section className="sec" id="lista">
          <div className="wrap">
            <div className="join" data-reveal>
              <div className="join-copy">
                <p className="kicker">{t("join.kicker")}</p>
                <h2>{t("join.h2")}</h2>
                <p className="sub">{t("join.sub")}</p>
              </div>
              <Waitlist t={t} lang={lang} />
            </div>
          </div>
        </section>

        {/* ───────── FAQ ───────── */}
        <section className="sec sec-alt" id="faq">
          <div className="wrap narrow">
            <header className="sec-head" data-reveal><h2>{t("faq.h2")}</h2></header>
            <div className="faq" data-reveal>
              {([1, 2, 3, 4, 5] as const).map((n) => (
                <details key={n}><summary>{t(`q${n}`)}</summary><p>{t(`a${n}`)}</p></details>
              ))}
            </div>
          </div>
        </section>
      </main>

      <footer className="foot">
        <div className="wrap foot-grid">
          <div>
            <a className="brand" href="#top"><span className="word">NetSpider</span></a>
            <p className="fine">{t("foot.by")} <a href="https://aetern.dev" rel="noopener">aetern</a>.</p>
          </div>
          {/* Botones 88×31, como en la web de los 2000 */}
          <div className="badges" aria-hidden="true">
            <span className="b88 b-red"><b>P2P</b><i>inside</i></span>
            <span className="b88 b-blue"><b>open</b><i>source</i></span>
            <span className="b88"><b>{t("badge.made1")}</b><i>{t("badge.made2")}</i></span>
            <span className="b88 b-dark"><b>{t("badge.ports1")}</b><i>{t("badge.ports2")}</i></span>
          </div>
          <nav className="foot-links" aria-label={t("aria.foot")}>
            <a href={REPO} rel="noopener">GitHub</a>
            <a href="#faq">FAQ</a>
            <a href="#lista">{t("nav.cta")}</a>
          </nav>
        </div>
      </footer>
    </>
  );
}
