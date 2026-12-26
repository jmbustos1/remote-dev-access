// Todas las llamadas del panel y de la app de escritorio. Contrato: docs/api-cuentas.md.
// /api/*  -> mismo origen, cookie de sesión (credentials: "include").
// /local/* -> agente en 127.0.0.1; token de location.hash (#t=…) en la cabecera X-NS-Local.

export type Kind = "pc" | "phone";
export type Account = { id: string | number; email: string; name: string };

export type Device = {
  name: string;
  kind: Kind;
  online: boolean;
  revoked: boolean;
  fingerprint: string;
  created_at: string; // RFC 3339
  last_seen: string; // RFC 3339 o vacío
};

export type EnrollLookup = { name: string; kind: Kind; fingerprint: string; expires_in: number };

// Teléfono por QR
export type EnrollTicket = { ticket: string; url: string; expires_in: number };
export type TicketScan = { name: string; kind: Kind; code: string; fingerprint: string; expires_in: number };
export type TicketStatus = { state: "waiting" | "expired" } | ({ state: "scanned" } & TicketScan);

export type Signaling = "off" | "connecting" | "connected";
export type Session = { from: string; since: string; path: "direct" | "relay"; rtt_ms: number };
export type Peer = { name: string; kind: Kind; online: boolean };
export type LocalStatus = {
  version: string;
  enrolled: boolean;
  device: string;
  account_email: string;
  access: boolean;
  signaling: Signaling;
  sessions: Session[] | null;
  peers: Peer[] | null;
};
export type LocalEnrollState = "idle" | "pending" | "approved" | "denied" | "expired";
export type LocalEnrollStart = { user_code: string; verify_url_complete: string; expires_in: number };
// El contrato solo promete {state}. Si el agente además repite los datos del pedido en curso,
// la ventana puede volver a mostrar el código tras recargarse.
export type LocalEnrollStatus = { state: LocalEnrollState } & Partial<LocalEnrollStart>;

export class ApiError extends Error {
  status: number; // 0 = no hubo respuesta (red caída, agente apagado)
  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

/* ── Modo de prueba ── */
export function isMock(): boolean {
  if (process.env.NEXT_PUBLIC_MOCK === "1") return true;
  // Solo al desarrollar. En el sitio publicado, ?mock=1 no hace nada: mostraba equipos de
  // mentira (y un "Revoke" que no revocaba) a quien llegara con un enlace armado.
  if (process.env.NODE_ENV === "production") return false;
  if (typeof window === "undefined") return false;
  try {
    const q = new URLSearchParams(window.location.search).get("mock");
    if (q === "1") { sessionStorage.setItem("ns-mock", "1"); return true; }
    if (q === "0") { sessionStorage.removeItem("ns-mock"); return false; }
    return sessionStorage.getItem("ns-mock") === "1";
  } catch {
    return false;
  }
}

/* ── Token de la API local: solo en memoria ── */
let localToken = "";
export function initLocalToken(): void {
  if (typeof window === "undefined") return;
  const m = /(?:^#|&)t=([^&]+)/.exec(window.location.hash);
  if (m) localToken = decodeURIComponent(m[1]);
}

async function request<T>(method: "GET" | "POST", path: string, body?: unknown): Promise<T> {
  if (isMock()) {
    const { mockRequest } = await import("./mock");
    return mockRequest<T>(method, path, body);
  }
  const local = path.startsWith("/local/");
  const headers: Record<string, string> = { Accept: "application/json" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (local) headers["X-NS-Local"] = localToken;

  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: local ? "same-origin" : "include",
      cache: "no-store",
    });
  } catch {
    throw new ApiError(0, "network");
  }
  let data: unknown = null;
  try { data = await res.json(); } catch { /* cuerpo vacío o no JSON */ }
  if (!res.ok) {
    const msg = data && typeof data === "object" && "error" in data ? String((data as { error: unknown }).error) : res.statusText;
    throw new ApiError(res.status, msg);
  }
  return data as T;
}

const get = <T,>(p: string) => request<T>("GET", p);
const post = <T,>(p: string, body?: unknown) => request<T>("POST", p, body);

export const api = {
  // Cuenta
  register: (email: string, name: string, password: string) => post<{ message: string }>("/api/auth/register", { email, name, password }),
  // Confirma el correo con el enlace Y la contraseña con que se pidió; deja la sesión iniciada.
  verify: (token: string, password: string) => post<{ account: Account }>("/api/auth/verify", { token, password }),
  login: (email: string, password: string) => post<{ account: Account }>("/api/auth/login", { email, password }),
  logout: () => post<{ ok: true }>("/api/auth/logout"),
  forgotPassword: (email: string) => post<{ message: string }>("/api/auth/forgot-password", { email }),
  resetPassword: (token: string, new_password: string) => post<{ ok: true }>("/api/auth/reset-password", { token, new_password }),
  me: () => get<{ account: Account }>("/api/auth/me"),

  // Inscripción (lado del panel)
  enrollLookup: (code: string) => get<EnrollLookup>(`/api/enroll/lookup?code=${encodeURIComponent(code)}`),
  // device: el nombre con que quedó (puede ser "nombre-2" si el pedido ya estaba tomado).
  enrollApprove: (code: string) => post<{ device: string }>("/api/enroll/approve", { code }),
  enrollDeny: (code: string) => post<{ ok: true }>("/api/enroll/deny", { code }),
  enrollTicket: () => post<EnrollTicket>("/api/enroll/ticket"),
  enrollTicketStatus: (ticket: string) => get<TicketStatus>(`/api/enroll/ticket?ticket=${encodeURIComponent(ticket)}`),

  // Equipos
  devices: () => get<{ devices: Device[] | null }>("/api/devices"),
  revokeDevice: (name: string) => post<{ ok: true }>("/api/devices/revoke", { name }),
  removeDevice: (name: string) => post<{ ok: true }>("/api/devices/remove", { name }),

  // App de escritorio (agente local)
  localStatus: () => get<LocalStatus>("/local/status"),
  localAccess: (on: boolean) => post<{ access: boolean }>("/local/access", { on }),
  localEnrollStart: (name: string) => post<LocalEnrollStart>("/local/enroll/start", { name }),
  localEnrollStatus: () => get<LocalEnrollStatus>("/local/enroll/status"),
  localLogout: () => post<{ ok: true }>("/local/logout"),
};
