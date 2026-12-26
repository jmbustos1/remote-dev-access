# remote-dev-access — Plan

Abrir una terminal desde el celular hacia mis PCs (detrás de wifi/NAT) para retomar sesiones de
Claude Code que viven en `tmux`. Conexión **P2P** (hole punching UDP) con señalización serverless
en AWS y relay de respaldo bajo demanda.

**Caso de uso:** dejo el PC prendido, salgo, abro la APK, toco `pc-casa` y estoy en mi sesión.
**Uso estimado:** ~4 h/semana. **PCs:** 2 personales + trabajo (ver riesgos).

---

## Arquitectura

```
┌────────── APK / rda (cliente) ────┐                          ┌──────── PC (x3) ─────────┐
│ xterm.js │ Logs │ Ajustes        │                          │ rda-agent                 │
│    └── core Go (gomobile) ───────┼══ SSH ═ QUIC ═ UDP ══════┼── core Go ──► SSH embebido│
└───────────────┬───────────────────┘   (hole punching)        └────────────┬──► pty → tmux│
                │ WebSocket (wss)                                           │ WebSocket (ping 5 min)
                └──────────► API Gateway WebSocket + Lambda + DynamoDB ◄────┘
                                     (señalización)
              STUN: públicos (gratis) · Relay: Fargate bajo demanda (fase 5e)
```

**Flujo de una conexión**

1. El agente del PC mantiene un WebSocket abierto con API Gateway ("soy `pc-casa`, disponible").
2. El cliente (APK o `rda ssh`) abre su WebSocket y manda una offer a `pc-casa`.
3. Ambos consultan STUN (UDP) para descubrir su `IP pública:puerto` (más UPnP, IPv6 y LAN).
4. Intercambian candidatos (offer/answer) vía la Lambda.
5. Hole punching → QUIC sobre el mismo socket UDP. Si falla → relay (fase 5e).
6. Sobre QUIC: SSH contra el servidor embebido del agente → pty → `tmux` → `claude`.

**Notas de diseño**

- API Gateway tiene tres tipos de API: REST, HTTP y **WebSocket**. Usamos la WebSocket (conexión
  persistente sobre TCP/TLS, la Lambda se invoca por mensaje). Corta tras 10 min sin tráfico y a
  las 2 h de vida → ping cada 5 min y reconexión automática. No soporta UDP, pero la señalización
  no lo necesita: el UDP va directo entre dispositivos y al STUN.
- SSH sigue siendo la capa de autenticación y terminal: el canal P2P solo mueve bytes. `sshd`
  nunca se expone a internet.
- Keepalive P2P cada ~25 s **solo mientras la APK está abierta**. Al cerrarla, el canal muere;
  la sesión sobrevive en `tmux` y reconectar toma ~1 s.
- Un único **core en Go** compartido por agente, CLI y APK (vía `gomobile bind` → `.aar`).

---

## Estructura del repo

```
core/        Go: señalización, STUN, natlab, punch (hole punching), tunnel (QUIC), sshserver/sshclient, mobile, logs
agent/       Go: rda-agent (corre en cada PC)
cli/         Go: rda (stun, natlab, punch, devices, connect, ssh, keygen, token, signal-local)
signaling/   Lambda (Go) + Terraform: API Gateway WebSocket, DynamoDB
relay/       contenedor Go del relay (fase 5e); su Terraform está en signaling/terraform/modules/relay
android/     Kotlin + Jetpack Compose: UI, terminal (xterm.js), logs; consume core.aar
docs/        operar.md, onboarding-pc.md, nat-traversal.md, experimentos.md, android.md
```

---

## Fases

Cada fase termina en algo probable por sí solo.

### Fase 0 — Base
- `go.mod` (Go ≥ 1.22), Makefile (`build`, `test`, `aar`, `apk`), `.gitignore`.
- **Hecho cuando:** `make build` compila `agent` y `cli`.

