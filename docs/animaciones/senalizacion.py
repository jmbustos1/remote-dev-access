#!/usr/bin/env python3
"""Animación: cómo se conectan dos equipos (señalización, camino directo y relay).

Genera docs/animaciones/senalizacion.html con el motor de codeviz (escena tipo "diagrama").

    python3 docs/animaciones/senalizacion.py            # usa ../codeviz o $CODEVIZ
    xdg-open docs/animaciones/senalizacion.html

El código de cada cuadro es un fragmento resumido del archivo que indica su título. Las IPs
son de documentación (RFC 5737) y los tiempos son los medidos el 2026-12-25 (docs/experimentos.md).
"""
import copy
import os
import sys

AQUI = os.path.dirname(os.path.abspath(__file__))
CODEVIZ = os.environ.get("CODEVIZ") or os.path.join(AQUI, "..", "..", "..", "codeviz")
sys.path.insert(0, CODEVIZ)
from codeviz.render import html  # noqa: E402

CLI_PUB, PC_PUB, RELAY = "198.51.100.9:35331", "203.0.113.7:41976", "192.0.2.50:47800"

# ── El mapa: posiciones fijas ────────────────────────────────────────────────
NODOS = [
    {"id": "stun", "etq": "STUN", "sub": "público (Google)", "x": 100, "y": 64, "w": 140},
    {"id": "apigw", "etq": "API Gateway", "sub": "WebSocket", "x": 318, "y": 72, "tipo": "aws"},
    {"id": "lambda", "etq": "Lambda", "sub": "señalización", "x": 486, "y": 72, "tipo": "aws"},
    {"id": "ddb", "etq": "DynamoDB", "sub": "1 tabla", "x": 706, "y": 72, "tipo": "aws", "w": 118},
    {"id": "relay", "etq": "Fargate", "sub": "rda-relay :47800", "x": 540, "y": 186, "tipo": "aws", "w": 144, "estado": "apagado"},
    {"id": "ecr", "etq": "ECR", "sub": "imagen", "x": 720, "y": 186, "tipo": "aws", "w": 90},
    {"id": "cli", "etq": "Cliente", "sub": "celular / rda ssh", "x": 86, "y": 392, "w": 148},
    {"id": "natA", "etq": "NAT", "x": 226, "y": 392, "tipo": "nat"},
    {"id": "natB", "etq": "NAT", "x": 600, "y": 392, "tipo": "nat"},
    {"id": "pc", "etq": "PC", "sub": "rda-agent", "x": 740, "y": 392, "w": 124},
]
GRUPOS = [{"x": 238, "y": 14, "w": 572, "h": 230, "etq": "AWS · us-east-1"}]

cuadros = []
estado = {"nodos": {}, "enlaces": [], "tabla": []}   # lo que persiste entre cuadros


def cuadro(texto, archivo, codigo, linea, paquetes=(), nodos=None, enlaces=None, tabla=None,
           t=None, detalle=None, ms=4200, activos=()):
    """Agrega un cuadro. nodos/enlaces/tabla modifican el estado y quedan para los siguientes;
    activos resalta nodos solo en este cuadro."""
    if nodos:
        estado["nodos"].update(nodos)
    if enlaces is not None:
        estado["enlaces"] = enlaces
    if tabla is not None:
        estado["tabla"] = tabla
    ns = copy.deepcopy(NODOS)
    for n in ns:
        if n["id"] in estado["nodos"]:
            n["estado"] = estado["nodos"][n["id"]]
        if n["id"] in activos:
            n["estado"] = "activo"
    widgets = [{"tipo": "diagrama", "nombre": "red", "ancho": 824, "alto": 486, "nodos": ns, "grupos": GRUPOS,
                "enlaces": copy.deepcopy(estado["enlaces"]), "paquetes": list(paquetes)}]
    if t is not None:
        widgets.append({"tipo": "valor", "nombre": "t", "valor": t, "cambio": True})
    if estado["tabla"]:
        widgets.append({"tipo": "dict", "nombre": "DynamoDB", "filas": copy.deepcopy(estado["tabla"]),
                        "cambios": [f[0] for f in (tabla or []) if f not in getattr(cuadro, "previa", [])]})
    cuadro.previa = copy.deepcopy(estado["tabla"])
    cuadros.append({"linea": linea, "texto": texto, "ms": ms, "detalle": detalle, "anotaciones": {},
                    "archivo": archivo, "codigo": codigo.strip("\n").split("\n"), "widgets": widgets})


