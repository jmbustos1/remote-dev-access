// Package signaling es la "guía telefónica": sabe qué dispositivos están
// conectados y reenvía mensajes chicos entre ellos (los candidatos para el
// hole punching). No transporta datos de la sesión: eso va directo P2P.
//
// La lógica (Hub) no sabe dónde corre. Dos adaptadores la usan:
//   - local:  servidor WebSocket en memoria (Server), para desarrollo y tests.
//   - Lambda: API Gateway WebSocket + DynamoDB (signaling/lambda).
//
// Protocolo (JSON sobre WebSocket):
//
//	cliente → servidor  {"action":"list"}
//	                    {"action":"signal","to":"pc-casa","data":{...}}
//	                    {"action":"ping"}
//	                    {"action":"relay","to":"pc-casa","session":"<id de la offer>"}
//	servidor → cliente  {"type":"devices","devices":[{"name":"pc-casa","kind":"pc","online":true}]}
//	                    {"type":"signal","from":"celular","data":{...}}
//	                    {"type":"pong"}
//	                    {"type":"relay","data":{"session":"…","addr":"ip:puerto","exp":…,"mac":"…"}}  (a los dos lados)
//	                    {"type":"relay","data":{"session":"…","pending":true}}  (el relay está arrancando: volver a pedir)
//	                    {"type":"error","error":"..."}
//
// Autenticación al conectar, dos formas:
//
//   - Con llave (equipos de una cuenta): header "X-RDA-Device: <cuenta>/<nombre>" y nada
//     más. La conexión queda pendiente hasta que el equipo demuestra que tiene la llave
//     privada: {"action":"auth"} → {"type":"challenge","data":"<reto>"} →
//     {"action":"prove","sig":"<firma>"} → {"type":"ready"}. El servidor guarda la
//     llave pública; no hay ningún secreto que copiar ni que viaje.
//   - Con token (heredado): "X-RDA-Device: <nombre>" y "Authorization: Bearer <token>".
//     El servidor guarda solo el SHA-256 del token.
//
// "X-RDA-Role: client" pide una conexión de cliente: no reemplaza a la del agente del
// mismo equipo ni aparece en la lista (así `rda ssh` y el agente conviven en un PC).
//
// Los equipos solo ven y alcanzan a los de su misma cuenta (los heredados, entre sí).
package signaling

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/relay"
)

// Tipos de dispositivo.
const (
	KindPC    = "pc"
	KindPhone = "phone"
)

// Headers de autenticación.
const (
	HeaderDevice = "X-RDA-Device"
	HeaderAuth   = "Authorization"
	HeaderRole   = "X-RDA-Role"

	RoleClient = "client"
)

var (
	ErrUnauthorized = errors.New("dispositivo o token inválido")
	ErrNotFound     = errors.New("no existe")
	ErrGone         = errors.New("la conexión ya no existe")
	ErrExists       = errors.New("ya existe")
)

// Device es un dispositivo registrado.
type Device struct {
	Name      string // nombre corto ("legion")
	Account   string // cuenta dueña; "" = heredado (registrado a mano, con token)
	Kind      string
	TokenHash string // hex(sha256(token)); solo heredados
	PubKey    string // llave pública, línea authorized_keys; solo equipos de una cuenta
	Revoked   bool
	Created   int64 // unix
	LastSeen  int64 // unix; última vez que se conectó
}

// ID es el identificador completo: "<cuenta>/<nombre>", o el nombre solo si es heredado.
func (d Device) ID() string { return DeviceID(d.Account, d.Name) }

// DeviceID arma el identificador completo de un dispositivo.
func DeviceID(account, name string) string {
	if account == "" {
		return name
	}
	return account + "/" + name
}

// SplitID separa un identificador completo en cuenta y nombre.
func SplitID(id string) (account, name string) {
	if i := strings.IndexByte(id, '/'); i >= 0 {
		return id[:i], id[i+1:]
	}
	return "", id
}

// DeviceStatus es lo que ve un cliente al pedir la lista.
type DeviceStatus struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Online bool   `json:"online"`
	// Key es la llave pública del equipo (solo equipos de una cuenta). El cliente la usa
	// para verificar con quién habla por SSH, en vez de confiar a ciegas la primera vez.
	Key string `json:"key,omitempty"`
}

// Conn es una conexión de señalización.
type Conn struct {
	Device  string // ID completo del dispositivo autenticado
	Account string
	// Addr es el nombre con que se la alcanza: el ID del dispositivo (agente) o
	// "<ID>~<sufijo>" (cliente). Es el "from" de sus mensajes, sin la cuenta.
	Addr    string
	Pending bool   // con llave: todavía no demostró que tiene la privada
	Nonce   []byte // el reto que debe firmar
}

