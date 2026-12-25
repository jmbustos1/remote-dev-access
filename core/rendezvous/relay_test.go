package rendezvous

import (
	"context"
	"testing"
	"time"

	"github.com/jmbustos1/remote-dev-access/core/punch"
	"github.com/jmbustos1/remote-dev-access/core/relay"
)

// Los dos lados con NAT simétrico: no existe camino directo (ver
// TestBothSymmetricFailsWithReason). Con relay, conecta, y los datos de la
// sesión cruzan de ida y vuelta por él.
func TestBothSymmetricConnectThroughRelay(t *testing.T) {
	srv := &relay.Server{Secret: []byte("secreto-de-prueba-del-relay")}
	d := simPairRelay(t, otraSym, oficina, srv)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	msgs := make(chan string, 16)
	start := time.Now()
	s, err := d.Connect(ctx, "pc-casa", func(e punch.Event) {
		if e.Kind == punch.EvMessage {
			msgs <- e.Text
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.Relayed() {
		t.Error("conectó, pero no por el relay")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("tardó %s: con los dos simétricos el relay se pide de inmediato", took)
	}

	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := s.Send("hola"); err != nil {
			t.Fatal(err)
		}
		select {
		case m := <-msgs:
			if m != "eco: hola" {
				t.Errorf("respuesta = %q", m)
			}
			if n, pk, _, _ := srv.Stats(); n != 1 || pk == 0 {
				t.Errorf("relay: %d sesiones, %d paquetes reenviados", n, pk)
			}
			return
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("no llegó el eco por el relay")
		}
	}
}

// Con relay disponible, una red donde lo directo funciona NO lo usa.
func TestDirectPathDoesNotUseRelay(t *testing.T) {
	srv := &relay.Server{Secret: []byte("secreto-de-prueba-del-relay")}
	d := simPairRelay(t, casa, oficina, srv) // el camino iterativo conecta directo
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Connect(ctx, "pc-casa", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Relayed() {
		t.Error("usó el relay teniendo camino directo")
	}
	if n, _, _, _ := srv.Stats(); n != 0 {
		t.Errorf("el relay tiene %d sesiones; no debió usarse", n)
	}
}