### Fase 1 — STUN
- `core/stun`: preguntar a `stun.l.google.com:19302` y reportar `IP:puerto` público.
- `cli stun` corre en PC y en Termux.
- **Hecho cuando:** ves tu IP/puerto público desde ambos lados.

### Fase 2 — Hole punching manual
- `cli punch --peer <ip:puerto>`: ambos disparan UDP simultáneo, intercambian "hola".
- Detectar tipo de NAT (mismo puerto hacia 2 servidores STUN distintos → no simétrico).
- **Hecho cuando:** llega el "hola" PC ⇄ celular por **wifi y por 4G**. Registrar resultado
  del NAT 4G en `docs/` (define cuánto se usará el relay).

### Fase 2b — Candidatos: IPv6 y UPnP
- Resultado de la fase 2: en 4G (CGNAT) el camino celular → PC se pierde: el CGNAT sale con otro
  puerto/IP y el router de la casa lo descarta. PC → celular sí funciona.
- Socket dual-stack; candidatos `stun` (IPv4), `upnp` (puerto reenviado por el router de la casa),
  `ipv6` (sin NAT) y `local`. Se dispara a todos los candidatos del otro lado y gana el primero
  que completa ida y vuelta (mini ICE). Aceptar direcciones "peer reflexive".
- Tras el disparo rápido, el keepalive sigue intentando (el "falló" deja de ser definitivo).
- **Hecho cuando:** PC (casa) ⇄ celular (4G) conectan por `upnp` o por `ipv6`. ✅ 2026-11-01 por
  `upnp` (~40 ms). La red móvil no tiene IPv6.

### Fase 3 — Señalización
- Terraform: API Gateway WebSocket (`$connect`, `$disconnect`, `register`, `connect`, `signal`),
  Lambda en Go (`provided.al2023`, arm64), DynamoDB on-demand (`device_id → connection_id`).
- Auth: token por dispositivo (hash en DynamoDB), validado en `$connect`.
- **Hecho cuando:** `cli connect pc-casa` arma el canal sin copiar direcciones a mano.

### Fase 4 — Terminal por el canal ✅ (probado desde el celular por 4G el 2026-11-02)
- Cambio de plan: en vez de `pion/webrtc` (que traería su propio ICE y tiraría el
  hole punching hecho a mano), **QUIC (`quic-go`) sobre el mismo socket del punching**.
  `punch.Session.PacketConn()` separa STUN / RDA1 / QUIC por la forma del paquete.
  QUIC da retransmisiones y streams; su dirección del peer es fija, así que un cambio de
  camino (NAT que reasigna puerto, wifi→4G) no lo afecta.
- **Servidor SSH embebido en el agente** (`core/sshserver`): no hace falta `sshd` ni abrir
  el puerto 22; solo se llega por el canal P2P. Solo llave pública
  (`~/.config/rda/authorized_keys`, se autoriza con `rda-agent -authorize '<llave>'`).
  Llave del PC en `~/.config/rda/host_ed25519`; el celular la recuerda (TOFU).
- La shell es `tmux new-session -A -s rda`: al cortarse la conexión, tmux sigue vivo. Desde el
  2026-11-29, en un servidor de tmux propio (`rda-tmux -L rda -f ~/.config/rda/tmux.conf …`),
  aparte del tmux del usuario.
- APK: xterm.js en un WebView + barra de teclas (Esc, Tab, Ctrl, flechas, ^B…).
  La llave SSH se genera en el celular (privada cifrada con el Keystore).
- CLI: `rda keygen` y `rda ssh <pc> [comando]` (probado en local: pty + tmux OK).
- **Hecho cuando:** desde la APK en 4G → terminal → tmux → Claude. **Primer hito usable.**
- Después (2026-11-10): una sesión de tmux por dispositivo cliente; `rda ssh` desde otro PC con
  identidad propia (`pc-casa-cli`, `macbook-cli`). Ver docs/operar.md.
- Arranque automático del agente: fase 5f.