def pk(tipo, etq, *ruta, pierde=None, espera=0, dy=None):
    p = {"tipo": tipo, "etq": etq, "ruta": list(ruta), "espera": espera}
    if pierde:
        p["pierde"] = pierde
    if dy is not None:
        p["dy"] = dy
    return p


WS_PC = {"de": "pc", "via": ["natB"], "a": "apigw", "tipo": "ws"}
WS_CLI = {"de": "cli", "via": ["natA"], "a": "apigw", "tipo": "ws"}
FILA_PC = ["dev#pc-casa", "token_hash=9f2c…  conn=Xk3a"]
FILA_CLI = ["dev#celular", "token_hash=4be1…  conn=Qz8p"]

# ═════════════════════ 1. El mapa ════════════════════════════════════════════
cuadro("El mapa. Dos equipos, cada uno detrás de su NAT, quieren hablar directo. En AWS hay tres "
       "piezas que solo los PRESENTAN: API Gateway (mantiene los WebSocket), una Lambda (la lógica) y "
       "una tabla de DynamoDB (quién existe y quién está conectado). El relay en Fargate está APAGADO: "
       "solo se enciende si lo directo falla.",
       "signaling/terraform/main.tf", '''
module "dynamodb" { ... }   # tabla: dispositivos y conexiones
module "lambda"   { ... }   # toda la lógica, en una función
module "apigw"    { ... }   # WebSocket: $connect, $disconnect, mensajes
module "relay"    { ... }   # ECR + ECS/Fargate, bajo demanda
module "budget"   { ... }   # alerta de costo
''', None, ms=6500)

# ═════════════════════ 2. Los dos se conectan a la señalización ══════════════
cuadro("El agente del PC abre un WebSocket hacia API Gateway (sale HACIA AFUERA: su NAT lo permite). "
       "En los headers manda su nombre y su token.",
       "core/signaling/client.go", '''
func (c *Client) session() error {
    h := http.Header{}
    h.Set("X-RDA-Device", c.cfg.Device)       // "pc-casa"
    h.Set("Authorization", "Bearer "+c.cfg.Token)
    conn, _, err := websocket.Dial(ctx, c.cfg.URL,
        &websocket.DialOptions{HTTPHeader: h})
    ...
}
''', 5, [pk("senal", "$connect + token", "pc", "natB", "apigw")], activos=["pc", "apigw"])

cuadro("API Gateway invoca la Lambda con la ruta $connect. La Lambda lee el dispositivo en DynamoDB, "
       "compara el SHA-256 del token (la tabla nunca guarda el token) y anota el id de la conexión.",
       "core/signaling/hub.go", '''
func (h *Hub) Connect(ctx, connID, device, token string) error {
    d, err := h.Store.Device(ctx, device)   // GetItem dev#pc-casa
    if err != nil { return ErrUnauthorized }
    got := HashToken(token)                 // sha256
    if subtle.ConstantTimeCompare(
        []byte(got), []byte(d.TokenHash)) != 1 {
        return ErrUnauthorized
    }
    return h.Store.SetConnection(ctx, device, connID)
}
''', 9, [pk("aws", "$connect", "apigw", "lambda"), pk("aws", "GetItem / UpdateItem", "lambda", "ddb", espera=500)],
       enlaces=[WS_PC], tabla=[FILA_PC], activos=["lambda", "ddb"])

