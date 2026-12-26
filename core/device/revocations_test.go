package device

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// Un aviso que llega mientras se consulta la lista de la cuenta no se pierde, aunque la
// respuesta (armada antes) no lo traiga. Y lo que la cuenta ya no lista, se olvida.
func TestSyncKeepsNoticesArrivedMeanwhile(t *testing.T) {
	r := LoadRevocations(t.TempDir())
	r.keys["SHA256:vieja"] = r.keys["SHA256:vieja"] // de una lista anterior (hora cero)

	notice, _ := json.Marshal(signaling.RevokedNotice{Name: "laptop", Key: "SHA256:nueva"})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Mientras el servidor responde, llega el aviso por la señalización.
		if who, ok := r.Notice(signaling.Incoming{Type: "revoked", Data: notice}); !ok || who != "laptop" {
			t.Errorf("aviso mal interpretado: %q %v", who, ok)
		}
		json.NewEncoder(w).Encode(map[string]any{"revoked": []string{"SHA256:otra"}})
	}))
	defer ts.Close()
	signer, _, _, err := Key(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{API: ts.URL, Account: "abc", Device: "pc"}
	if err := r.Sync(context.Background(), &Client{API: ts.URL}, cfg, signer); err != nil {
		t.Fatal(err)
	}
	if !r.Has("SHA256:nueva") {
		t.Fatal("el aviso que llegó durante la consulta se perdió")
	}
	if !r.Has("SHA256:otra") {
		t.Fatal("falta lo que trae la lista de la cuenta")
	}
	if r.Has("SHA256:vieja") {
		t.Fatal("una llave que la cuenta ya no lista debía olvidarse")
	}
	// Un aviso sin llave ("la lista cambió") no corta a nadie.
	refresh, _ := json.Marshal(signaling.RevokedNotice{Name: "laptop"})
	if who, ok := r.Notice(signaling.Incoming{Type: "revoked", Data: refresh}); !ok || who != "" {
		t.Fatalf("un aviso de refresco no debe cortar sesiones: %q %v", who, ok)
	}
}
