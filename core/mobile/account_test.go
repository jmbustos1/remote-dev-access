package mobile

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/account"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

type lastMail struct{ text string }

func (m *lastMail) Send(_ context.Context, _, _, _, text string) error { m.text = text; return nil }

// El teléfono entra con correo y contraseña y queda inscrito, con su certificado; con
// la contraseña mala, no.
func TestLoginAndEnroll(t *testing.T) {
	_, caKey, _ := ed25519.GenerateKey(rand.Reader)
	ca, _ := ssh.NewSignerFromKey(caKey)
	mail := &lastMail{}
	devices := signaling.NewMemStore()
	ts := httptest.NewServer(nil)
	defer ts.Close()
	svc := &account.Service{Store: account.NewMemStore(devices), Mailer: mail, CA: ca, BaseURL: ts.URL, SignalingURL: "ws://x/ws"}
	ts.Config.Handler = svc.Handler()
	ctx := context.Background()
	if err := svc.Register(ctx, "ana@example.com", "Ana", "contraseña-larga", "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Verify(ctx, regexp.MustCompile(`token=([0-9a-f]+)`).FindStringSubmatch(mail.text)[1], "contraseña-larga"); err != nil {
		t.Fatal(err)
	}
	key, err := GenerateSSHKey("")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := LoginAndEnroll(ts.URL, "ana@example.com", "mala-mala-mala", "redmi", key.PublicKey); err == nil {
		t.Fatal("entró con la contraseña mala")
	}
	e, err := LoginAndEnroll(ts.URL, "ana@example.com", "contraseña-larga", "Redmi Note", key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if e.Device != "redmi-note" || e.AccountEmail != "ana@example.com" || !strings.HasPrefix(e.Cert, "ssh-ed25519-cert") || e.SignalingURL == "" {
		t.Fatalf("inscripción incompleta: %+v", e)
	}
	d, err := devices.Device(ctx, signaling.DeviceID(e.Account, e.Device))
	if err != nil || d.Kind != signaling.KindPhone {
		t.Fatalf("el teléfono no quedó en la cuenta: %+v %v", d, err)
	}
}