// Store guarda dispositivos y conexiones (memoria en local, DynamoDB en AWS).
type Store interface {
	Device(ctx context.Context, id string) (Device, error)
	// Devices lista los dispositivos de una cuenta ("" = los heredados).
	Devices(ctx context.Context, account string) ([]DeviceStatus, error)
	// PutConn registra una conexión todavía no alcanzable.
	PutConn(ctx context.Context, connID string, c Conn) error
	Conn(ctx context.Context, connID string) (Conn, error)
	// Activate la deja lista (ya no pendiente) y alcanzable por su Addr. Una conexión
	// nueva de agente reemplaza a la anterior del mismo dispositivo.
	Activate(ctx context.Context, connID string) error
	// ClearConnection borra la conexión y devuelve su Addr.
	ClearConnection(ctx context.Context, connID string) (string, error)
	ConnectionOf(ctx context.Context, addr string) (string, error)
	// AccountConns son las conexiones activas de una cuenta: agentes y clientes.
	AccountConns(ctx context.Context, account string) ([]string, error)
}

// Poster envía un mensaje a una conexión abierta (ErrGone si ya no existe).
type Poster interface {
	Post(ctx context.Context, connID string, msg []byte) error
}

// Closer lo implementa un Poster que además puede cortar una conexión (API Gateway, el
// servidor local). Sirve para no dejar "conectado" a quien el servidor ya olvidó.
type Closer interface {
	Close(ctx context.Context, connID string) error
}

// RelayProvider dice dónde está el relay (último escalón, ver core/relay).
// Endpoint devuelve "ip:puerto", o "" si está arrancando: quien pregunta vuelve
// a pedirlo en unos segundos. En AWS, la primera llamada lanza la tarea.
type RelayProvider interface {
	Endpoint(ctx context.Context) (string, error)
}

// StaticRelay es un relay que ya está corriendo en una dirección fija.
type StaticRelay string

func (r StaticRelay) Endpoint(context.Context) (string, error) { return string(r), nil }

// RelayInfo es lo que recibe cada lado para usar el relay en una sesión.
type RelayInfo struct {
	Session string `json:"session"`
	Addr    string `json:"addr,omitempty"`
	Exp     int64  `json:"exp,omitempty"` // vencimiento de la credencial (unix)
	MAC     string `json:"mac,omitempty"`
	Pending bool   `json:"pending,omitempty"` // arrancando: volver a pedir
	Error   string `json:"error,omitempty"`
}

// RelayTTL: cuánto vale una credencial. Solo sirve para registrarse en el relay;
// una sesión ya registrada sigue mientras tenga tráfico.
const RelayTTL = 10 * time.Minute

// Hub es la lógica de señalización.
type Hub struct {
	Store  Store
	Poster Poster
	// Relay y RelaySecret son opcionales: sin ellos, la acción "relay" responde
	// que no hay relay. El secreto lo comparten solo este servidor y el relay.
	Relay       RelayProvider
	RelaySecret []byte
}

// HashToken es lo que se guarda en vez del token.
func HashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// Connect autentica una conexión nueva de agente (ver ConnectAs).
func (h *Hub) Connect(ctx context.Context, connID, device, token string) error {
	return h.ConnectAs(ctx, connID, device, token, "")
}

// ConnectAs admite una conexión nueva. Con token queda lista de inmediato; con llave
// queda pendiente hasta que firme el reto (acciones "auth" y "prove").
func (h *Hub) ConnectAs(ctx context.Context, connID, device, token, role string) error {
	d, err := h.Store.Device(ctx, device)
	if err != nil || d.Revoked {
		return ErrUnauthorized
	}
	c := Conn{Device: d.ID(), Account: d.Account, Addr: d.ID()}
	if role == RoleClient {
		suffix := make([]byte, 3)
		rand.Read(suffix)
		c.Addr += "~" + hex.EncodeToString(suffix)
	}
	switch {
	case token != "" && d.TokenHash != "":
		got := HashToken(token)
		if subtle.ConstantTimeCompare([]byte(got), []byte(d.TokenHash)) != 1 {
			return ErrUnauthorized
		}
		if err := h.Store.PutConn(ctx, connID, c); err != nil {
			return err
		}
		return h.Store.Activate(ctx, connID)
	case token == "" && d.PubKey != "":
		c.Pending, c.Nonce = true, make([]byte, 32)
		rand.Read(c.Nonce)
		return h.Store.PutConn(ctx, connID, c)
	}
	return ErrUnauthorized
}