cuadro("El cliente (el celular, u otro PC con `rda ssh`) hace lo mismo. Ahora los dos tienen un "
       "WebSocket abierto: por ahí AWS puede AVISARLES algo sin que pregunten. Eso es toda la señalización: "
       "un canal para pasar mensajes chicos.",
       "signaling/lambda/main.go", '''
switch rc.RouteKey {
case "$connect":
    device := header(req.Headers, "X-RDA-Device")
    token := strings.TrimPrefix(header(...), "Bearer ")
    if err := hub.Connect(ctx, rc.ConnectionID,
        device, token); err != nil {
        return Response{StatusCode: 401}, nil
    }
case "$disconnect":
    hub.Disconnect(ctx, rc.ConnectionID)
default:
    hub.Message(ctx, rc.ConnectionID, []byte(req.Body))
}
''', 5, [pk("senal", "$connect + token", "cli", "natA", "apigw")],
       enlaces=[WS_PC, WS_CLI], tabla=[FILA_PC, FILA_CLI], activos=["cli"])

# ═════════════════════ 3. Offer / answer ═════════════════════════════════════
cuadro("Quieres conectarte. El cliente abre un socket UDP y le pregunta a un servidor STUN: "
       "\"¿con qué IP:puerto me ves?\". Esa es su dirección pública (la que le puso su NAT). "
       "Junto con su IP local, son sus CANDIDATOS.",
       "core/punch/session.go", '''
func Open(ctx context.Context, cfg Config) (*Session, error) {
    conn, fixed, err := listen(cfg, cfg.Port)   // socket UDP
    ...
    pub4, err := s.discover(ctx, "ip4")         // STUN
    s.addCand(Candidate{CandSTUN, pub4})
    s.detectNAT(ctx, pub4)   // 2º servidor: ¿NAT simétrico?
    ...
    s.addCand(Candidate{CandLocal, s.local})
    return s, nil
}
''', 4, [pk("stun", "¿cómo me ves?", "cli", "natA", "stun"),
         pk("stun", CLI_PUB, "stun", "natA", "cli", espera=900)],
       t="0,0 s", detalle="candidatos del cliente: " + CLI_PUB + " · 10.0.0.5:50463", activos=["stun"])

cuadro("OFFER. El cliente manda sus candidatos por su WebSocket. La Lambda busca en DynamoDB la "
       "conexión del PC y le reenvía el mensaje por la API de conexiones de API Gateway. "
       "La Lambda no interpreta el contenido: solo lo pasa.",
       "core/signaling/hub.go", '''
case "signal":
    target, err := h.Store.ConnectionOf(ctx, in.To)
    if err != nil {
        return h.reply(ctx, connID, Outbound{
            Type: "error", Error: in.To + " no está conectado"})
    }
    msg, _ := json.Marshal(Outbound{
        Type: "signal", From: from, Data: in.Data})
    err = h.Poster.Post(ctx, target, msg)   // PostToConnection
''', 8, [pk("senal", "offer", "cli", "natA", "apigw", "lambda"),
         pk("aws", "¿conn de pc-casa?", "lambda", "ddb", espera=1000),
         pk("senal", "offer", "lambda", "apigw", "natB", "pc", espera=1700)],
       t="0,1 s", detalle='{"kind":"offer","session":"1dbd…","candidates":"' + CLI_PUB + ' 10.0.0.5:50463","nat":"eim"}',
       activos=["lambda"], ms=5200)

cuadro("ANSWER. El agente abre SU socket, le pregunta a STUN, y responde con sus candidatos por el "
       "mismo camino. (Busca UPnP 2 s antes de responder: por eso la answer tarda ~2,4 s.) "
       "Ahora cada lado conoce las direcciones del otro.",
       "core/rendezvous/rendezvous.go", '''
func (l *Listener) handle(in signaling.Incoming) {
    ...                       // json → message{Kind:"offer"}
    s, err := punch.Open(ctx, punch.Config{...})
    l.sessions[in.From] = s
    l.client.Signal(in.From, message{
        Kind: "answer", Session: m.Session,
        Candidates: s.CandidatesString(), NAT: s.NAT()})
    wait := ListenerFirstShot          // 1 s
    s.ConnectAfter(m.Candidates, wait)
    go l.cfg.OnSession(in.From, s)     // QUIC + SSH esperan
}
''', 4, [pk("stun", "¿cómo me ves?", "pc", "natB", "stun"),
         pk("senal", "answer", "pc", "natB", "apigw", "lambda", "apigw", "natA", "cli", espera=1100)],
       t="2,4 s", detalle="candidatos del PC: " + PC_PUB + " · 192.168.1.20:41976", activos=["pc"], ms=5200)

