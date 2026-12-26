package rendezvous

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jmbustos1/remote-dev-access/core/punch"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// Un cliente con una sesión abierta hacia un equipo que la cuenta ya no tiene la suelta
// al revisar la lista, aunque no haya oído ningún aviso (estaba conectando o sin
// señalización cuando se envió).
func TestDialerDropsSessionToDeviceNoLongerListed(t *testing.T) {
	store := signaling.NewMemStore(
		signaling.Device{Name: "pc-casa", Kind: signaling.KindPC, TokenHash: signaling.HashToken("tok-pc")},
		signaling.Device{Name: "celular", Kind: signaling.KindPhone, TokenHash: signaling.HashToken("tok-cel")},
	)
	ts := httptest.NewServer(signaling.NewServer(store))
	t.Cleanup(ts.Close)
	url := "ws" + strings.TrimPrefix(ts.URL, "http")
	l := Listen(ListenerConfig{
		Signaling:   signaling.ClientConfig{URL: url, Device: "pc-casa", Token: "tok-pc"},
		STUNServers: []string{},
		OnSession:   func(string, *punch.Session) {},
	})
	t.Cleanup(l.Close)
	d := NewDialer(DialerConfig{Signaling: signaling.ClientConfig{URL: url, Device: "celular", Token: "tok-cel"}, STUNServers: []string{}})
	t.Cleanup(d.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var s *punch.Session
	for { // el agente tarda un instante en aparecer en línea
		var err error
		if s, err = d.Connect(ctx, "pc-casa", nil); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer s.Close()

	d.checkActive() // sigue en la lista: la sesión no se toca
	select {
	case <-s.Done():
		t.Fatal("se cerró una sesión hacia un equipo que sigue en la cuenta")
	case <-time.After(200 * time.Millisecond):
	}

	if err := store.DeleteDevice(ctx, "pc-casa"); err != nil {
		t.Fatal(err)
	}
	d.checkActive()
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("la sesión hacia un equipo que ya no está en la cuenta siguió abierta")
	}
}
