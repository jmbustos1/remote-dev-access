package signaling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"encoding/base64"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/logx"
)

// PingInterval: API Gateway corta un WebSocket tras 10 min sin tráfico.
var PingInterval = 5 * time.Minute

// Incoming es un mensaje recibido del servidor.
type Incoming = Outbound

// ClientConfig configura un cliente de señalización.
type ClientConfig struct {
	URL    string // wss://… (o ws://… en local)
	Device string // nombre (heredado) o "<cuenta>/<nombre>"
	Token  string // heredado; vacío = autenticar con Signer
	// Signer es la llave del equipo: con ella se firma el reto del servidor.
	Signer ssh.Signer
	// Role "client" (RoleClient) abre una conexión que convive con la del agente
	// del mismo equipo. Vacío = agente.
	Role string
	// OnMessage recibe cada mensaje del servidor (desde la goroutine del cliente).
	OnMessage func(Incoming)
	// OnState recibe "connecting", "connected" o "disconnected: <motivo>".
	OnState func(string)
}

// Client mantiene una conexión de señalización viva y se reconecta solo.
type Client struct {
	cfg    ClientConfig
	ctx    context.Context
	cancel context.CancelFunc

	mu    sync.Mutex
	conn  *websocket.Conn
	ready chan struct{} // se cierra cuando hay conexión

	rejected  chan struct{} // se cierra si el servidor rechaza la identidad de este equipo
	rejectErr error
}

// serverSaid: un error que mandó el servidor (no un fallo de red).
type serverSaid struct{ error }

// errRejected: el servidor no acepta a este equipo (no inscrito, revocado, token malo).
// Reintentar no lo arregla, así que quien espera la conexión se entera de inmediato.
type errRejected struct{ error }

// Start arranca el cliente en segundo plano. Close lo detiene.
func Start(cfg ClientConfig) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{cfg: cfg, ctx: ctx, cancel: cancel, ready: make(chan struct{}), rejected: make(chan struct{})}
	go c.run()
	return c
}

// WaitConnected espera hasta que haya conexión (o ctx venza).
func (c *Client) WaitConnected(ctx context.Context) error {
	c.mu.Lock()
	ready, rejected := c.ready, c.rejected
	c.mu.Unlock()
	select {
	case <-ready:
		return nil
	case <-rejected:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.rejectErr
	case <-ctx.Done():
		return fmt.Errorf("sin conexión con la señalización: %w", ctx.Err())
	}
}

// List pide la lista de dispositivos (la respuesta llega por OnMessage).
func (c *Client) List() error { return c.send(map[string]any{"action": "list"}) }

// Signal envía data al dispositivo to.
func (c *Client) Signal(to string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return c.send(map[string]any{"action": "signal", "to": to, "data": json.RawMessage(raw)})
}

// Relay pide usar el relay para una sesión con el dispositivo to (la respuesta,
// de tipo "relay", llega a los dos lados por OnMessage).
func (c *Client) Relay(to, session string) error {
	return c.send(map[string]any{"action": "relay", "to": to, "session": session})
}

// Close detiene el cliente.
func (c *Client) Close() { c.cancel() }

func (c *Client) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("sin conexión con la señalización")
	}
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, b)
}

func (c *Client) state(s string) {
	if c.cfg.OnState != nil {
		c.cfg.OnState(s)
	}
}

func (c *Client) run() {
	log := logx.For(logx.StageSignaling)
	backoff := time.Second
	for c.ctx.Err() == nil {
		c.state("connecting")
		started := time.Now()
		err := c.session()
		if c.ctx.Err() != nil {
			return
		}
		var rej errRejected
		if errors.As(err, &rej) {
			c.mu.Lock()
			select {
			case <-c.rejected: // ya avisado
			default:
				c.rejectErr = err
				close(c.rejected)
			}
			c.mu.Unlock()
		}
		// Si la sesión duró, el corte fue normal (p. ej. el límite de 2 h de API
		// Gateway): reconectar rápido. Si falló al tiro, esperar cada vez más.
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		log.Warn("señalización desconectada; reintentando", "err", err, "en", backoff)
		c.state("disconnected: " + err.Error())
		select {
		case <-time.After(backoff):
		case <-c.ctx.Done():
			return
		}
		backoff = min(backoff*2, time.Minute)
	}
}