# ═════════════════════ 4. Punching ═══════════════════════════════════════════
cuadro("HOLE PUNCHING. El cliente dispara un PING a los candidatos del PC apenas recibe la answer; el "
       "agente espera 1 s para que el cliente dispare primero (así el NAT del cliente anota la "
       "conversación antes de que llegue nada). Cada PING que SALE abre un agujero en su propio NAT.",
       "core/punch/session.go", '''
// ConnectAfter: el primer PING sale tras "wait", o antes si
// llega un paquete del otro lado.
func (s *Session) ConnectAfter(candidates string,
    wait time.Duration) error {
    remote, err := ParseCandidates(candidates)
    ...
    s.remote, s.punching, s.holding = remote, true, wait > 0
    go s.punchLoop(wait)   // "RDA1 PING <id> <seq>" c/ 0,5 s
    return nil
}
''', 8, [pk("ping", "RDA1 PING", "cli", "natA", "natB", pierde="natB"),
         pk("ping", "RDA1 PING", "pc", "natB", "natA", pierde="natA", espera=1100, dy=26)],
       t="2,5 s", detalle="A partir de aquí hay dos finales posibles: A (conecta directo) o B (no conecta → relay).",
       activos=["natA", "natB"], ms=5200)

# ═════════════════════ CASO A: directo ═══════════════════════════════════════
cuadro("CASO A · conecta directo. Un PING del cliente cruza por el agujero que abrió el PING del PC. "
       "El PC responde PONG a la dirección de donde le llegó, y el PONG cruza por el agujero del cliente. "
       "Ida y vuelta confirmada: es lo normal y tarda menos de 1 s.",
       "core/punch/session.go", '''
func (s *Session) handle(body string, from netip.AddrPort, ...) {
    kind, sender, arg := parts[0], parts[1], parts[2]
    s.seen[from] = true              // habló RDA1: se le acepta QUIC
    switch kind {
    case "PING":
        s.write(from, "PONG "+s.id+" "+arg)
    case "PONG":
        s.connected = true
        s.peer = from                // el camino confirmado
        log.Info("✓ conectado directo", "peer", from, "rtt", rtt)
        s.emit(Event{Kind: EvConnected, Addr: from, RTT: rtt})
    }
}
''', 8, [pk("ping", "PING", "cli", "natA", "natB", "pc"), pk("ping", "PONG", "pc", "natB", "natA", "cli", espera=1000, dy=26)],
       nodos={"cli": "ok", "pc": "ok"}, enlaces=[WS_PC, WS_CLI, {"de": "cli", "a": "pc", "tipo": "directo", "etq": "directo · RTT 38 ms"}],
       t="2,9 s", detalle="✓ conectado directo con " + PC_PUB)

cuadro("CASO A · por ese mismo par de sockets va QUIC (TLS 1.3) y, dentro, SSH hasta el tmux del PC. "
       "AWS ya no participa: ni la Lambda ni DynamoDB ven un solo byte de la sesión, y el relay nunca "
       "se encendió. Costo de esta conexión: unos pocos mensajes de WebSocket.",
       "core/tunnel/tunnel.go", '''
// El canal confiable usa el MISMO socket del punching.
func Dial(ctx context.Context, s *punch.Session) (*Conn, error) {
    tr := &quic.Transport{Conn: s.PacketConn()}
    c, err := tr.Dial(ctx, punch.PeerAddr, &tls.Config{
        NextProtos: []string{"rda/1"}, ...}, quicConfig)
    ...
}
// cliente: st := conn.OpenStream()  → sshclient.Open(st, ...)
// agente:  tunnel.Serve(ctx, s, ssh.Handle) → pty → tmux
''', 3, [pk("quic", "QUIC { SSH { teclas } }", "cli", "natA", "natB", "pc"),
         pk("quic", "QUIC { SSH { pantalla } }", "pc", "natB", "natA", "cli", espera=1100, dy=26)],
       t="3,3 s", detalle="FIN DEL CASO A. Lo que sigue es el otro final: cuando lo directo no conecta.", ms=6000)