### Fase 5 — Conectar en cualquier red (escalera de caminos)
> Motivo (2026-11-09): el router nuevo de la casa no tiene UPnP/NAT-PMP/PCP y desde 4G dejó de
> conectar. El 10/11 `rda natlab` midió el 4G como EIM; el 11/11 por la tarde el mismo 4G midió
> **simétrico** y no conectó en ningún orden, igual que la oficina (simétrico, puertos al azar).
> **El tipo de NAT no es una propiedad de la red: se mide en cada intento.** Teoría y mediciones
> en [docs/nat-traversal.md](docs/nat-traversal.md) y [docs/experimentos.md](docs/experimentos.md).

Regla: **P2P primero, relay solo de respaldo** (como WebRTC/TURN o Tailscale/DERP).

```
t = 0 s     offer/answer (cada lado manda también su tipo de NAT medido con STUN)
            ├─ Escalón 1: directo (LAN, IPv6, UPnP, puerto fijo, STUN) — PING cada 0,5 s
t = 3 s     ¿PONG? sí → conectado (lo normal: 0,1–1 s) · no → fracasa el escalón 1
            ├─ en paralelo: la Lambda pide arrancar el relay (Fargate tarda 30–60 s)
            ├─ Escalón 2: camino iterativo (solo si un lado es simétrico y el otro no)
            │    ronda 1: 256 sockets en el lado simétrico × ~1160 disparos del otro por IP (~1 s)
            │    rondas 2 y 3: puertos nuevos al azar
t = 8 s     ¿PONG? sí → conectado directo, el relay se apaga solo sin usarse · no → fracasa el 2
            ├─ Escalón 3: relay
t ≈ 35–65 s relay arriba → ambos lados se conectan a él
t = 90 s    nada → FRACASO TOTAL: la app muestra el motivo de cada escalón
```

| Escalón | Fracasa si | Por qué ese tiempo |
|---|---|---|
| 1. Directo | ningún PONG en 3 s (~6 rondas) | cuando funciona conecta en ~1 s; reintentar no cambia cómo descarta el NAT |
| 2. Iterativo | 2 rondas sin acierto (~5 s), o se salta | con ~98 % por ronda, dos fallos seguidos = falla una condición de fondo |
| 3. Relay | sin conexión a t = 90 s | margen para el arranque en frío de Fargate |

Los tiempos del diagrama son el diseño original. **Lo que hace el código hoy** (escalones 1 y 2),
según el tipo de NAT que cada lado mide y manda en la offer y la answer:

| Tipos de NAT | Qué se hace |
|---|---|
| Los dos independientes del destino (o un agente antiguo) | Intento normal de 5 s (`FirstAttempt`); si no conecta, reintento con sockets nuevos y orden invertido hasta 30 s |
| Uno simétrico | Punching normal **y** camino iterativo a la vez, desde el primer instante, hasta 30 s. Sin reintento invertido |
| Los dos simétricos | Solo el punching normal (sirve si un lado tiene puerto reenviado); si falla, el error dice que hace falta el relay |

- **Saltar el camino iterativo** si los dos lados son simétricos (probabilidad ~0): pasar al relay.
  No se recuerda nada por red: el 4G cambió de tipo el mismo día, así que se mide en cada intento.
- **Arranque especulativo del relay** apenas falla el escalón 1, o de inmediato si la offer/answer
  ya dicen "simétrico + al azar": Fargate cobra por segundo (mínimo 1 min), fracciones de centavo.
- **Sesión caída** (sin PONG 20 s): repetir la escalera desde el principio, con medición nueva.
- **Después:** estando en relay, seguir probando el directo en segundo plano y migrar sin cortar
  (QUIC no se entera del cambio de camino).

Piezas:
- [x] **5a. Puerto fijo** (`rda-agent -port` / `RDA_PORT`) para un reenvío manual en el router.
- [x] **5b. Experimento** `rda natlab` / Pruebas → "Experimento NAT" (core/natlab): mide mapeo por
  destino y asignación de puertos entre sockets. Resultados en docs/experimentos.md.
