#!/usr/bin/env python3
r"""Animación: cómo se inscribe un equipo (hoy, a mano; y el diseño de la fase 8, con código).

Genera docs/animaciones/inscripcion.html con el motor de codeviz (escena tipo "diagrama").

    python3 docs/animaciones/inscripcion.py            # usa ../codeviz o $CODEVIZ

Los pasos 0 y 1 muestran lo que existe hoy (código real). Del paso 2 en adelante es DISEÑO
(PLAN.md, fase 8a/8c/8d): el código es una propuesta, todavía no está en el repo.
"""
import copy
import os
import sys

AQUI = os.path.dirname(os.path.abspath(__file__))
CODEVIZ = os.environ.get("CODEVIZ") or os.path.join(AQUI, "..", "..", "..", "codeviz")
sys.path.insert(0, CODEVIZ)
from codeviz.render import html  # noqa: E402

NODOS = [
    # solo aparece en "el problema": en el diseño no hay nada que le sirva interceptar
    {"id": "espia", "etq": "Alguien en el medio", "sub": "lee tu correo o chat", "x": 404, "y": 346, "w": 176},
    {"id": "api", "etq": "API de cuentas", "sub": "API Gateway + Lambda", "x": 432, "y": 78, "tipo": "aws", "w": 168},
    {"id": "ddb", "etq": "DynamoDB", "sub": "dispositivos", "x": 688, "y": 78, "tipo": "aws", "w": 124},
    {"id": "sig", "etq": "Señalización", "sub": "WebSocket + Lambda", "x": 432, "y": 190, "tipo": "aws", "w": 168},
    {"id": "kms", "etq": "KMS", "sub": "llave de la cuenta", "x": 688, "y": 190, "tipo": "aws", "w": 140},
    {"id": "nuevo", "etq": "PC nuevo", "sub": "app de escritorio", "x": 104, "y": 300, "w": 150},
    {"id": "tu", "etq": "Tú, con sesión", "sub": "navegador del PC nuevo, u otro", "x": 432, "y": 420, "w": 232},
    {"id": "viejo", "etq": "PC ya inscrito", "sub": "pc-casa", "x": 716, "y": 420, "w": 140},
]
GRUPOS = [{"x": 330, "y": 16, "w": 446, "h": 226, "etq": "AWS"}]
HOY = "EL PROBLEMA (hoy) · "
DIS = "LA SOLUCIÓN (diseño) · "

cuadros = []
est = {"nodos": {}, "enlaces": [], "tabla": [], "red": [], "pantalla": None, "ocultos": {"tu"}}


def cuadro(texto, archivo, codigo, linea, paquetes=(), nodos=None, enlaces=None, tabla=None, red=None,
           pantalla=False, detalle=None, ms=5200, activos=()):
    """nodos/enlaces/tabla/pantalla persisten; red AGREGA filas a "lo que pasó por la red"."""
    if nodos:
        est["nodos"].update(nodos)
    if enlaces is not None:
        est["enlaces"] = enlaces
    nuevas = []
    if tabla is not None:
        nuevas = [f[0] for f in tabla if f not in est["tabla"]]
        est["tabla"] = tabla
    if red == "borrar":
        est["red"], red = [], None
    if pantalla is not False:
        est["pantalla"] = pantalla
    ns = [n for n in copy.deepcopy(NODOS) if n["id"] not in est["ocultos"]]
    for n in ns:
        if n["id"] in est["nodos"]:
            n["estado"] = est["nodos"][n["id"]]
        if n["id"] in activos:
            n["estado"] = "activo"
    w = [{"tipo": "diagrama", "nombre": "red", "ancho": 824, "alto": 486, "nodos": ns, "grupos": GRUPOS,
          "enlaces": copy.deepcopy(est["enlaces"]), "paquetes": list(paquetes)}]
    if est["pantalla"]:
        w.append({"tipo": "valor", "nombre": "pantalla del PC nuevo", "valor": est["pantalla"], "cambio": pantalla is not False})
    est["red"] = est["red"] + (red or [])
    if est["red"]:
        w.append({"tipo": "dict", "nombre": "Viajó por internet → qué gana quien lo intercepte", "filas": copy.deepcopy(est["red"]),
                  "cambios": [f[0] for f in (red or [])]})
    if est["tabla"]:
        w.append({"tipo": "dict", "nombre": "DynamoDB", "filas": copy.deepcopy(est["tabla"]), "cambios": nuevas})
    cuadros.append({"linea": linea, "texto": texto, "ms": ms, "detalle": detalle, "anotaciones": {},
                    "archivo": archivo, "codigo": codigo.strip("\n").split("\n"), "widgets": w})