# ═════════════════════ CASO B: no conecta ════════════════════════════════════
cuadro("CASO B · volvemos al punching, en una red difícil (por ejemplo, los dos con NAT simétrico: "
       "cada NAT le pone un puerto NUEVO a cada destino, así que nadie le acierta al agujero del otro). "
       "Los PING mueren en el NAT contrario. El cliente espera 5 s.",
       "core/rendezvous/rendezvous.go", '''
var (
    FirstAttempt    = 5 * time.Second   // intento normal
    ListenerFirstShot = time.Second
    DialerHold      = time.Second
    RelayAfterRetry = 3 * time.Second   // del reintento al relay
    RelayPoll       = 4 * time.Second   // re-preguntar si arranca
    RelayStart      = 90 * time.Second  // espera máxima
)
''', 1, [pk("ping", "PING", "cli", "natA", "natB", pierde="natB"),
         pk("ping", "PING", "pc", "natB", "natA", pierde="natA", espera=500, dy=26),
         pk("ping", "PING", "cli", "natA", "natB", pierde="natB", espera=1300)],
       nodos={"cli": "", "pc": "", "natA": "mal", "natB": "mal"},
       enlaces=[WS_PC, WS_CLI, {"de": "cli", "a": "pc", "tipo": "roto"}], t="2,5 s → 7,4 s",
       detalle="ningún PONG en 5 s")

cuadro("CASO B · reintento. El cliente cierra esos sockets y manda una offer nueva pidiendo el orden "
       "inverso: ahora dispara primero el agente. Cubre los NAT de Linux (la zona Wi-Fi de un celular), "
       "que se \"envenenan\" según quién escribe primero. En esta red tampoco alcanza.",
       "core/rendezvous/rendezvous.go", '''
func (d *Dialer) Connect(ctx, pc string, ...) (*punch.Session, error) {
    // Intento 1: el cliente dispara primero.
    s, err := d.attempt(ctx, pc, OrderDialerFirst,
        FirstAttempt, -1, onEvent)
    if err == nil || !errors.Is(err, errNoPunch) {
        return s, err
    }
    // Intento 2: sockets nuevos y el orden invertido.
    // Si en unos segundos tampoco conecta, se pide el relay.
    return d.attempt(ctx, pc, OrderListenerFirst,
        ConnectTimeout, RelayAfterRetry, onEvent)
}
''', 10, [pk("senal", 'offer {order:"listener-first"}', "cli", "natA", "apigw", "lambda", "apigw", "natB", "pc"),
          pk("ping", "PING", "pc", "natB", "natA", pierde="natA", espera=1900, dy=26),
          pk("ping", "PING", "cli", "natA", "natB", pierde="natB", espera=2500)],
       t="7,4 s → 13,9 s", detalle="segunda offer a los 7,4 s; answer a los 9,8 s; 3 s más sin PONG", ms=5600)

cuadro("CASO B · el cliente pide el RELAY por su WebSocket: \"quiero relay para la sesión X con pc-casa\". "
       "Es un mensaje más de la señalización, no una conexión nueva.",
       "core/rendezvous/rendezvous.go", '''
for {
    select {
    case <-connected:          // conectó directo: no hace falta
        return s, nil
    case <-ask:                // pasó relayAfter sin conectar
        ask = nil
        d.client.Relay(pc, id)
        // → {"action":"relay","to":"pc-casa","session":"019d…"}
    case info := <-relays:     // respuesta de la Lambda
        ...
    }
}
''', 6, [pk("relay", '{"action":"relay"}', "cli", "natA", "apigw", "lambda")],
       nodos={"natA": "", "natB": ""}, t="13,9 s", activos=["lambda"])

