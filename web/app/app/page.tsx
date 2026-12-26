"use client";

import { Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { useSearchParams } from "next/navigation";
import { api, type Device } from "@/lib/api";
import { ago, day, full } from "@/lib/format";
import AddDeviceDialog from "@/components/add-device";
import { useLang, useTitle } from "@/components/providers";
import { useSession } from "@/components/session";
import Shell from "@/components/shell";
import { ErrorNotice, KindMark, Modal, Spinner, StatusLabel, StatusMark, type Status } from "@/components/ui";

const statusOf = (d: Device): Status => (d.revoked ? "revoked" : d.online ? "online" : "offline");
type Filter = "all" | Status;
type Confirm = { action: "revoke" | "remove"; device: Device } | null;

function Devices({ guard }: { guard: (e: unknown) => boolean }) {
  const { t, lang } = useLang();
  const params = useSearchParams();
  const [devices, setDevices] = useState<Device[] | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [adding, setAdding] = useState(false);
  const [confirm, setConfirm] = useState<Confirm>(null);
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<unknown>(null);

  const load = useCallback(async () => {
    setError(null);
    try {
      setDevices((await api.devices()).devices ?? []);
    } catch (e) {
      if (!guard(e)) setError(e);
    }
  }, [guard]);
  useEffect(() => { load(); }, [load]);
  // Refresca los puntos de estado mientras la pestaña está a la vista.
  useEffect(() => {
    const id = setInterval(() => { if (!document.hidden && !confirm) api.devices().then((r) => setDevices(r.devices ?? []), () => {}); }, 15000);
    return () => clearInterval(id);
  }, [confirm]);
  const dialog = params.get("dialog"); // add | add-phone
  useEffect(() => { if (dialog === "add" || dialog === "add-phone") setAdding(true); }, [dialog]);

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    return (devices ?? []).filter((d) =>
      (filter === "all" || statusOf(d) === filter) &&
      (!q || d.name.toLowerCase().includes(q) || d.fingerprint.toLowerCase().includes(q)));
  }, [devices, query, filter]);

  const run = async () => {
    if (!confirm) return;
    setBusy(true); setActionError(null);
    try {
      if (confirm.action === "revoke") await api.revokeDevice(confirm.device.name);
      else await api.removeDevice(confirm.device.name);
      setConfirm(null);
      await load();
    } catch (e) {
      if (!guard(e)) setActionError(e);
    } finally {
      setBusy(false);
    }
  };
  const ask = (action: "revoke" | "remove", device: Device) => { setActionError(null); setConfirm({ action, device }); };

  const all = devices ?? [];
  const counts = { all: all.length, online: all.filter((d) => statusOf(d) === "online").length, offline: all.filter((d) => statusOf(d) === "offline").length, revoked: all.filter((d) => d.revoked).length };
  const filters: Filter[] = ["all", "online", "offline", "revoked"];

  return (
    <>
      <header className="page-head">
        <div>
          <p className="kicker">{t("devices.kicker")}</p>
          <h1>{t("devices.title")}</h1>
          <p className="lede">{t("devices.sub")}</p>
        </div>
        <button type="button" className="btn btn-primary" onClick={() => setAdding(true)}>
          <svg viewBox="0 0 14 14" aria-hidden="true"><path d="M7 1v12M1 7h12" fill="none" stroke="currentColor" strokeWidth="2" /></svg>
          {t("devices.add")}
        </button>
      </header>

      {error ? (
        <div className="state-block">
          <h2>{t("devices.err.h")}</h2>
          <ErrorNotice error={error} />
          <button type="button" className="btn btn-ghost" onClick={load}>{t("retry")}</button>
        </div>
      ) : devices === null ? (
        <Spinner label={t("loading")} />
      ) : all.length === 0 ? (
        <div className="empty">
          <svg className="empty-art" viewBox="0 0 200 120" aria-hidden="true">
            <rect x="20" y="30" width="60" height="60" fill="none" stroke="#f5f5f7" strokeWidth="2" />
            <circle cx="100" cy="60" r="30" fill="#e0202f" />
            <path d="M130 90 160 30l30 60z" fill="none" stroke="#6aa6e8" strokeWidth="2" />
          </svg>
          <h2>{t("devices.empty.h")}</h2>
          <p>{t("devices.empty.p")}</p>
          <button type="button" className="btn btn-primary" onClick={() => setAdding(true)}>{t("devices.add")}</button>
        </div>
      ) : (
        <>
          <dl className="stats">
            <div><dt>{t("devices.stat.total")}</dt><dd>{counts.all}</dd></div>
            <div><dt><StatusMark status="online" />{t("devices.stat.online")}</dt><dd>{counts.online}</dd></div>
            <div><dt><StatusMark status="revoked" />{t("devices.stat.revoked")}</dt><dd>{counts.revoked}</dd></div>
          </dl>

          <div className="toolbar">
            <div className="search">
              <label htmlFor="q" className="sr">{t("devices.search")}</label>
              <svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="5" fill="none" stroke="currentColor" strokeWidth="1.5" /><path d="M11 11l4 4" stroke="currentColor" strokeWidth="1.5" /></svg>
              <input id="q" className="input" type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t("devices.search.ph")} autoComplete="off" />
            </div>
            <div className="seg" role="group" aria-label={t("devices.filter")}>
              {filters.map((f) => (
                <button key={f} type="button" aria-pressed={filter === f} onClick={() => setFilter(f)}>
                  {f === "all" ? t("devices.filter.all") : t(`status.${f}`)} <span className="seg-n">{counts[f]}</span>
                </button>
              ))}
            </div>
            <p className="count" aria-live="polite">{t("devices.count", { n: shown.length, total: all.length })}</p>
          </div>

          {shown.length === 0 ? (
            <div className="empty empty-sm">
              <h2>{t("devices.nomatch.h")}</h2>
              <p>{t("devices.nomatch.p")}</p>
              <button type="button" className="btn btn-ghost" onClick={() => { setQuery(""); setFilter("all"); }}>{t("devices.clear")}</button>
            </div>
          ) : (
            <div className="tbl-wrap" tabIndex={0} role="region" aria-label={t("devices.caption")}>
              <table className="tbl">
                <caption className="sr">{t("devices.caption")}</caption>
                <thead>
                  <tr>
                    <th scope="col">{t("devices.col.name")}</th>
                    <th scope="col">{t("devices.col.status")}</th>
                    <th scope="col">{t("devices.col.fp")}</th>
                    <th scope="col">{t("devices.col.created")}</th>
                    <th scope="col">{t("devices.col.seen")}</th>
                    <th scope="col" className="right">{t("devices.col.actions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((d) => {
                    const st = statusOf(d);
                    return (
                      <tr key={d.name} className={d.revoked ? "is-revoked" : undefined}>
                        <th scope="row">
                          <span className="dev">
                            <KindMark kind={d.kind} />
                            <span>
                              <span className="dev-name">{d.name}</span>
                              <span className="dev-kind">{t(`kind.${d.kind}`)}</span>
                            </span>
                          </span>
                        </th>
                        <td><StatusLabel status={st} /></td>
                        <td>
                          <span className="fp">
                            <code title={d.fingerprint}>{d.fingerprint}</code>
                          </span>
                        </td>
                        <td className="nowrap" title={full(d.created_at, lang)}>{day(d.created_at, lang)}</td>
                        <td className="nowrap" title={full(d.last_seen, lang)}>
                          {st === "online" ? t("devices.now") : ago(d.last_seen, lang) || t("devices.never")}
                        </td>
                        <td className="right">
                          <span className="row-actions">
                            <button type="button" className="btn btn-ghost btn-xs" onClick={() => ask("revoke", d)} disabled={d.revoked} aria-label={`${t("devices.revoke")}: ${d.name}`}>{t("devices.revoke")}</button>
                            <button type="button" className="btn btn-danger btn-xs" onClick={() => ask("remove", d)} aria-label={`${t("devices.remove")}: ${d.name}`}>{t("devices.remove")}</button>
                          </span>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}

      <AddDeviceDialog open={adding} onClose={() => setAdding(false)} onAdded={load} initial={dialog === "add-phone" ? "phone" : "pc"} />

      <Modal open={!!confirm} onClose={() => { if (!busy) setConfirm(null); }} title={confirm ? t(`${confirm.action}.h`, { name: confirm.device.name }) : ""}>
        {confirm && (
          <>
            <p className="modal-lede">{t(`${confirm.action}.p`)}</p>
            <ErrorNotice error={actionError} />
            <div className="modal-actions">
              <button type="button" className="btn btn-ghost" onClick={() => setConfirm(null)} disabled={busy}>{t("cancel")}</button>
              <button type="button" className="btn btn-primary" onClick={run} disabled={busy}>{busy ? t(`${confirm.action}.busy`) : t(`${confirm.action}.ok`)}</button>
            </div>
          </>
        )}
      </Modal>
    </>
  );
}

export default function Page() {
  useTitle("devices.title");
  const session = useSession();
  return (
    <Shell account={session.account} error={session.error} retry={session.retry}>
      <Suspense><Devices guard={session.guard} /></Suspense>
    </Shell>
  );
}