def pk(tipo, etq, *ruta, pierde=None, espera=0, dy=None):
    p = {"tipo": tipo, "etq": etq, "ruta": list(ruta), "espera": espera}
    if pierde:
        p["pierde"] = pierde
    if dy is not None:
        p["dy"] = dy
    return p


FILA_CASA_HOY = ["dev#pc-casa", "token_hash=9f2c…"]
FILA_CASA = ["dev#pc-casa", "cuenta=jose  pubkey=ssh-ed25519 AAAA…k3"]
FILA_LEGION = ["dev#legion", "cuenta=jose  pubkey=ssh-ed25519 AAAA…x7"]

# ═════════════════════ HOY ═══════════════════════════════════════════════════
cuadro(HOY + "inscribir un PC es a mano. En un PC que ya tienes, un script inventa un token, guarda su hash en "
       "DynamoDB y deja un archivo con el token. Ese archivo hay que LLEVARLO al PC nuevo: por correo, chat o "
       "USB. Ahí está el punto débil: un secreto de larga vida viajando por un canal que no controlamos.",
       "scripts/register-pc.sh", r'''
gen=$("$ROOT/bin/rda" token)
token=$(awk '/^token:/ {print $2}' <<<"$gen")
hash=$(awk '/^hash:/ {print $2}' <<<"$gen")

aws dynamodb put-item --table-name "$TABLE" \
  --item "{\"pk\":{\"S\":\"dev#$name\"},\"token_hash\":{\"S\":\"$hash\"}}"

umask 077
printf 'RDA_URL=%s\nRDA_DEVICE=%s\nRDA_TOKEN=%s\n' \
  "$url" "$name" "$token" > "$out"
echo "✓ Copia $out al PC nuevo como ~/.config/rda/agent.env"
''', 10, [pk("aws", "PutItem (hash)", "viejo", "ddb"),
          pk("relay", "legion.agent.env (TOKEN) por correo o chat", "viejo", "espia", "nuevo", espera=900, dy=-16),
          pk("relay", "copia del token: entra como 'legion'", "espia", "sig", espera=2600)],
       nodos={"espia": "mal", "api": "apagado", "kms": "apagado"},
       tabla=[FILA_CASA_HOY, ["dev#legion", "token_hash=4be1…"]],
       red=[["legion.agent.env", "SECRETO: el token. Quien lo copie puede hacerse pasar por ese PC"]],
       detalle="quien intercepte ese archivo queda inscrito como 'legion' hasta que rotes el token", ms=7000)

cuadro(HOY + "falta el acceso. Cada equipo crea su llave SSH y hay que copiar las llaves públicas a mano, en los dos "
       "sentidos: quién puede entrar (authorized_keys) y a quién le creo (known_hosts). No son secretas, pero si "
       "alguien las CAMBIA en el camino, autorizas al atacante. En total: ~12 pasos y tres traspasos manuales.",
       "docs/operar.md", r'''
# en el PC nuevo
rda keygen                       # crea ~/.config/rda/id_ed25519
cat ~/.config/rda/id_ed25519.pub # → copiar y pegar en el otro PC

# en el PC al que quiero entrar
rda-agent -authorize 'ssh-ed25519 AAAA…x7 rda@legion'

# y la primera vez que conecto, confiar "a ciegas" en su huella:
#   known_hosts: pc-casa ssh-ed25519 AAAA…k3
''', 5, [pk("ping", "llave pública (a mano)", "nuevo", "espia"),
         pk("relay", "¿la tuya… o la de él?", "espia", "viejo", espera=1200, dy=26)],
       red=[["llaves públicas", "público, pero sin protección: se pueden cambiar en el camino"]], ms=7000)