cuadro("La Lambda mira en DynamoDB si hay un relay vivo: la fila relay#endpoint con un latido de menos "
       "de 75 s. No hay. Entonces toma un candado (para no lanzar dos tareas si llegan dos pedidos juntos) "
       "y llama a ECS RunTask.",
       "signaling/lambda/relay.go", '''
func (r *fargateRelay) Endpoint(ctx) (string, error) {
    out, _ := r.db.GetItem(ctx, ...)        // relay#endpoint
    if addr != "" && now-seen < 75 {
        return addr, nil                    // hay relay vivo
    }
    _, err := r.db.PutItem(ctx, &dynamodb.PutItemInput{
        Item: {"pk": "relay#launch", "until": now+120},
        ConditionExpression:
            "attribute_not_exists(pk) OR #u < :now"})
    if errors.As(err, &busy) { return "", nil }  // ya la lanzaron
    r.ecs.RunTask(ctx, &ecs.RunTaskInput{
        LaunchType: "FARGATE", AssignPublicIp: "ENABLED", ...})
    return "", nil                          // "" = arrancando
}
''', 12, [pk("aws", "GetItem relay#endpoint", "lambda", "ddb", dy=-38),
          pk("aws", "PutItem relay#launch", "lambda", "ddb", espera=800, dy=46),
          pk("relay", "RunTask", "lambda", "relay", espera=1600)],
       tabla=[FILA_PC, FILA_CLI, ["relay#launch", "until=+120 s  (candado)"]], t="14,0 s",
       activos=["lambda", "ddb"], ms=5600)

cuadro("La Lambda le responde al cliente \"arrancando\" y termina (una Lambda no puede quedarse esperando). "
       "Fargate baja la imagen del contenedor desde ECR y lo inicia: unos 15 s. Mientras, el cliente vuelve "
       "a preguntar cada 4 s, y espera hasta 90 s.",
       "core/signaling/hub.go", '''
func (h *Hub) relay(ctx, connID string, in inbound) error {
    info := RelayInfo{Session: in.Session}
    ...
    addr, err := h.Relay.Endpoint(ctx)
    if addr == "" {
        info.Pending = true        // arrancando: volver a pedir
        return answer()            // solo a quien preguntó
    }
    ...
}
''', 5, [pk("relay", '{"pending":true}', "lambda", "apigw", "natA", "cli"),
         pk("aws", "pull imagen", "ecr", "relay", espera=900)],
       nodos={"relay": "activo"}, t="14 s → 30 s", detalle="el relay está arrancando: espero (hasta 1m30s)", ms=5200)

cuadro("El relay arranca y SE ANUNCIA SOLO: le pregunta a STUN con qué IP pública lo ve internet, y lo "
       "escribe en la tabla, con un latido cada 30 s. Por eso la Lambda nunca tiene que consultarle a ECS "
       "ni a EC2 dónde quedó la tarea.",
       "relay/main.go", '''
conn, _ := net.ListenUDP("udp4", laddr)        // :47800
mapped, _, _ := stun.Query(conn, srv, ...)     // ¿cómo me ven?
addr := mapped.String()                        // 192.0.2.50:47800

announce := func() {
    db.PutItem(ctx, &dynamodb.PutItemInput{Item: {
        "pk":   "relay#endpoint",
        "addr": addr,
        "seen": time.Now().Unix(),             // latido
    }})
}
go srv.Serve(conn)
announce()            // y de nuevo cada 30 s
''', 12, [pk("stun", "¿cómo me ves?", "relay", "stun"),
          pk("aws", "PutItem relay#endpoint", "relay", "ddb", espera=1100, dy=-38)],
       nodos={"relay": "ok"},
       tabla=[FILA_PC, FILA_CLI, ["relay#launch", "until=+120 s  (candado)"], ["relay#endpoint", "addr=" + RELAY + "  seen=ahora"]],
       t="≈ 29 s", activos=["ddb"])

