package signaling

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func newKey(t *testing.T) (ssh.Signer, string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
}

func keyClient(t *testing.T, url, device string, signer ssh.Signer, role string) (*Client, chan Incoming, chan string) {
	t.Helper()
	msgs := make(chan Incoming, 16)
	states := make(chan string, 16)
	c := Start(ClientConfig{URL: url, Device: device, Signer: signer, Role: role,
		OnMessage: func(m Incoming) { msgs <- m },
		OnState:   func(s string) { states <- s },
	})
	t.Cleanup(c.Close)
	return c, msgs, states
}

func waitConn(t *testing.T, c *Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.WaitConnected(ctx); err != nil {
		t.Fatal(err)
	}
}

// Dos equipos de la misma cuenta se autentican firmando el reto, se ven y se hablan;
// uno de otra cuenta y uno heredado no los ven ni los alcanzan.
func TestKeyAuthAndAccountIsolation(t *testing.T) {
	kA, pubA := newKey(t)
	kB, pubB := newKey(t)
	kX, pubX := newKey(t)
	store := NewMemStore(
		Device{Account: "acme", Name: "pc", Kind: KindPC, PubKey: pubA},
		Device{Account: "acme", Name: "laptop", Kind: KindPC, PubKey: pubB},
		Device{Account: "otra", Name: "pc", Kind: KindPC, PubKey: pubX},
		Device{Name: "viejo", Kind: KindPC, TokenHash: HashToken("tok")},
	)
	ts := httptest.NewServer(NewServer(store))
	t.Cleanup(ts.Close)
	url := "ws" + strings.TrimPrefix(ts.URL, "http")

	pc, pcMsgs, _ := keyClient(t, url, "acme/pc", kA, "")
	lap, lapMsgs, _ := keyClient(t, url, "acme/laptop", kB, "")
	otro, otroMsgs, _ := keyClient(t, url, "otra/pc", kX, "")
	viejo, viejoMsgs, _ := client(t, url, "viejo", "tok")
	for _, c := range []*Client{pc, lap, otro, viejo} {
		waitConn(t, c)
	}

	lap.List()
	devs := next(t, lapMsgs, "devices").Devices
	if len(devs) != 2 || devs[0].Name != "laptop" || devs[1].Name != "pc" || !devs[1].Online || devs[1].Key != pubA {
		t.Fatalf("la cuenta acme debía ver sus 2 equipos con su llave: %+v", devs)
	}
	viejo.List()
	if devs := next(t, viejoMsgs, "devices").Devices; len(devs) != 1 || devs[0].Name != "viejo" {
		t.Fatalf("un heredado solo ve heredados: %+v", devs)
	}

	lap.Signal("pc", map[string]string{"hola": "pc"})
	if m := next(t, pcMsgs, "signal"); m.From != "laptop" {
		t.Fatalf("from = %q, quería laptop", m.From)
	}
	// "pc" desde la otra cuenta es SU pc, no el de acme: aquí se habla a sí mismo.
	otro.Signal("laptop", map[string]string{"x": "y"})
	if m := next(t, otroMsgs, "error"); !strings.Contains(m.Error, "no está conectado") {
		t.Fatalf("otra cuenta no debía alcanzar a laptop: %+v", m)
	}
	select {
	case m := <-lapMsgs:
		t.Fatalf("laptop recibió algo de otra cuenta: %+v", m)
	case <-time.After(150 * time.Millisecond):
	}
}

// Con la llave equivocada no hay conexión, y un equipo revocado ni siquiera entra.
func TestKeyAuthRejects(t *testing.T) {
	_, pub := newKey(t)
	wrong, _ := newKey(t)
	good, pubRev := newKey(t)
	store := NewMemStore(
		Device{Account: "acme", Name: "pc", Kind: KindPC, PubKey: pub},
		Device{Account: "acme", Name: "fuera", Kind: KindPC, PubKey: pubRev, Revoked: true},
	)
	ts := httptest.NewServer(NewServer(store))
	t.Cleanup(ts.Close)
	url := "ws" + strings.TrimPrefix(ts.URL, "http")

	for _, tc := range []struct {
		device string
		key    ssh.Signer
	}{{"acme/pc", wrong}, {"acme/fuera", good}, {"acme/noexiste", good}} {
		c, _, states := keyClient(t, url, tc.device, tc.key, "")
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		err := c.WaitConnected(ctx)
		cancel()
		if err == nil {
			t.Fatalf("%s no debía conectar", tc.device)
		}
		rejected := false
		for !rejected {
			select {
			case s := <-states:
				rejected = strings.HasPrefix(s, "disconnected")
			case <-time.After(2 * time.Second):
				t.Fatalf("%s: no se informó el rechazo", tc.device)
			}
		}
		c.Close()
	}
}

// Un cliente (rda ssh) convive con el agente del mismo equipo: no lo desconecta,
// no aparece en la lista y recibe las respuestas en su propio nombre.
func TestClientRoleCoexistsWithAgent(t *testing.T) {
	kA, pubA := newKey(t)
	kB, pubB := newKey(t)
	store := NewMemStore(
		Device{Account: "acme", Name: "pc", Kind: KindPC, PubKey: pubA},
		Device{Account: "acme", Name: "laptop", Kind: KindPC, PubKey: pubB},
	)
	ts := httptest.NewServer(NewServer(store))
	t.Cleanup(ts.Close)
	url := "ws" + strings.TrimPrefix(ts.URL, "http")

	pc, pcMsgs, _ := keyClient(t, url, "acme/pc", kA, "")
	agente, agenteMsgs, _ := keyClient(t, url, "acme/laptop", kB, "")
	cli, cliMsgs, _ := keyClient(t, url, "acme/laptop", kB, RoleClient)
	for _, c := range []*Client{pc, agente, cli} {
		waitConn(t, c)
	}

	cli.Signal("pc", map[string]string{"kind": "offer"})
	offer := next(t, pcMsgs, "signal")
	if !strings.HasPrefix(offer.From, "laptop~") {
		t.Fatalf("from del cliente = %q, quería laptop~…", offer.From)
	}
	pc.Signal(offer.From, map[string]string{"kind": "answer"})
	next(t, cliMsgs, "signal")
	select {
	case m := <-agenteMsgs:
		t.Fatalf("la respuesta le llegó al agente y no al cliente: %+v", m)
	case <-time.After(150 * time.Millisecond):
	}

	pc.List()
	if devs := next(t, pcMsgs, "devices").Devices; len(devs) != 2 || !devs[0].Online {
		t.Fatalf("la lista debía tener 2 equipos, con laptop en línea: %+v", devs)
	}
	// El agente sigue conectado: le llega un mensaje dirigido a "laptop".
	pc.Signal("laptop", map[string]string{"kind": "offer"})
	next(t, agenteMsgs, "signal")
}