# ═════════════════════ DISEÑO ════════════════════════════════════════════════
est["ocultos"] = {"espia"}
cuadro(DIS + "la idea central: NINGÚN secreto viaja. Cada equipo crea su llave privada y nunca la suelta; por la "
       "red solo pasan llaves públicas y firmas. Y quién pertenece a tu cuenta lo certifica una llave de la cuenta "
       "que vive dentro de AWS KMS (ni la Lambda puede leerla: solo pedirle que firme). Tú apruebas con un código corto.",
       "PLAN.md · fase 8 (propuesto)", r'''
// Tres piezas nuevas, las tres sin servidor:
//
//  API de cuentas   API Gateway (HTTPS) + Lambda
//                   /enroll/start  /enroll/poll  /activate
//  DynamoDB         la tabla de hoy: dev#<nombre> ahora guarda
//                   la LLAVE PÚBLICA del equipo (no un token)
//  KMS              la llave de firma de tu cuenta
//
// Y lo que desaparece (junto con "alguien en el medio":
// ya no viaja nada que le sirva):
//  - el archivo agent.env con el token
//  - authorized_keys y known_hosts editados a mano
''', None, nodos={"api": "", "kms": ""}, tabla=[FILA_CASA], red="borrar", ms=7500)

cuadro(DIS + "en el PC nuevo abres la app y aprietas \"Agregar este PC\". Lo primero ocurre sin red: la app crea el "
       "par de llaves ahí mismo y guarda la privada en el llavero del sistema. Esa privada es LA credencial del "
       "equipo, y no se copia ni se envía jamás.",
       "desktop/enroll.go (propuesto)", r'''
// Las llaves nacen en el equipo que las va a usar.
pub, priv, _ := ed25519.GenerateKey(rand.Reader)
keyring.Set("netspider", "device-key", priv)   // llavero del sistema

// Lo único que saldrá de aquí es la pública:
req := EnrollStart{
    Name:   hostname,                          // "legion"
    PubKey: ssh.MarshalAuthorizedKey(pub),     // ssh-ed25519 AAAA…x7
}
''', 2, activos=["nuevo"], detalle="llave privada: se queda en el PC nuevo · llave pública: AAAA…x7")

cuadro(DIS + "la app le pide a la API iniciar una inscripción y manda su nombre y su llave PÚBLICA (por HTTPS). La "
       "API responde con dos códigos: uno corto para ti (user_code) y uno largo que solo conoce este PC (device_code), "
       "que le sirve para preguntar \"¿ya me aprobaron?\". Viven 10 minutos y se usan una vez.",
       "accounts/lambda/enroll.go (propuesto)", r'''
func start(ctx context.Context, req EnrollStart) (EnrollCodes, error) {
    codes := EnrollCodes{
        DeviceCode: randomHex(32),   // solo para el PC nuevo: preguntar
        UserCode:   randomCode(6),   // "K7M-42Q": para que tú apruebes
        VerifyURL:  "https://netspider.aetern.dev/activate",
        ExpiresIn:  600,             // 10 min, un solo uso
    }
    db.PutItem(ctx, Item{
        "pk":        "enroll#" + sha256hex(codes.DeviceCode),
        "user_code": codes.UserCode, "name": req.Name,
        "pubkey":    req.PubKey, "state": "pending",
        "ttl":       now() + 600,    // DynamoDB lo borra solo
    })
    return codes, nil
}
''', 7, [pk("senal", "POST /enroll/start {nombre, llave pública}", "nuevo", "api"),
         pk("aws", "PutItem enroll#…", "api", "ddb", espera=1100, dy=-38),
         pk("senal", "{user_code, device_code}", "api", "nuevo", espera=1700, dy=26)],
       tabla=[FILA_CASA, ["enroll#8c1f…", "user_code=K7M-42Q  name=legion  pubkey=AAAA…x7  state=pending  ttl=10 min"]],
       red=[["nombre + llave pública", "público"],
            ["device_code", "reservado, pero vive 10 min y solo sirve para preguntar el resultado"]],
       activos=["api"], ms=7000)