cuadro("El cliente vuelve a preguntar. Ahora la Lambda encuentra el relay vivo y FIRMA una credencial para "
       "esa sesión: HMAC(secreto, sesión|vencimiento). El secreto solo lo conocen la Lambda y el relay. "
       "La respuesta va a LOS DOS lados.",
       "core/signaling/hub.go", '''
info.Addr = addr                                   // 192.0.2.50:47800
info.Exp = time.Now().Add(RelayTTL).Unix()         // +10 min
info.MAC = relay.Token(h.RelaySecret, in.Session, info.Exp)
raw, _ := json.Marshal(info)
// Primero al otro lado; después a quien preguntó.
h.Poster.Post(ctx, target, Outbound{Type: "relay", Data: raw})
return h.reply(ctx, connID, Outbound{Type: "relay", Data: raw})

// core/relay: func Token(secret, session, exp) string {
//     h := hmac.New(sha256.New, secret)
//     fmt.Fprintf(h, "%s|%d", session, exp)
//     return hex(h.Sum(nil)[:16]) }
''', 2, [pk("relay", '{"action":"relay"}', "cli", "natA", "apigw", "lambda"),
         pk("relay", "{addr, exp, mac}", "lambda", "apigw", "natB", "pc", espera=1400, dy=26),
         pk("relay", "{addr, exp, mac}", "lambda", "apigw", "natA", "cli", espera=1400)],
       t="30,8 s", detalle='{"session":"019d…","addr":"' + RELAY + '","exp":1798225380,"mac":"5c0e…"}',
       activos=["lambda"], ms=5600)

cuadro("Cada lado se registra en el relay con un BIND, enviado DESDE EL SOCKET DE SU SESIÓN (sale hacia "
       "afuera: ningún NAT lo bloquea). El relay verifica el MAC y anota de qué IP:puerto viene cada lado.",
       "core/relay/relay.go", '''
// "RDA1 BIND <sesión> <a|b> <vencimiento> <mac>"
func (s *Server) bind(body string, from netip.AddrPort) []byte {
    ...
    if time.Now().Unix() > exp { return nil }       // vencida
    if !hmac.Equal([]byte(Token(s.Secret, id, exp)),
        []byte(f[4])) {
        return nil                                   // no es nuestra
    }
    ses.addr[side] = from          // así ve el relay a ese lado
    s.addrs[from] = peer{id, side}
    return []byte("RDA1 BOUND " + id)
}
''', 8, [pk("relay", "BIND 019d… a", "cli", "natA", "relay"),
         pk("relay", "BIND 019d… b", "pc", "natB", "relay", espera=300, dy=26)],
       t="30,9 s", detalle="relay: sesión 019d… → lado a = " + CLI_PUB.split(":")[0] + ":61002 · lado b = 203.0.113.7:52311",
       activos=["relay"])

cuadro("Desde ahí el relay es un espejo: todo lo que llega de un lado sale tal cual por el otro. "
       "Para el código del punching, el relay es \"una dirección más\" del otro equipo: los mismos "
       "PING y PONG, ahora sí con respuesta. Conectado por el relay.",
       "core/relay/relay.go", '''
func (s *Server) Serve(conn Conn) error {
    for {
        n, from, _ := conn.ReadFromUDPAddrPort(buf)
        pkt := buf[:n]
        if isBind(pkt) {
            conn.WriteToUDPAddrPort(s.bind(...), from)
            continue
        }
        if to, ok := s.route(from, n); ok {   // el otro lado
            conn.WriteToUDPAddrPort(pkt, to)  // sin tocarlo
        }
    }
}
''', 9, [pk("ping", "PING", "cli", "natA", "relay", "natB", "pc"),
         pk("ping", "PONG", "pc", "natB", "relay", "natA", "cli", espera=1300, dy=26)],
       nodos={"cli": "ok", "pc": "ok"},
       enlaces=[WS_PC, WS_CLI, {"de": "cli", "via": ["natA"], "a": "relay", "tipo": "relay"}, {"de": "pc", "via": ["natB"], "a": "relay", "tipo": "relay", "etq": "por el relay · RTT 294 ms"}],
       t="31,5 s", detalle="✓ conectado por el relay (ida y vuelta confirmada)")