- [x] **5c. IPv6:** cerrado como *no disponible*: la operadora no entrega IPv6 (01/11 y 11/11) y el
  router nuevo tampoco (10/11). El código ya lo usa como candidato cuando existe. Reabrir solo si
  cambia el router o el APN del celular.
- [x] **5c'. Diagnóstico:** 4G → casa sin UPnP conecta directo (2026-11-10). La falla de la tarde
  anterior quedó sin explicar. Mejora pendiente: UPnP en paralelo (hoy retrasa la answer 2 s).
- [x] **Orden de los disparos** (2026-11-11): el agente espera 1 s para que el cliente dispare
  primero; si en 5 s no conecta, el cliente reintenta con sockets nuevos y el orden invertido.
  Cubre los NAT de Linux (zona Wi-Fi de Android) en cualquiera de los dos lados. Ver
  nat-traversal.md §9. El agente también cierra las sesiones sin noticias tras 4 min.
- [ ] **5d. Camino iterativo** (el barrido de puertos; antes "fuerza bruta"). **Implementado y
  probado en simulación el 2026-11-11; falta la prueba real** (necesita el agente nuevo en
  pc-casa). Teoría en nat-traversal.md §4.3. Diseño, con **S** = el lado simétrico y **E** = el
  que conserva su IP:puerto:
  - **Quién mide:** cada sesión pregunta a un segundo servidor STUN desde su socket
    (`punch.Session.NAT`, ~0,1 s) y manda `nat: eim | sym` en la offer y la answer. El rango de
    puertos y las IPs se miden solo si hay que iterar.
  - **Roles por tipo de NAT, no por quién llama** (`rendezvous.iterRole`): si el simétrico es el
    agente, el agente abre los sockets y el cliente barre.
  - **S: `Spray`.** Abre N = 256 sockets y dispara desde todos al candidato público de E. A 16 de
    ellos les pregunta por STUN, repartidos entre servidores, y con eso arma la lista de IPs
    públicas y el rango de puertos (mismo análisis que `natlab`). Lo manda a E en un mensaje de
    señalización nuevo, `kind: "sweep"`.
  - **E: `Sweep`.** Desde su único socket dispara a M puertos al azar de cada IP de S, con
    M = lo necesario para 99 % según `natlab.ProbesFor` (oficina: ~1160 por IP; bloque de 256:
    decenas). Hasta 3 rondas, tope de 4096 disparos por ronda, ~3200 paquetes/s.
  - **Orden (nat-traversal.md §9):** S dispara primero siempre; E empieza al recibir el `sweep`.
  - **Socket ganador:** el socket de S que recibe respuesta pasa a ser el de la sesión y los demás
    se cierran. QUIC no se entera: lee y escribe a través de la sesión (`punch.PacketConn`).
  - **Varias IPs públicas:** el `sweep` lleva la lista y E reparte los disparos entre todas.
  - **Convive con el punching normal:** el socket de la sesión sigue disparando a los candidatos;
    si E tiene un puerto reenviado (UPnP o fijo), gana ese camino y los sockets extra se cierran.
  - **Compatibilidad:** un agente antiguo no manda `nat` ni entiende `sweep`: se hace lo de antes.
  - **Tests:** `core/natsim` simula la casa (EIM, filtrado estricto), la oficina (simétrico, 2 IPs,
    puertos al azar) y el CGNAT por bloque. Cubren los dos sentidos de roles y los dos simétricos.
  - **Hecho cuando:** el Mac en el wifi de la oficina entra a pc-casa sin UPnP ni puerto fijo.
  - Pendiente menor: los 3 servidores STUN por defecto pueden no mostrar todas las IPs de un pool
    más grande; un PC con límite bajo de archivos abiertos abre menos de 256 sockets (se avisa en
    el log y sigue con los que haya).