cuadro(DIS + "la app abre el navegador de ESE MISMO PC en la página de aprobación, con el código ya puesto en el enlace, "
       "y además lo muestra en pantalla. Después se queda "
       "preguntando cada 5 s. Todavía no es parte de nada: en la tabla solo hay una solicitud pendiente.",
       "desktop/enroll.go (propuesto)", r'''
ui.Show("Código: " + codes.UserCode)         // K7M-42Q
browser.Open(codes.VerifyURL + "?code=" + codes.UserCode)

for {
    time.Sleep(5 * time.Second)
    res, err := api.Poll(ctx, codes.DeviceCode)
    if res.State == "pending" {
        continue                             // aún no apruebas
    }
    ...
}
''', 6, [pk("senal", "POST /enroll/poll", "nuevo", "api"),
         pk("senal", '{"state":"pending"}', "api", "nuevo", espera=1100, dy=26)],
       pantalla="K7M-42Q", nodos={"nuevo": "activo"})

cuadro(DIS + "CAMINO NORMAL: en el navegador que se abrió inicias sesión (Google o GitHub) y la página ya sabe qué "
       "equipo es: no escribes ningún código, solo confirmas. CAMINO ALTERNATIVO (equipo sin pantalla, o de otra "
       "persona): escribes el código desde donde ya tengas sesión, o `rda approve K7M-42Q` en otro PC. En los dos, "
       "la página muestra el nombre del equipo y el código: si alguien te pasó SU enlace, el código no es el de tu pantalla.",
       "accounts/lambda/activate.go (propuesto)", r'''
func lookup(ctx context.Context, s Session, userCode string) (Pending, error) {
    if s.Account == "" {
        return Pending{}, ErrLogin           // Google o GitHub
    }
    if !limiter.Allow(s.Account) {
        return Pending{}, ErrTooMany         // 5 intentos y se bloquea
    }
    p, err := pendingByCode(ctx, userCode)   // state = pending, no vencido
    if err != nil {
        return Pending{}, ErrNoSuchCode
    }
    return Pending{Name: p.Name, Fingerprint: fingerprint(p.PubKey)}, nil
}
''', 11, [pk("senal", "GET /activate?code=K7M-42Q  (+ cookie de sesión)", "tu", "api"),
          pk("senal", "legion · K7M-42Q", "api", "tu", espera=1200, dy=26)],
       red=[["user_code", "inútil solo: hace falta TU sesión para aprobarlo, y vence en 10 min"]],
       activos=["tu"], detalle="pantalla de aprobación: ¿Agregar \"legion\" (código K7M-42Q) a tu cuenta?", ms=7500)

cuadro(DIS + "apruebas. La API arma un certificado que dice \"esta llave pública es el equipo legion de la cuenta "
       "jose\" y le pide a KMS que lo firme con la llave de la cuenta. Después crea el dispositivo en la tabla, con su "
       "llave pública. Ya no existe token_hash: no hay token.",
       "accounts/lambda/activate.go (propuesto)", r'''
func approve(ctx context.Context, s Session, userCode string) error {
    p, _ := pendingByCode(ctx, userCode)
    cert := &ssh.Certificate{
        Key:             p.PubKey,                  // la del PC nuevo
        KeyId:           s.Account + "/" + p.Name,  // "jose/legion"
        CertType:        ssh.UserCert,
        ValidPrincipals: []string{s.Account},
    }
    cert.SignCert(rand.Reader, kmsSigner)           // kms:Sign
    db.PutItem(ctx, Item{
        "pk": "dev#" + p.Name, "account": s.Account, "pubkey": p.PubKey,
    })
    return db.UpdateItem(ctx, p.Key, "state = approved, cert = :c")
}
''', 8, [pk("senal", "POST /activate {aprobar}", "tu", "api"),
         pk("relay", "Sign(certificado)", "api", "kms", espera=900),
         pk("relay", "firma", "kms", "api", espera=1700, dy=26),
         pk("aws", "PutItem dev#legion", "api", "ddb", espera=2400, dy=-38)],
       tabla=[FILA_CASA, FILA_LEGION, ["enroll#8c1f…", "state=approved  cert=…  ttl=10 min"]],
       activos=["kms", "api"], ms=7000)