// AuthPayload es lo que firma un equipo para demostrar que tiene su llave privada.
func AuthPayload(device string, nonce []byte) []byte {
	return []byte("rda-signaling-auth-v1\n" + device + "\n" + hex.EncodeToString(nonce))
}

// VerifyKeySignature comprueba una firma (formato SSH, en base64) hecha con la llave
// privada de pubKey (línea authorized_keys).
func VerifyKeySignature(pubKey string, payload []byte, sigB64 string) error {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pubKey))
	if err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return err
	}
	var sig ssh.Signature
	if err := ssh.Unmarshal(raw, &sig); err != nil {
		return err
	}
	return pub.Verify(payload, &sig)
}

// SignWithKey firma payload con la llave del equipo (inverso de VerifyKeySignature).
func SignWithKey(signer ssh.Signer, payload []byte) (string, error) {
	sig, err := signer.Sign(rand.Reader, payload)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ssh.Marshal(sig)), nil
}

// handshake atiende a una conexión pendiente: solo puede pedir el reto y responderlo.
func (h *Hub) handshake(ctx context.Context, connID string, c Conn, in inbound) error {
	switch in.Action {
	case "auth":
		raw, _ := json.Marshal(base64.StdEncoding.EncodeToString(c.Nonce))
		return h.reply(ctx, connID, Outbound{Type: "challenge", Data: raw})
	case "prove":
		d, err := h.Store.Device(ctx, c.Device)
		if err != nil || d.Revoked || VerifyKeySignature(d.PubKey, AuthPayload(c.Device, c.Nonce), in.Sig) != nil {
			h.reply(ctx, connID, Outbound{Type: "error", Error: "firma inválida"})
			h.Store.ClearConnection(ctx, connID)
			return ErrUnauthorized
		}
		if err := h.Store.Activate(ctx, connID); err != nil {
			return err
		}
		return h.reply(ctx, connID, Outbound{Type: "ready"})
	}
	h.reply(ctx, connID, Outbound{Type: "error", Error: "falta autenticarse"})
	return ErrUnauthorized
}

// shortAddr quita la cuenta de un Addr: es lo que ven los demás como "from".
func shortAddr(addr string) string {
	_, name := SplitID(addr)
	return name
}

