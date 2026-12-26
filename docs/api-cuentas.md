# API de cuentas (fase 8)

Contrato entre el panel web, la app de escritorio, la CLI y el servicio de cuentas
(`core/account`). Todo es JSON. Los errores responden `{"error": "mensaje"}` con el estado HTTP
que corresponda (400 datos inválidos, 401 sin sesión, 403 no permitido, 404 no existe, 409 ya
existe, 429 demasiados intentos).

El panel y la API se sirven desde el **mismo origen** (la API cuelga de `/api`), así que la sesión
es una cookie `ns_session` (HttpOnly, SameSite=Lax). La CLI no usa cookie: firma cada pedido con la
llave del equipo (`Authorization: RDA-Device …`).

## Cuenta (correo y contraseña, con recuperación por correo)

| Método y ruta | Cuerpo | Respuesta |
|---|---|---|
| `POST /api/auth/register` | `{email, name, password}` (contraseña de 8 caracteres a 72 bytes) | `{message}`; envía un correo con enlace `/verify?token=…` |
| `POST /api/auth/verify` | `{token, password}` | `{account}` + cookie. La contraseña es la del registro que generó ese enlace: sin ella (o con otra) responde 401 y no pasa nada. Así el enlace de un registro ajeno no le sirve a quien lo recibe, y abrir un enlace no inicia sesión por sí solo |
| `POST /api/auth/login` | `{email, password}` | `{account}` + cookie. 403 si el correo no está verificado |
| `POST /api/auth/logout` | — | `{ok: true}` |
| `POST /api/auth/forgot-password` | `{email}` | `{message}` genérico siempre; si existe, envía enlace `/reset?token=…` (30 min) |
| `POST /api/auth/reset-password` | `{token, new_password}` | `{ok: true}` |
| `GET /api/auth/me` | — | `{account}` o 401 |

`account` = `{id, email, name}`.

## Inscripción de un equipo

| Método y ruta | Sesión | Cuerpo | Respuesta |
|---|---|---|---|
| `POST /api/enroll/start` | no | `{name, kind, pubkey}` | `{device_code, user_code, verify_url, verify_url_complete, expires_in, interval}` |
| `POST /api/enroll/poll` | no | `{device_code}` | `{state}` y, si `approved`: `{device, account, account_email, cert, ca, signaling_url}` |
| `GET /api/enroll/lookup?code=K7M-42Q` | sí | — | `{name, kind, fingerprint, expires_in}` |
| `POST /api/enroll/approve` | sí | `{code}` | `{device}` |
| `POST /api/enroll/deny` | sí | `{code}` | `{ok: true}` |

### Teléfono por QR

El panel muestra un QR que cambia cada minuto; el teléfono lo abre con su cámara y queda
pidiendo entrar sin iniciar sesión ni escribir nada. El dueño confirma en el panel.

| Método y ruta | Sesión | Cuerpo | Respuesta |
|---|---|---|---|
| `POST /api/enroll/ticket` | sí | — | `{ticket, url, expires_in}`: `url` es lo que va en el QR (`/phone/?ticket=…`); vale 60 s (+2 de margen) y una sola vez |
| `GET /api/enroll/ticket?ticket=…` | sí | — | `{state}`: `waiting` (nadie lo usó), `expired`, o `scanned` con `{name, kind, code, fingerprint, expires_in}` |
| `POST /api/enroll/start` | no | `{name, kind, pubkey, ticket}` | igual que sin `ticket`; el pedido queda asociado al panel que mostró el QR |

- Con `scanned`, el panel muestra el equipo y su `code` y aprueba o rechaza con las rutas de siempre
  (`/api/enroll/approve`, `/api/enroll/deny`). El teléfono muestra ese mismo código: se comparan.
- Página `/phone/?ticket=…`: es adonde lleva el QR. Tiene un botón que abre la app con
  `intent://enroll?ticket=<ticket>&api=<origen>#Intent;scheme=netspider;package=dev.jmbustos.rda;end`
  (`api` = origen del panel, codificado) y, si la app no está instalada, dice cómo conseguirla.

- `kind`: `pc` o `phone`. `pubkey`: línea `ssh-ed25519 AAAA…`. `state`: `pending`, `approved`,
  `denied` o `expired`.
- `verify_url_complete` = `verify_url` + `?code=<user_code>`: la app la abre en el navegador del
  equipo nuevo (camino normal). El código escrito a mano es la alternativa. En los dos casos, la
  página de aprobación muestra el código y el dueño comprueba que sea el de la pantalla del equipo
  nuevo: si alguien le pasó SU enlace, el código es otro.

## Equipos de la cuenta (con sesión)