cuadro(DIS + "la siguiente pregunta del PC nuevo ya trae respuesta: su nombre, su certificado, la llave PÚBLICA de la "
       "cuenta y la URL de la señalización. Lo guarda en un archivo de configuración que no tiene nada secreto. "
       "Nadie copió ni pegó nada.",
       "desktop/enroll.go (propuesto)", r'''
res, _ := api.Poll(ctx, codes.DeviceCode)    // state == "approved"
cfg := Config{
    Device: res.Device,          // "legion"
    URL:    res.SignalingURL,    // wss://…
    Cert:   res.Cert,            // mi llave pública, firmada por la cuenta
    CA:     res.AccountCA,       // llave pública de la cuenta
}
cfg.Save()                       // ~/.config/netspider/config.json

// Nada de ese archivo es secreto.
// La llave privada sigue en el llavero, donde nació.
''', 1, [pk("senal", "POST /enroll/poll", "nuevo", "api"),
         pk("senal", "{device, cert, CA pública, URL}", "api", "nuevo", espera=1100, dy=26)],
       nodos={"nuevo": "ok"}, pantalla="✓ legion agregado a tu cuenta",
       tabla=[FILA_CASA, FILA_LEGION],
       red=[["certificado + llave pública de la cuenta", "público"]], ms=6500)

cuadro(DIS + "¿y cómo entra a la señalización sin token? Demostrando que tiene la llave privada, sin mostrarla. El "
       "servidor le manda un número al azar (reto); el equipo lo firma; la Lambda verifica la firma con la llave pública "
       "de la tabla. Una firma capturada no sirve después: el próximo reto es otro número.",
       "core/signaling/hub.go (propuesto)", r'''
// Antes: comparar el hash de un token. Ahora: firmar un reto.
func (h *Hub) Connect(ctx context.Context, connID, device string) error {
    nonce := randomBytes(32)
    h.Store.SetChallenge(ctx, connID, device, nonce)
    return h.Poster.Post(ctx, connID,
        Outbound{Type: "challenge", Data: nonce})
}

func (h *Hub) Prove(ctx context.Context, connID string, sig []byte) error {
    c, _ := h.Store.Challenge(ctx, connID)
    d, _ := h.Store.Device(ctx, c.Device)        // su llave pública
    if d.Revoked || !ed25519.Verify(d.PubKey, c.Nonce, sig) {
        return ErrUnauthorized
    }
    return h.Store.SetConnection(ctx, c.Device, connID)
}
''', 12, [pk("senal", "$connect {legion}", "nuevo", "sig", dy=24),
          pk("senal", "reto: 5e1b…", "sig", "nuevo", espera=1000, dy=-13),
          pk("senal", "firma(reto)", "nuevo", "sig", espera=2000, dy=44),
          pk("aws", "GetItem", "sig", "ddb", espera=2900, dy=24)],
       enlaces=[{"de": "nuevo", "a": "sig", "tipo": "ws"}, {"de": "viejo", "a": "sig", "tipo": "ws"}],
       red=[["reto + firma del reto", "público: la firma sirve una sola vez"]], activos=["sig"], ms=7500)

