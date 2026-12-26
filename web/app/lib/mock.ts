// Backend de mentira, en memoria, para ver todas las pantallas sin servicio de cuentas.
// Se activa con NEXT_PUBLIC_MOCK=1 al compilar o con ?mock=1 en la URL (queda para la pestaña).
// Escenarios por parámetro de URL (ver README). Nada de datos reales: example.com y llaves inventadas.
import { ApiError, type Account, type Device, type EnrollLookup, type LocalEnrollState, type LocalStatus } from "./api";

type Pending = EnrollLookup & { expiresAt: number; state: "pending" | "approved" | "denied" };

const MIN = 60_000, HOUR = 60 * MIN, DAY = 24 * HOUR;
const iso = (msAgo: number) => new Date(Date.now() - msAgo).toISOString();
const fp = (seed: string) => `SHA256:${(seed + "ExampleKeyFingerprintNotARealOne0000000000000").slice(0, 43)}`;

const ACCOUNT: Account = { id: "acc_demo", email: "ada@example.com", name: "Ada Example" };

function seedDevices(): Device[] {
  return [
    { name: "home-pc", kind: "pc", online: true, revoked: false, fingerprint: fp("hPc7"), created_at: iso(41 * DAY), last_seen: iso(20_000) },
    { name: "macbook", kind: "pc", online: true, revoked: false, fingerprint: fp("mBk2"), created_at: iso(33 * DAY), last_seen: iso(50_000) },
    { name: "pixel-8", kind: "phone", online: false, revoked: false, fingerprint: fp("pX8q"), created_at: iso(30 * DAY), last_seen: iso(2 * HOUR + 14 * MIN) },
    { name: "office-server", kind: "pc", online: false, revoked: false, fingerprint: fp("oSv9"), created_at: iso(12 * DAY), last_seen: iso(3 * DAY) },
    { name: "galaxy-tab", kind: "phone", online: false, revoked: false, fingerprint: fp("gTb4"), created_at: iso(26 * HOUR), last_seen: "" },
    { name: "old-laptop", kind: "pc", online: false, revoked: true, fingerprint: fp("oLd1"), created_at: iso(120 * DAY), last_seen: iso(58 * DAY) },
  ];
}

type Store = {
  latency: number;
  fail: boolean;
  authed: boolean;
  devices: Device[];
  pending: Record<string, Pending>;
  tickets: Record<string, { createdAt: number; ttl: number; scanned: boolean }>;
  qr: { auto: boolean; ttl: number; n: number };
  local: LocalStatus;
  enroll: { state: LocalEnrollState; startedAt: number; forever: boolean; name: string };
};

let S: Store | null = null;

const SESSIONS = () => [
  { from: "pixel-8", since: iso(47 * MIN), path: "direct" as const, rtt_ms: 38 },
  { from: "macbook", since: iso(3 * HOUR + 5 * MIN), path: "relay" as const, rtt_ms: 121 },
];
const PEERS = () => [
  { name: "macbook", kind: "pc" as const, online: true },
  { name: "pixel-8", kind: "phone" as const, online: true },
  { name: "office-server", kind: "pc" as const, online: false },
  { name: "galaxy-tab", kind: "phone" as const, online: false },
];
const LOCAL_ENROLL = { user_code: "K7M-42Q", expires_in: 600 };

function init(): Store {
  const q = new URLSearchParams(window.location.search);
  // Los escenarios se recuerdan en la pestaña para que sobrevivan a la navegación.
  const pick = (k: string): string | null => {
    const v = q.get(k);
    try {
      if (v !== null) sessionStorage.setItem(`ns-mock-${k}`, v);
      return v ?? sessionStorage.getItem(`ns-mock-${k}`);
    } catch { return v; }
  };
  const auth = pick("auth"), devices = pick("devices"), desktop = pick("desktop") ?? "on", qr = pick("qr");
  const enrolled = !["new", "pending", "approved", "denied", "expired"].includes(desktop);
  const off = desktop === "off";

  return {
    latency: q.has("still") ? 0 : q.has("slow") ? 1600 : 320,
    fail: q.has("fail"),
    authed: auth !== "out",
    devices: devices === "empty" ? [] : seedDevices(),
    tickets: {},
    // ?qr=wait: nadie escanea; ?qr=fast: nadie escanea y el QR rota cada 15 s.
    qr: { auto: qr !== "wait" && qr !== "fast", ttl: qr === "fast" ? 15 : 60, n: 0 },
    pending: {
      "K7M-42Q": { name: "studio-laptop", kind: "pc", fingerprint: fp("sLp5"), expires_in: 0, expiresAt: Date.now() + 9 * MIN + 30_000, state: "pending" },
      "P4X-9TD": { name: "pixel-9", kind: "phone", fingerprint: fp("pX9d"), expires_in: 0, expiresAt: Date.now() + 4 * MIN, state: "pending" },
    },
    local: {
      version: "0.8.0-mock",
      enrolled,
      device: enrolled ? "home-pc" : "",
      account_email: enrolled ? ACCOUNT.email : "",
      access: enrolled && !off,
      signaling: !enrolled || off ? "off" : desktop === "connecting" ? "connecting" : "connected",
      sessions: enrolled && !off && desktop !== "idle" && desktop !== "connecting" ? SESSIONS() : [],
      peers: enrolled ? PEERS() : [],
    },
    enroll: {
      state: desktop === "new" ? "idle" : enrolled ? "idle" : (desktop as LocalEnrollState),
      startedAt: Date.now(),
      forever: desktop === "pending",
      name: "studio-laptop",
    },
  };
}