cuadro("Y por ahí pasan QUIC y SSH, igual que en el caso A. El relay reenvía bytes que NO puede leer: "
       "el cifrado es de punta a punta entre los dos equipos. Solo ve tamaños, tiempos y dos direcciones.",
       "core/punch/session.go", '''
// UseRelay: el relay pasa a ser un candidato más del peer.
func (s *Session) UseRelay(addr netip.AddrPort, bind []byte) {
    s.relay, s.relayBind = addr, bind
    s.remote = append(s.remote, addr)
    go func() {                       // BIND puede perderse: UDP
        for i := 0; i < 4; i++ {
            s.sock().WriteToUDPAddrPort(bind, addr)
            time.Sleep(250 * time.Millisecond)
        }
    }()
    go s.punchLoop(0)                 // PING también al relay
}
''', 2, [pk("quic", "QUIC { SSH { … } }", "cli", "natA", "relay", "natB", "pc"),
         pk("quic", "QUIC { SSH { … } }", "pc", "natB", "relay", "natA", "cli", espera=1400, dy=26)],
       t="34,5 s", detalle="terminal abierta · 1 MB de ida y vuelta por el relay: idéntico bit a bit", ms=5600)

cuadro("Cuando se acaban las sesiones, el relay espera 10 minutos, BORRA su fila de la tabla (para que "
       "nadie reciba una dirección muerta) y termina. Fargate cobra por segundo: apagado cuesta 0. "
       "La próxima vez que haga falta, se repite el arranque.",
       "relay/main.go", '''
case <-tick.C:                       // cada 30 s
    srv.Sweep()                      // olvida sesiones sin tráfico
    n, _, _, idle := srv.Stats()
    if *idleExit > 0 && n == 0 && idle > *idleExit {
        retire()                     // DeleteItem relay#endpoint
        log.Info("sin sesiones: me apago", "tras", idle)
        return                       // la tarea de Fargate termina
    }
    announce()                       // latido
''', 4, [pk("aws", "DeleteItem relay#endpoint", "relay", "ddb", dy=-38)],
       nodos={"relay": "apagado", "cli": "", "pc": ""}, enlaces=[WS_PC, WS_CLI], tabla=[FILA_PC, FILA_CLI],
       t="+10 min sin uso", detalle="medido: arrancó 16:07:24, se apagó 16:18:35, código de salida 0")

cuadro("Resumen. Señalización = API Gateway + Lambda + DynamoDB: siempre encendida, solo pasa mensajes "
       "chicos, cuesta centavos al mes. Camino directo: gratis y rápido, es el caso normal. Relay en "
       "Fargate: solo si lo directo falla; ~25 s la primera vez (arranque en frío), ~7 s si ya está "
       "corriendo, y se apaga solo.",
       "signaling/terraform/modules/relay/main.tf", '''
resource "aws_ecr_repository" "relay"       { ... }  # la imagen
resource "random_password" "secreto"        { ... }  # Lambda ↔ relay
resource "aws_security_group" "relay"       { ... }  # UDP 47800
resource "aws_ecs_cluster" "relay"          { ... }
resource "aws_ecs_task_definition" "relay"  {        # 0,25 vCPU
  requires_compatibilities = ["FARGATE"]             # IP pública
  ...                                                # sin NLB
}
resource "aws_iam_role_policy" "lanzar" {            # a la Lambda:
  ...  actions = ["ecs:RunTask"]  ...                # solo esta tarea
}
''', None, ms=8000)

escena = {
    "titulo": "remote-dev-access · cómo se conectan dos equipos: señalización, camino directo y relay",
    "codigo": [], "cuadros": cuadros, "estilo": "editor",
}
destino = os.path.join(AQUI, "senalizacion.html")
html.escribir(escena, destino)
print(f"{destino}: {len(cuadros)} cuadros")