- [x] **5e. Relay propio en Fargate bajo demanda** (hecho el 2026-12-25: `core/relay`, `relay/`,
  `signaling/lambda/relay.go`, `signaling/terraform/modules/relay`).
  - **Cuándo se usa:** el cliente lo pide por la señalización (`{"action":"relay","to":…,"session":…}`)
    cuando lo directo no conecta: a los ~8 s (5 s del primer intento + 3 s del reintento), o de
    inmediato si los dos lados son simétricos. Si después conecta directo, el relay no se usa.
  - **Arranque:** si no hay relay vivo, la Lambda lanza la tarea (`ecs:RunTask`, con un candado en
    DynamoDB para no lanzar dos) y responde "arrancando"; el cliente vuelve a preguntar cada 4 s,
    hasta 90 s. El relay se anuncia solo: le pregunta a STUN cómo lo ve internet y lo escribe en la
    tabla (`relay#endpoint`, con un latido cada 30 s). La Lambda no consulta ECS ni EC2.
  - **Credencial:** `HMAC(secreto, sesión|vencimiento)`, válida 10 min, entregada a los dos lados.
    Cambio respecto de lo planeado: sí hay un secreto compartido, pero solo entre la Lambda y el
    relay (lo genera Terraform); sin él, el relay no tendría cómo verificar. Los clientes no lo ven.
  - **Protocolo:** cada lado manda `RDA1 BIND <sesión> <a|b> <vencimiento> <mac>` desde el socket
    de su sesión; el relay empareja y reenvía todo tal cual (PING/PONG y QUIC). Para `core/punch`
    es una dirección más del peer. Dentro va SSH: el relay no puede leer nada.
  - **Infra:** tarea con IP pública propia (sin NLB ni NAT Gateway), 0,25 vCPU, VPC por defecto;
    se apaga tras 10 min sin sesiones. Cambio respecto de lo planeado: Fargate normal en x86 (no
    Spot ARM), para construir la imagen sin compilación cruzada; se puede cambiar después.
  - **Medido:** en frío 25 s en total; en caliente ~7 s; 1 MB de ida y vuelta idéntico bit a bit.
  - `rda ssh -relay <pc>` fuerza el relay (para probarlo).
  - **Pendiente:** TCP/443 para redes que bloquean UDP; verificar el costo real en la factura.
- [ ] **5f. Arranque automático del agente** (primero de todo: desbloquea actualizar y reiniciar
  el agente de un PC desde fuera). `launchd` (LaunchAgent de usuario) en el Mac y `systemd --user`
  en el ThinkPad; `Restart=always`; logs a `~/.config/rda/agent.log`. Lee `~/.config/rda/agent.env`.
  **Hecho cuando:** tras reiniciar el PC, aparece en línea sin tocar nada, y `rda ssh` entra.
- **Hecho cuando:** desde 4G conecta a la casa sin UPnP, y a un PC en una red cualquiera.

### Fase 6 — APK
> La APK se arma **desde ya** (no al final) como app de pruebas: cada fase le agrega un botón en la
> pestaña Pruebas y todo se depura en la pestaña Logs. Termux queda solo como alternativa.

- Kotlin + Jetpack Compose; `core` compilado con `gomobile bind` → `core.aar`.
- Pestañas: **Terminal · Logs · Ajustes** (+ **Pruebas** durante el desarrollo).
- Cliente SSH dentro del core (`golang.org/x/crypto/ssh`) → no depende de Termux.
- **Pestaña Terminal:** xterm.js en un WebView (se descartó el emulador de Termux) + barra de
  teclas; pestaña PCs con estado en línea/desconectado y botón conectar.
- **Pestaña Logs:**
  - Eventos del core vía callback: timestamp, nivel, etapa
    (`signaling` · `stun` · `ice` · `punch` · `relay` · `ssh`).
  - Filtros por etapa y nivel; buffer circular en memoria + archivo rotativo.
  - Panel de estado del enlace: directo/relay, RTT, bytes in/out, candidatos ICE.
  - Botón "Compartir logs" (exporta archivo por intent de Android).