| Método y ruta | Cuerpo | Respuesta |
|---|---|---|
| `GET /api/devices` | — | `{devices: [{name, kind, online, revoked, fingerprint, created_at, last_seen}]}` |
| `POST /api/devices/revoke` | `{name}` | `{ok: true}`: deja de poder conectarse y se cortan sus sesiones abiertas |
| `POST /api/devices/remove` | `{name}` | `{ok: true}`: lo quita de la cuenta (mismo efecto, y deja de listarse). Si falla a medias, el equipo sigue listado como revocado y se puede repetir |
| `GET /api/devices/revoked` | — | `{revoked: ["SHA256:…"]}`: huellas de las llaves que la cuenta ya no acepta; la consulta cada agente al conectarse |
| `POST /api/devices/cert` | — | `{cert}`: certificado nuevo para el equipo que firma el pedido (solo con la firma de un equipo, no con la cookie) |

- El certificado de un equipo vale 48 h; cada equipo lo renueva solo antes de usarlo. Uno revocado
  o quitado no puede.
- Las llaves revocadas se guardan por huella, aparte de los equipos, hasta que su último
  certificado ya no pueda valer. Reusar el nombre de un equipo quitado no las afecta. Si el dueño
  vuelve a aprobar esa misma llave, deja de estar revocada.
- Cuando esa lista cambia, los agentes conectados reciben por la señalización
  `{"type":"revoked","data":{"name","key"}}`. Con `key`: cierran las sesiones abiertas con esa
  llave. Siempre: vuelven a pedir `GET /api/devices/revoked`, que es la lista que manda (también
  la piden al conectarse y cada 10 minutos, por si se perdió un aviso).
- Un pedido firmado por un equipo que la cuenta no tiene o ya revocó recibe **410** ("este
  equipo ya no es parte de la cuenta"), distinto de un fallo pasajero (5xx) y de una firma
  mala (401). Con un 410 el agente se cierra: no deja entrar a nadie y corta lo abierto, hasta
  que una consulta posterior vuelva a salir bien.
- Al revocar, el aviso `revoked` sale antes de cortar la conexión del equipo revocado, para
  que también le llegue a él. Los clientes (`rda ssh`, el teléfono) además comparan sus
  sesiones abiertas con la lista de equipos al conectar la señalización, tras cada aviso y al
  abrir una sesión: sueltan las que van a un equipo que ya no está o que cambió de llave.
- Inicio de sesión: 10 intentos por correo y origen cada 15 min (quien prueba contraseñas se
  bloquea a sí mismo, no al dueño), 200 por correo y 40 por origen. Los correos son una
  dirección sola: no se aceptan formas como `Nombre <correo>`.
- **La identidad de un equipo es su llave; el nombre es una etiqueta.** Una llave aparece una
  sola vez en la cuenta: inscribir de nuevo el mismo equipo con otro nombre lo renombra (no lo
  duplica), y revocar o quitar un equipo deja fuera a su llave, se llame como se llame (tampoco
  sirve para firmar pedidos a esta API).
- Un pedido de inscripción que vino del QR del panel solo lo ve y lo aprueba la cuenta que
  mostró ese QR. Uno con código lo aprueba quien tenga el código y una sesión: por eso el equipo
  muestra a qué cuenta entró, y la app de escritorio no enciende el acceso remoto por su cuenta.
- El aviso `revoked` llega a todas las conexiones de la cuenta, no solo a los agentes: quien
  tenga una sesión abierta HACIA el equipo revocado también la suelta.
- Una conexión de señalización que el servidor ya no reconoce (equipo revocado o quitado) se
  corta al primer mensaje; al reconectar, el equipo recibe el rechazo.
- Si al aprobar ya existe otro equipo con ese nombre, el nuevo entra como `nombre-2`, `nombre-3`…
  (`/api/enroll/approve` y `/api/enroll/poll` devuelven el nombre final).

Fechas en RFC 3339; `last_seen` puede venir vacío.

## Páginas del panel

`/login`, `/register`, `/forgot`, `/reset?token=…`, `/verify?token=…`, `/activate?code=…`
(aprobar un equipo), `/phone?ticket=…` (adonde lleva el QR; no requiere sesión) y `/` (equipos de la cuenta).

## API local de la app de escritorio

La sirve el propio agente en `127.0.0.1` (solo esa máquina; exige el token que la app pone en la
URL al abrir la ventana, y lo guarda la página en memoria: `X-NS-Local: <token>`).

| Método y ruta | Cuerpo | Respuesta |
|---|---|---|
| `GET /local/status` | — | `{version, enrolled, device, account_email, access, signaling, sessions, peers}` |
| `POST /local/access` | `{on}` | `{access}`: enciende o apaga el acceso remoto a este equipo |
| `POST /local/enroll/start` | `{name}` | `{user_code, verify_url_complete, expires_in}` y abre el navegador |
| `GET /local/enroll/status` | — | `{state}` (`idle`, `pending`, `approved`, `denied`, `expired`); mientras está `pending` repite `user_code`, `verify_url_complete` y `expires_in` |
| `POST /local/logout` | — | `{ok: true}`: quita este equipo de la cuenta en este PC |

- `signaling`: `off`, `connecting` o `connected`.
- `sessions`: `[{from, since, path, rtt_ms}]` con `path` = `direct` o `relay`.
- `peers`: `[{name, kind, online}]`, los demás equipos de la cuenta.