const bad = (status: number, msg: string) => new ApiError(status, msg);
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
type Body = Record<string, unknown>;
const str = (b: Body, k: string) => (typeof b[k] === "string" ? (b[k] as string).trim() : "");

function setAuthed(s: Store, on: boolean) {
  s.authed = on;
  try { sessionStorage.setItem("ns-mock-auth", on ? "in" : "out"); } catch {}
}
function needSession(s: Store) { if (!s.authed) throw bad(401, "sin sesión"); }

function findPending(s: Store, code: string): Pending {
  const c = code.toUpperCase();
  if (c === "EXP-000") throw bad(404, "el código venció");
  const p = s.pending[c];
  if (!p || p.state !== "pending") throw bad(404, "código desconocido");
  if (p.expiresAt < Date.now()) throw bad(404, "el código venció");
  return p;
}

function becomeEnrolled(s: Store) {
  s.local = { ...s.local, enrolled: true, device: s.enroll.name || "studio-laptop", account_email: ACCOUNT.email, access: true, signaling: "connected", sessions: [], peers: PEERS() };
}

function handle(s: Store, method: string, path: string, query: URLSearchParams, b: Body): unknown {
  switch (`${method} ${path}`) {
    /* ── Cuenta ── */
    case "POST /api/auth/register": {
      const email = str(b, "email");
      if (!email.includes("@") || str(b, "password").length < 8) throw bad(400, "datos inválidos");
      if (email === "taken@example.com" || email === ACCOUNT.email) throw bad(409, "ya existe una cuenta con ese correo");
      return { message: "Revisa tu correo para verificar la cuenta." };
    }
    case "POST /api/auth/verify": {
      const token = str(b, "token");
      if (!token || token === "expired" || token === "bad") throw bad(400, "enlace inválido o vencido");
      if (str(b, "password") === "wrong") throw bad(401, "esa no es la contraseña de este enlace");
      setAuthed(s, true);
      return { account: ACCOUNT };
    }
    case "POST /api/auth/login": {
      const email = str(b, "email"), password = str(b, "password");
      if (email === "limit@example.com") throw bad(429, "demasiados intentos");
      if (email === "unverified@example.com") throw bad(403, "correo sin verificar");
      if (!email || password === "wrong" || password.length < 1) throw bad(401, "correo o contraseña incorrectos");
      setAuthed(s, true);
      return { account: { ...ACCOUNT, email: email.endsWith("@example.com") ? email : ACCOUNT.email } };
    }
    case "POST /api/auth/logout": setAuthed(s, false); return { ok: true };
    case "POST /api/auth/forgot-password": return { message: "Si existe una cuenta con ese correo, enviamos un enlace." };
    case "POST /api/auth/reset-password": {
      const token = str(b, "token");
      if (!token || token === "expired" || token === "bad") throw bad(400, "enlace inválido o vencido");
      if (str(b, "new_password").length < 8) throw bad(400, "contraseña muy corta");
      return { ok: true };
    }
    case "GET /api/auth/me": needSession(s); return { account: ACCOUNT };

    /* ── Inscripción ── */
    case "GET /api/enroll/lookup": {
      needSession(s);
      const p = findPending(s, query.get("code") ?? "");
      return { name: p.name, kind: p.kind, fingerprint: p.fingerprint, expires_in: Math.max(0, Math.round((p.expiresAt - Date.now()) / 1000)) };
    }
    case "POST /api/enroll/approve": {
      needSession(s);
      const p = findPending(s, str(b, "code"));
      p.state = "approved";
      const device: Device = { name: p.name, kind: p.kind, online: true, revoked: false, fingerprint: p.fingerprint, created_at: iso(0), last_seen: iso(0) };
      s.devices = [device, ...s.devices.filter((d) => d.name !== device.name)];
      return { device: device.name };
    }
    case "POST /api/enroll/deny": {
      needSession(s);
      findPending(s, str(b, "code")).state = "denied";
      return { ok: true };
    }

    /* ── Teléfono por QR ── */
    case "POST /api/enroll/ticket": {
      needSession(s);
      const ticket = `mockticket${++s.qr.n}x${Math.random().toString(36).slice(2, 10)}`;
      s.tickets[ticket] = { createdAt: Date.now(), ttl: s.qr.ttl, scanned: false };
      return { ticket, url: `/phone/?ticket=${ticket}&mock=1`, expires_in: s.qr.ttl };
    }
    case "GET /api/enroll/ticket": {
      needSession(s);
      const tk = s.tickets[query.get("ticket") ?? ""];
      if (!tk) throw bad(404, "ticket desconocido");
      const age = Date.now() - tk.createdAt;
      // El primer QR lo "escanea" solo un teléfono a los 6 s; los siguientes quedan esperando.
      if (!tk.scanned && s.qr.auto && age > 6000 && age < tk.ttl * 1000) {
        tk.scanned = true; s.qr.auto = false;
        s.pending["P4X-9TD"] = { name: "pixel-9", kind: "phone", fingerprint: fp("pX9d"), expires_in: 0, expiresAt: Date.now() + 10 * MIN, state: "pending" };
      }
      if (tk.scanned) {
        const p = s.pending["P4X-9TD"];
        return { state: "scanned", name: p.name, kind: p.kind, code: "P4X-9TD", fingerprint: p.fingerprint, expires_in: Math.max(0, Math.round((p.expiresAt - Date.now()) / 1000)) };
      }
      return { state: age >= tk.ttl * 1000 ? "expired" : "waiting" };
    }

    /* ── Equipos ── */
    case "GET /api/devices": needSession(s); return { devices: s.devices };
    case "POST /api/devices/revoke": {
      needSession(s);
      const d = s.devices.find((x) => x.name === str(b, "name"));
      if (!d) throw bad(404, "no existe");
      d.revoked = true; d.online = false;
      return { ok: true };
    }
    case "POST /api/devices/remove": {
      needSession(s);
      if (!s.devices.some((x) => x.name === str(b, "name"))) throw bad(404, "no existe");
      s.devices = s.devices.filter((x) => x.name !== str(b, "name"));
      return { ok: true };
    }

    /* ── Agente local ── */
    case "GET /local/status": return { ...s.local };
    case "POST /local/access": {
      const on = b.on === true;
      s.local = { ...s.local, access: on, signaling: on ? "connected" : "off", sessions: on ? s.local.sessions : [] };
      return { access: on };
    }
    case "POST /local/enroll/start": {
      const name = str(b, "name");
      if (!name) throw bad(400, "falta el nombre");
      if (name === "home-pc") throw bad(409, "ya hay un equipo con ese nombre");
      s.enroll = { ...s.enroll, state: "pending", startedAt: Date.now(), name };
      return { ...LOCAL_ENROLL, verify_url_complete: `/activate/?code=${LOCAL_ENROLL.user_code}&mock=1` };
    }
    case "GET /local/enroll/status": {
      const e = s.enroll;
      // En el escenario "new" la aprobación llega sola a los 7 s, para ver el flujo completo.
      if (e.state === "pending" && !e.forever && Date.now() - e.startedAt > 7000) e.state = "approved";
      if (e.state === "approved" && !s.local.enrolled) becomeEnrolled(s);
      if (e.state === "pending") {
        const left = Math.max(0, LOCAL_ENROLL.expires_in - Math.round((Date.now() - e.startedAt) / 1000));
        return { state: e.state, ...LOCAL_ENROLL, expires_in: left, verify_url_complete: `/activate/?code=${LOCAL_ENROLL.user_code}&mock=1` };
      }
      return { state: e.state };
    }
    case "POST /local/logout": {
      s.local = { ...s.local, enrolled: false, device: "", account_email: "", access: false, signaling: "off", sessions: [], peers: [] };
      s.enroll = { ...s.enroll, state: "idle", forever: false };
      return { ok: true };
    }
  }
  throw bad(404, `mock: ruta desconocida ${method} ${path}`);
}

export async function mockRequest<T>(method: string, fullPath: string, body?: unknown): Promise<T> {
  if (!S) {
    S = init();
    try {
      // Un inicio de sesión hecho en esta pestaña gana, salvo que la URL diga otra cosa.
      const saved = sessionStorage.getItem("ns-mock-auth");
      if (saved && !new URLSearchParams(window.location.search).has("auth")) S.authed = saved === "in";
    } catch {}
  }
  const s = S;
  if (s.latency) await sleep(s.latency);
  if (s.fail) throw bad(500, "mock: fallo forzado (?fail=1)");
  const [path, qs = ""] = fullPath.split("?");
  const out = handle(s, method, path, new URLSearchParams(qs), (body ?? {}) as Body);
  return JSON.parse(JSON.stringify(out)) as T;
}