- **Pestaña Ajustes / seguridad:**
  - URL de señalización (`wss://…execute-api…`) y nombre del dispositivo.
  - Token del dispositivo → cifrado con Android Keystore. Nunca embebido en la APK.
  - Par de llaves SSH **generado en el celular**; la privada no sale del dispositivo. Botón
    "copiar llave pública" para agregarla a `authorized_keys` de cada PC.
  - v1: carga manual (pegar). v2 (fase 7): emparejamiento por QR con `rda-agent pair`.
  - Opcional: huella/PIN al abrir la app.
- **Foreground service** (notificación "Conectado a pc-casa") mientras haya sesión: Android corta
  la red de la app a los ~8 s en segundo plano (visto en la fase 2b). Sin sesión, nada corre.
- **Distribución:** APK de release subida a Google Drive y descargada en el celular (sideload).
  - Keystore de release propio desde el día 1 (las actualizaciones exigen la misma firma).
    Fuera de git, con respaldo: perderlo obliga a desinstalar para actualizar.
  - `versionCode` autoincremental en el script de build.
  - La APK no contiene secretos: cualquiera con el link podría descargarla.
- **Hecho cuando:** instalo la APK, toco `pc-casa` y estoy en Claude.

### Fase 7 — Multi-PC y endurecimiento
- Registro de `pc-2`, `pc-trabajo`; rotación/revocación de tokens.
- Emparejamiento por QR: `rda-agent pair` muestra URL + código de un solo uso; la APK lo escanea,
  obtiene su token y envía su llave pública SSH al PC.
- Logs del agente en `journalctl`; opcional: enviar últimos logs del PC a la APK para debug.

### Fase 8 — Producto: inscripción simple, panel, ayuda remota y app de escritorio
> Motivo (2026-11-29): sumar un PC hoy son ~12 pasos con tres traspasos manuales (token, llaves,
> compilar). Para un producto: **un comando y un clic**, sin depender del celular. Análisis de
> negocio en Notion ("Producto: cómo escalarlo").

> **Estado (2026-12-25):** hechos y probados en local 8a, 8c, 8d (parte 1) y 8f (1 y 3, con la ventana
> en el navegador en vez de Wails): `core/account`, `core/device`, `core/agentd`, `desktop/`, `web/app/`,
> comandos `rda login/approve/account/revoke/logout/serve-local`. Contrato en `docs/api-cuentas.md`, uso
> en `docs/operar.md` §10. Desplegado en AWS (app.netspider.aetern.dev). La APK ya se inscribe en una
> cuenta (código + navegador, o QR rotativo del panel) y tiene el diseño nuevo. **Falta:** acceso de
> producción de SES, empaquetar la app de escritorio (Wails), abrir la app directo desde el QR
> (App Links; hoy pasa por una página con un botón) y 8e.

**8a. Inscripción sin copiar nada** (decidido el 2026-12-25; animación en `docs/animaciones/inscripcion.html`):
- **Ningún secreto viaja.** Cada equipo crea su par de llaves y la privada no sale de él. Desaparece el
  token: el equipo entra a la señalización firmando un reto, y la tabla guarda su llave pública.
- **Camino por defecto: iniciar sesión en el equipo nuevo.** La app abre el navegador ahí mismo, se
  entra con Google o GitHub y se aprieta "Agregar este equipo". Un clic, sin código.
- **Alternativa: código corto** (flujo de dispositivos, RFC 8628, como `gh auth login`), para cuando no
  se puede o no se quiere iniciar sesión en ese equipo: servidores sin pantalla y equipos de otra
  persona (sesión de ayuda). El equipo muestra un código de un solo uso (vence en 10 min) y se
  aprueba desde cualquier lugar con sesión: panel web, celular u otro PC (`rda approve K7M-42Q`).
  Contra el engaño: la página de aprobación muestra el nombre del equipo y el código, y el dueño
  comprueba que sea el de la pantalla del equipo nuevo (sin emojis: decisión del 2026-12-25).
- Se aprueba una vez por equipo, no por conexión. En el mismo paso el equipo recibe su certificado y
  la llave pública de la cuenta (8d), así que no hay `authorized_keys` ni `known_hosts` a mano.