cuadro(DIS + "y el acceso entre equipos, sin authorized_keys ni known_hosts: al conectarse (P2P, como hoy), cada lado "
       "presenta su certificado y cada lado acepta SOLO lo que firmó la llave de tu cuenta. Un equipo recién inscrito "
       "funciona con todos los demás sin tocar ninguno.",
       "core/sshserver/sshserver.go (propuesto)", r'''
// Antes: una lista de llaves en cada PC. Ahora: confiar en la cuenta.
checker := &ssh.CertChecker{
    IsUserAuthority: func(auth ssh.PublicKey) bool {
        return bytes.Equal(auth.Marshal(), cfg.CA.Marshal())
    },
    IsRevoked: func(cert *ssh.Certificate) bool {
        return revoked[cert.KeyId]   // lista que llega por la señalización
    },
}
conf := &ssh.ServerConfig{
    PublicKeyCallback: checker.Authenticate,
}
''', 3, [pk("quic", "SSH: certificado jose/legion + firma", "nuevo", "viejo"),
         pk("quic", "certificado jose/pc-casa", "viejo", "nuevo", espera=1300, dy=26)],
       nodos={"viejo": "ok"},
       enlaces=[{"de": "nuevo", "a": "sig", "tipo": "ws"}, {"de": "viejo", "a": "sig", "tipo": "ws"},
                {"de": "nuevo", "a": "viejo", "tipo": "directo", "etq": "P2P · cifrado de punta a punta"}],
       ms=7000)

cuadro(DIS + "revocar es un clic en el panel: se marca el dispositivo, la señalización lo desconecta y deja de aceptarlo, "
       "y los demás equipos reciben el aviso para rechazar su certificado. No hay que ir PC por PC borrando llaves.",
       "accounts/lambda/devices.go (propuesto)", r'''
func revoke(ctx context.Context, s Session, device string) error {
    if err := db.UpdateItem(ctx, "dev#"+device,
        "revoked = true", "account = :a", s.Account); err != nil {
        return err                               // no es tuyo
    }
    hub.Disconnect(ctx, connectionOf(device))    // fuera de la señalización
    for _, d := range devicesOf(ctx, s.Account) {
        hub.Post(ctx, d, Outbound{Type: "revoked", Data: device})
    }
    return nil
}
''', 5, [pk("senal", "revocar legion", "tu", "api"),
         pk("aws", "revoked = true", "api", "ddb", espera=900, dy=-38),
         pk("relay", '{"revoked":"jose/legion"}', "sig", "viejo", espera=1700)],
       nodos={"nuevo": "mal", "viejo": ""}, pantalla="✗ este equipo fue quitado de la cuenta",
       tabla=[FILA_CASA, ["dev#legion", "cuenta=jose  pubkey=AAAA…x7  revoked=true"]],
       enlaces=[{"de": "viejo", "a": "sig", "tipo": "ws"}, {"de": "nuevo", "a": "viejo", "tipo": "roto"}], ms=6500)

cuadro("Resumen: qué gana alguien que intercepta cada cosa. Hoy viaja un token que vale para siempre. En el diseño "
       "viajan llaves públicas, firmas de un solo uso y dos códigos que vencen en 10 minutos; lo que da acceso (la llave "
       "privada de cada equipo y la llave de la cuenta en KMS) nunca sale de donde está.",
       "resumen", r'''
// Si roban…           obtienen…
//
// user_code            nada: aprobar exige tu sesión iniciada
// device_code          a lo más, un certificado de la llave del PC
//                      nuevo (pública). Sin la privada no sirve
// llave pública        nada: es pública
// firma de un reto     nada: el próximo reto es otro
// el config.json       nada: no tiene secretos
//
// Lo que SÍ hay que cuidar:
// tu sesión del panel  → puede aprobar equipos (por eso el
//                        "candado de dueño" de la fase 8d)
// un equipo robado     → revocar desde el panel
''', None, nodos={"nuevo": ""}, pantalla=None, enlaces=[], tabla=[FILA_CASA], ms=9000)

escena = {"titulo": "NetSpider · inscribir un equipo: hoy (a mano) y el diseño con código (sin secretos en la red)",
          "codigo": [], "cuadros": cuadros, "estilo": "editor"}
destino = os.path.join(AQUI, "inscripcion.html")
html.escribir(escena, destino)
print(f"{destino}: {len(cuadros)} cuadros")