// prove demuestra que este equipo tiene su llave privada: pide el reto, lo firma y
// espera el "ready". Nada secreto viaja: solo la firma de un número que no se repite.
func (c *Client) prove(ctx context.Context, conn *websocket.Conn) error {
	if c.cfg.Signer == nil {
		return errors.New("falta la llave del equipo")
	}
	next := func(want string) (Incoming, error) {
		for {
			_, msg, err := conn.Read(ctx)
			if err != nil {
				return Incoming{}, err
			}
			var in Incoming
			if json.Unmarshal(msg, &in) != nil {
				continue
			}
			switch in.Type {
			case want:
				return in, nil
			case "error":
				return Incoming{}, serverSaid{errors.New(in.Error)}
			}
		}
	}
	write := func(v any) error {
		b, _ := json.Marshal(v)
		return conn.Write(ctx, websocket.MessageText, b)
	}
	if err := write(map[string]any{"action": "auth"}); err != nil {
		return err
	}
	ch, err := next("challenge")
	if err != nil {
		return err
	}
	var b64 string
	if err := json.Unmarshal(ch.Data, &b64); err != nil {
		return err
	}
	nonce, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return err
	}
	sig, err := SignWithKey(c.cfg.Signer, AuthPayload(c.cfg.Device, nonce))
	if err != nil {
		return err
	}
	if err := write(map[string]any{"action": "prove", "sig": sig}); err != nil {
		return err
	}
	_, err = next("ready")
	return err
}

// session conecta, lee hasta que se corta y devuelve el motivo.
func (c *Client) session() error {
	log := logx.For(logx.StageSignaling)
	dialCtx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	defer cancel()
	h := http.Header{HeaderDevice: {c.cfg.Device}}
	if c.cfg.Token != "" {
		h.Set(HeaderAuth, "Bearer "+c.cfg.Token)
	}
	if c.cfg.Role != "" {
		h.Set(HeaderRole, c.cfg.Role)
	}
	conn, resp, err := websocket.Dial(dialCtx, c.cfg.URL, &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			return errRejected{fmt.Errorf("la señalización rechazó a este equipo (%d): no está inscrito, fue quitado de la cuenta o su token es inválido", resp.StatusCode)}
		}
		return err
	}
	defer conn.CloseNow()
	if c.cfg.Token == "" {
		if err := c.prove(dialCtx, conn); err != nil {
			// Solo es un rechazo si el servidor lo dijo. Un corte de red a mitad de la
			// prueba es un fallo pasajero: se reintenta, sin marcar al equipo como rechazado.
			var said serverSaid
			if errors.As(err, &said) {
				return errRejected{fmt.Errorf("la señalización no aceptó la llave de este equipo: %w", err)}
			}
			return fmt.Errorf("se cortó la conexión mientras este equipo se identificaba: %w", err)
		}
	}

	c.mu.Lock()
	c.conn = conn
	close(c.ready)
	// Conectó: un rechazo anterior (p. ej. antes de inscribirse de nuevo) queda atrás.
	select {
	case <-c.rejected:
		c.rejected, c.rejectErr = make(chan struct{}), nil
	default:
	}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.conn = nil
		c.ready = make(chan struct{})
		c.mu.Unlock()
	}()
	log.Info("conectado a la señalización", "device", c.cfg.Device)
	c.state("connected")

	pingCtx, stopPing := context.WithCancel(c.ctx)
	defer stopPing()
	go func() {
		t := time.NewTicker(PingInterval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if err := c.send(map[string]any{"action": "ping"}); err != nil {
					log.Debug("ping falló", "err", err)
				}
			case <-pingCtx.Done():
				return
			}
		}
	}()

	for {
		_, msg, err := conn.Read(c.ctx)
		if err != nil {
			return err
		}
		var in Incoming
		if err := json.Unmarshal(msg, &in); err != nil {
			log.Warn("mensaje ilegible de la señalización", "err", err)
			continue
		}
		switch in.Type {
		case "pong":
			log.Debug("pong de la señalización")
		case "error":
			log.Warn("la señalización respondió con error", "error", in.Error)
		}
		if c.cfg.OnMessage != nil {
			c.cfg.OnMessage(in)
		}
	}
}