**8b. Binarios publicados + `install.sh`** (GitHub Releases con goreleaser): sin Go, git ni make.
En Windows, un script que además configure WSL con el modo mirrored (después, agente nativo).

**8c. Panel web y cuentas:** todo cuelga de una cuenta. Inicio de sesión con correo y contraseña,
verificación del correo y recuperación de contraseña por correo (SES de aetern.dev), como en exwood
(decidido el 2026-12-25; Google o GitHub quedan para después).
El panel solo administra (PCs, en línea, accesos, revocar, historial); las terminales siguen
P2P y el panel nunca ve su contenido. S3 + CloudFront + API Gateway + Lambda + la DynamoDB de hoy.

**8d. Accesos con certificados SSH** en vez de `authorized_keys` en cada PC: la cuenta firma la
llave de cada cliente autorizado y los PCs confían solo en la llave de la cuenta.
- Primero, llave de firma en el servidor (AWS KMS: no sale del servicio). Simple, pero quien
  controle el panel podría dar accesos.
- Después, un "candado de dueño" opcional: los accesos los firma un aparato del dueño y ni el
  panel puede darlos (como el *tailnet lock* de Tailscale).

**8e. Dos modos de uso:**

| | Mis equipos | Sesión de ayuda (soporte o diseño en conjunto) |
|---|---|---|
| Dueño del PC | yo | otra persona |
| Acceso | permanente entre mis PCs | atendido: solo mientras el dueño tenga el agente encendido |
| Lo inicia | yo | el otro: abre la app y comparte un código o enlace |
| El dueño | — | ve la sesión en vivo, la corta cuando quiere (apaga el agente) y revoca el acceso cuando decida |

Sin vencimiento automático: el dueño ya controla cuándo hay acceso (encender o apagar su agente)
y hasta cuándo (revocar), así que un acceso que caduca solo no agrega valor (decisión del 2026-11-29).
Variantes de la sesión de ayuda: **control** (yo escribo, él mira), **en conjunto** (los dos
escriben en el mismo tmux) y **solo mirar** (`tmux attach -r`). Ejemplo: ayudar a alguien no técnico a configurar su PC.

**8f. Arranque sin terminal**, por escalones:
1. El agente lee solo `~/.config/rda/agent.env` → basta `./rda-agent` (sin `set -a; . …`).
2. `rda up` / `rda down` / `rda status`: en segundo plano; estado y quién está conectado.
3. **App de escritorio** (Wails: Go + interfaz HTML; el agente vive dentro de la app): interruptor
   "Acceso remoto", estado y quién está conectado, "Ver sesión" (xterm.js, como la APK) y
   "Agregar este PC". Linux, macOS y Windows (al principio, el agente dentro de WSL). Sin aviso de
   "X quiere entrar: Permitir / Rechazar" por ahora: el interruptor ya es el consentimiento.
4. Más adelante: ícono en la barra de menú (como Tailscale). Por ahora no.

**8g. Reenvío de puertos** (decidido el 2026-12-25): hoy el túnel solo entrega una terminal. Con
reenvío de puertos por SSH (el `-L` de ssh; canales `direct-tcpip` en `core/sshserver`), un comando
como `forward legion 3000` deja abrir en el navegador local un servicio que corre en el otro equipo
(un dashboard, una API, un servidor de desarrollo). Cubre la mayor parte de lo que da una VPN sin
crear una interfaz de red. El agente debe limitar a qué destinos se puede reenviar (por defecto,
solo `localhost` del propio equipo). Una interfaz de red completa (tipo WireGuard) queda fuera por ahora.

**8h. Landing y lista de espera:** `web/landing/` (Next.js estático), destino `netspider.aetern.dev`.
Nombre de trabajo del producto: NetSpider.

**Descartado:** servidor MCP. El agente de código ya entra a la máquina por la terminal y trabaja
ahí; una capa MCP encima no agrega nada.