// Disconnect olvida la conexión.
func (h *Hub) Disconnect(ctx context.Context, connID string) error {
	_, err := h.Store.ClearConnection(ctx, connID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

type inbound struct {
	Action  string          `json:"action"`
	To      string          `json:"to,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	Session string          `json:"session,omitempty"`
	Sig     string          `json:"sig,omitempty"`
}

// Outbound es cualquier mensaje del servidor al cliente.
type Outbound struct {
	Type    string          `json:"type"`
	From    string          `json:"from,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	Devices []DeviceStatus  `json:"devices,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// Message procesa un mensaje de una conexión ya autenticada.
func (h *Hub) Message(ctx context.Context, connID string, body []byte) error {
	c, err := h.Store.Conn(ctx, connID)
	if err != nil {
		// El servidor ya no conoce esta conexión (el equipo fue revocado o quitado, o venció):
		// se corta, para que ese equipo no siga creyéndose conectado; al reconectar verá por qué.
		if errors.Is(err, ErrNotFound) {
			if cl, ok := h.Poster.(Closer); ok {
				cl.Close(ctx, connID)
			}
		}
		return ErrUnauthorized
	}
	var in inbound
	if err := json.Unmarshal(body, &in); err != nil {
		return h.reply(ctx, connID, Outbound{Type: "error", Error: "JSON inválido"})
	}
	if c.Pending {
		return h.handshake(ctx, connID, c, in)
	}
	from := shortAddr(c.Addr)
	switch in.Action {
	case "auth", "prove": // conexión con token: nada que demostrar
		return h.reply(ctx, connID, Outbound{Type: "ready"})
	case "ping":
		return h.reply(ctx, connID, Outbound{Type: "pong"})
	case "list":
		devs, err := h.Store.Devices(ctx, c.Account)
		if err != nil {
			return err
		}
		sort.Slice(devs, func(i, j int) bool { return devs[i].Name < devs[j].Name })
		return h.reply(ctx, connID, Outbound{Type: "devices", Devices: devs})
	case "signal":
		if in.To == "" || len(in.Data) == 0 || strings.ContainsRune(in.To, '/') {
			// Sin "/": el destino es siempre un nombre dentro de la cuenta de quien envía.
			return h.reply(ctx, connID, Outbound{Type: "error", Error: "signal requiere to (un nombre de equipo) y data"})
		}
		if len(in.Data) > 4096 {
			return h.reply(ctx, connID, Outbound{Type: "error", Error: "data demasiado grande"})
		}
		// Solo dentro de la misma cuenta: el destino se busca con la cuenta de quien envía.
		target, err := h.Store.ConnectionOf(ctx, DeviceID(c.Account, in.To))
		if err != nil {
			return h.reply(ctx, connID, Outbound{Type: "error", Error: in.To + " no está conectado"})
		}
		msg, _ := json.Marshal(Outbound{Type: "signal", From: from, Data: in.Data})
		if err := h.Poster.Post(ctx, target, msg); err != nil {
			if errors.Is(err, ErrGone) {
				h.Store.ClearConnection(ctx, target)
				return h.reply(ctx, connID, Outbound{Type: "error", Error: in.To + " no está conectado"})
			}
			return err
		}
		return nil
	case "relay":
		return h.relay(ctx, connID, c, in)
	}
	return h.reply(ctx, connID, Outbound{Type: "error", Error: fmt.Sprintf("acción desconocida %q", in.Action)})
}

// relay entrega la dirección del relay y una credencial para la sesión, a quien
// la pide y al otro lado. Si el relay está arrancando, solo avisa a quien pide.
func (h *Hub) relay(ctx context.Context, connID string, c Conn, in inbound) error {
	info := RelayInfo{Session: in.Session}
	answer := func() error {
		raw, _ := json.Marshal(info)
		return h.reply(ctx, connID, Outbound{Type: "relay", Data: raw})
	}
	if !relay.ValidSession(in.Session) || in.To == "" || strings.ContainsRune(in.To, '/') {
		info.Error = "relay requiere to y session"
		return answer()
	}
	if h.Relay == nil || len(h.RelaySecret) == 0 {
		info.Error = "este servidor no tiene relay"
		return answer()
	}
	target, err := h.Store.ConnectionOf(ctx, DeviceID(c.Account, in.To))
	if err != nil {
		info.Error = in.To + " no está conectado"
		return answer()
	}
	addr, err := h.Relay.Endpoint(ctx)
	if err != nil {
		info.Error = "el relay no está disponible"
		answer()
		return err
	}
	if addr == "" {
		info.Pending = true
		return answer()
	}
	info.Addr = addr
	info.Exp = time.Now().Add(RelayTTL).Unix()
	info.MAC = relay.Token(h.RelaySecret, in.Session, info.Exp)
	raw, _ := json.Marshal(info)
	from := shortAddr(c.Addr)
	// Primero al otro lado (si se fue, no tiene sentido usar el relay).
	msg, _ := json.Marshal(Outbound{Type: "relay", From: from, Data: raw})
	if err := h.Poster.Post(ctx, target, msg); err != nil {
		info = RelayInfo{Session: in.Session, Error: in.To + " no está conectado"}
		return answer()
	}
	return h.reply(ctx, connID, Outbound{Type: "relay", From: in.To, Data: raw})
}

// RevokedNotice es el aviso que reciben los equipos de una cuenta cuando cambia la lista
// de llaves que la cuenta ya no acepta. Con Key: esa llave fue revocada (cortar sus
// sesiones ya). Siempre: volver a pedir la lista completa, que es la que manda.
type RevokedNotice struct {
	Name string `json:"name,omitempty"`
	Key  string `json:"key,omitempty"` // huella de la llave revocada ("SHA256:…")
}

// NotifyRevoked avisa a los agentes conectados de la cuenta. Es lo que hace que
// revocar corte una terminal ya abierta: la sesión va directo entre los dos equipos,
// pero cada agente sigue conectado aquí y es él quien la cierra.
func (h *Hub) NotifyRevoked(ctx context.Context, account, name, keyFingerprint string) error {
	// A todas las conexiones de la cuenta, no solo a los agentes: quien tiene una terminal
	// abierta HACIA el equipo revocado (un `rda ssh`, el teléfono) también debe soltarla.
	conns, err := h.Store.AccountConns(ctx, account)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(RevokedNotice{Name: name, Key: keyFingerprint})
	msg, _ := json.Marshal(Outbound{Type: "revoked", Data: raw})
	for _, conn := range conns {
		h.Poster.Post(ctx, conn, msg) // si ya se fue, se entera al reconectar (lista de revocados)
	}
	return nil
}

func (h *Hub) reply(ctx context.Context, connID string, o Outbound) error {
	b, _ := json.Marshal(o)
	return h.Poster.Post(ctx, connID, b)
}