**Orden propuesto:** landing (8h) → relay (5e) → 8f.1 → `rda approve` (8a sin web) → 8b → 8g →
8f.2–3 → 8c → 8d → 8e (cuentas distintas).

**Orden:** 0 → 1 → APK mínima → 2 → 2b → 3 → 4 (hechas). Ahora, fase 5 en este orden:
**5f (arranque automático) → 5d (camino iterativo; código hecho el 11/11, falta la prueba real) → validar en uso real → 5e (relay)**, y después 7.
El relay va al final a propósito: primero conocer el producto con los caminos directos.

---

## Decisiones

| Tema | Decisión | Por qué |
|---|---|---|
| P2P | Hole punching propio + QUIC (`quic-go`) sobre el mismo socket (antes: `pion/webrtc`) | WebRTC traería su propio ICE y tiraría el punching hecho a mano; QUIC da retransmisión y streams, y no se entera de cambios de camino |
| NAT | Medir en cada intento (`rda stun` / tipo de NAT en la offer), nunca asumir por red | el 4G cambió de EIM a simétrico el mismo día (experimentos.md 2026-11-11) |
| Señalización | API Gateway WebSocket + Lambda + DynamoDB | push al PC sin polling, costo ~0 |
| Relay | Relay propio en Fargate bajo demanda (antes: `pion/turn` en EC2) | sin servidor que mantener, se enciende solo si fallan los caminos directos; ver fase 5 |
| APK | Kotlin nativo (no React Native) | el core Go sale como `.aar`, que se consume desde Kotlin; RN agregaría una capa (módulo nativo Kotlin igual) + Expo/EAS/nvm. Toolchain ya instalada (Android Studio, SDK 36, NDK 27) |
| Terminal | SSH sobre el canal | auth con llaves + PTY completo gratis; sshd nunca público |

---

## Costo estimado (USD/mes)

Supuestos: ~17 h/mes de uso, 3 PCs conectados 24/7 a la señalización, tráfico de terminal (MB/h).

| Pieza | Cálculo | USD/mes |
|---|---|---|
| API Gateway WebSocket | 3 × 43.800 min-conexión ($0,25/M) + pings ($1/M msgs) | ~0,06 |
| Lambda + DynamoDB | cientos de invocaciones / lecturas | ~0,00 |
| STUN | Google | 0 |
| Relay Fargate bajo demanda | solo minutos de uso + IPv4 pública mientras corre (por verificar) | ~0,00–0,50 |
| Transferencia | muy por debajo de 100 GB/mes gratis | 0 |
| **Total** | | **~1** |

Relay siempre encendido: ~7 (EC2) a ~11 (Fargate) USD/mes, incluida la IPv4 pública (~3,65). Play Store (opcional): 25 USD una vez.

---

## Riesgos y pendientes

- **PC del trabajo:** un agente que acepta conexiones vía hole punching puede violar la política
  de seguridad de la empresa. Conversado con el CTO (2026-11-11): de acuerdo con usarlo para
  viajes y para trabajar desde el celular. El camino iterativo se parece a un escaneo de puertos
  (miles de paquetes UDP a puertos al azar): tenerlo presente en redes ajenas.
- **NAT simétrico en 4G:** ocurre. La misma operadora midió EIM en la mañana y simétrico en la
  tarde del 2026-11-11 (y la oficina es simétrico con puertos al azar). Sin UPnP ni puerto fijo
  en el PC, el punching normal no conecta: por eso 5d y 5e. Medir con `rda stun` antes de probar.
- **Sin acceso remoto al agente:** si el agente de un PC se cae o hay que actualizarlo, no se
  puede hacer desde fuera. Lo resuelve 5f.
- **Batería / Android:** el sistema mata conexiones en segundo plano; diseñado para reconectar
  rápido en vez de mantener vivo.
- **Seguridad de la señalización:** tokens por dispositivo; la Lambda solo empareja dispositivos
  del mismo dueño. SSH con llave, sin contraseña.
