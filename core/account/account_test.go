package account

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

type mailbox struct {
	mu    sync.Mutex
	mails []string // texto plano de cada correo
}

func (m *mailbox) Send(_ context.Context, to, subject, html, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mails = append(m.mails, to+"|"+subject+"|"+text)
	return nil
}

var tokenRe = regexp.MustCompile(`token=([0-9a-f]+)`)

func (m *mailbox) lastToken(t *testing.T) string {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.mails) == 0 {
		t.Fatal("no se envió ningún correo")
	}
	g := tokenRe.FindStringSubmatch(m.mails[len(m.mails)-1])
	if g == nil {
		t.Fatalf("el correo no trae enlace: %s", m.mails[len(m.mails)-1])
	}
	return g[1]
}

func newKey(t *testing.T) (ssh.Signer, string) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))
}

type env struct {
	t     *testing.T
	svc   *Service
	mail  *mailbox
	url   string
	store *MemStore
}

func newEnv(t *testing.T) *env {
	ca, _ := newKey(t)
	mail := &mailbox{}
	store := NewMemStore(signaling.NewMemStore())
	ts := httptest.NewServer(nil)
	svc := &Service{Store: store, Mailer: mail, CA: ca, BaseURL: ts.URL, SignalingURL: "ws://señalizacion.test"}
	ts.Config.Handler = svc.Handler()
	t.Cleanup(ts.Close)
	return &env{t: t, svc: svc, mail: mail, url: ts.URL, store: store}
}

// browser es un cliente con sus propias cookies.
func (e *env) browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func (e *env) call(c *http.Client, method, path string, in any, sign func(*http.Request, []byte)) (int, map[string]any) {
	e.t.Helper()
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	r, _ := http.NewRequest(method, e.url+path, bytes.NewReader(body))
	if sign != nil {
		sign(r, body)
	}
	resp, err := c.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (e *env) ok(c *http.Client, method, path string, in any) map[string]any {
	e.t.Helper()
	status, out := e.call(c, method, path, in, nil)
	if status != 200 {
		e.t.Fatalf("%s %s → %d %v", method, path, status, out)
	}
	return out
}

func (e *env) signup(c *http.Client, email string) {
	e.t.Helper()
	e.ok(c, "POST", "/api/auth/register", map[string]string{"email": email, "name": "Ana", "password": "contraseña-larga"})
	e.ok(c, "POST", "/api/auth/verify", map[string]string{"token": e.mail.lastToken(e.t)})
}

func TestAccountLifecycle(t *testing.T) {
	e := newEnv(t)
	b := e.browser()

	if status, _ := e.call(b, "GET", "/api/auth/me", nil, nil); status != 401 {
		t.Fatalf("sin sesión, me → %d", status)
	}
	e.ok(b, "POST", "/api/auth/register", map[string]string{"email": "Ana@Example.com", "name": "Ana", "password": "contraseña-larga"})
	// Sin verificar no entra.
	if status, out := e.call(b, "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "contraseña-larga"}, nil); status != 403 {
		t.Fatalf("login sin verificar → %d %v", status, out)
	}
	token := e.mail.lastToken(t)
	e.ok(b, "POST", "/api/auth/verify", map[string]string{"token": token})
	if me := e.ok(b, "GET", "/api/auth/me", nil); me["account"].(map[string]any)["email"] != "ana@example.com" {
		t.Fatalf("me = %v", me)
	}
	// El enlace de verificación sirve una sola vez.
	if status, _ := e.call(e.browser(), "POST", "/api/auth/verify", map[string]string{"token": token}, nil); status != 400 {
		t.Fatalf("token reutilizado → %d", status)
	}

	e.ok(b, "POST", "/api/auth/logout", nil)
	if status, _ := e.call(b, "GET", "/api/auth/me", nil, nil); status != 401 {
		t.Fatalf("tras logout, me → %d", status)
	}
	if status, _ := e.call(b, "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "otra-cosa-mala"}, nil); status != 401 {
		t.Fatalf("contraseña mala → %d", status)
	}

	// Recuperación: responde igual exista o no, y solo envía correo si existe.
	antes := len(e.mail.mails)
	e.ok(b, "POST", "/api/auth/forgot-password", map[string]string{"email": "nadie@example.com"})
	if len(e.mail.mails) != antes {
		t.Fatal("se envió correo a una cuenta que no existe")
	}
	e.ok(b, "POST", "/api/auth/forgot-password", map[string]string{"email": "ana@example.com"})
	reset := e.mail.lastToken(t)
	e.ok(b, "POST", "/api/auth/reset-password", map[string]string{"token": reset, "new_password": "nueva-contraseña"})
	if status, _ := e.call(b, "POST", "/api/auth/reset-password", map[string]string{"token": reset, "new_password": "otra-más-larga"}, nil); status != 400 {
		t.Fatalf("token de reset reutilizado → %d", status)
	}
	if status, _ := e.call(b, "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "contraseña-larga"}, nil); status != 401 {
		t.Fatalf("la contraseña vieja sigue sirviendo → %d", status)
	}
	e.ok(b, "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "nueva-contraseña"})
}

func TestEnrollApproveAndRevoke(t *testing.T) {
	e := newEnv(t)
	owner := e.browser()
	e.signup(owner, "ana@example.com")
	signer, pub := newKey(t)

	// El equipo nuevo, sin sesión.
	pc := &http.Client{}
	codes := e.ok(pc, "POST", "/api/enroll/start", map[string]string{"name": "Legion de Ana", "kind": "pc", "pubkey": pub})
	deviceCode, userCode := codes["device_code"].(string), codes["user_code"].(string)
	if !strings.HasSuffix(codes["verify_url_complete"].(string), "?code="+userCode) {
		t.Fatalf("códigos incompletos: %v", codes)
	}
	if st := e.ok(pc, "POST", "/api/enroll/poll", map[string]string{"device_code": deviceCode}); st["state"] != StatePending {
		t.Fatalf("estado = %v", st)
	}
	// Sin sesión no se puede ver ni aprobar.
	if status, _ := e.call(pc, "POST", "/api/enroll/approve", map[string]string{"code": userCode}, nil); status != 401 {
		t.Fatalf("aprobar sin sesión → %d", status)
	}
	// El dueño ve qué equipo hay detrás del código (aunque lo escriba a su manera).
	look := e.ok(owner, "GET", "/api/enroll/lookup?code="+strings.ToLower(strings.ReplaceAll(userCode, "-", "")), nil)
	if look["name"] != "legion-de-ana" || look["fingerprint"] == "" {
		t.Fatalf("lookup = %v", look)
	}
	e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": userCode})

	res := e.ok(pc, "POST", "/api/enroll/poll", map[string]string{"device_code": deviceCode})
	if res["state"] != StateApproved || res["device"] != "legion-de-ana" || res["signaling_url"] == "" {
		t.Fatalf("poll = %v", res)
	}
	// El certificado es de ESA llave, firmado por la cuenta y para esa cuenta.
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(res["cert"].(string)))
	if err != nil {
		t.Fatal(err)
	}
	cert := k.(*ssh.Certificate)
	checker := &ssh.CertChecker{IsUserAuthority: func(a ssh.PublicKey) bool {
		return bytes.Equal(a.Marshal(), e.svc.CA.PublicKey().Marshal())
	}}
	account := res["account"].(string)
	if err := checker.CheckCert(account, cert); err != nil {
		t.Fatalf("certificado inválido: %v", err)
	}
	if !bytes.Equal(cert.Key.Marshal(), signer.PublicKey().Marshal()) || cert.KeyId != account+"/legion-de-ana" {
		t.Fatalf("el certificado no es de este equipo: %s", cert.KeyId)
	}
	// El código ya se usó.
	if status, _ := e.call(owner, "POST", "/api/enroll/approve", map[string]string{"code": userCode}, nil); status != 404 {
		t.Fatalf("código reutilizado → %d", status)
	}

	// El equipo ya puede hablarle a la API firmando con su llave (rda devices, rda approve).
	id := account + "/legion-de-ana"
	sign := func(r *http.Request, body []byte) { SignRequest(r, id, signer, body) }
	status, devs := e.call(pc, "GET", "/api/devices", nil, sign)
	if status != 200 || len(devs["devices"].([]any)) != 1 {
		t.Fatalf("devices firmado → %d %v", status, devs)
	}
	otro, _ := newKey(t)
	if status, _ := e.call(pc, "GET", "/api/devices", nil, func(r *http.Request, b []byte) { SignRequest(r, id, otro, b) }); status != 401 {
		t.Fatalf("firma con otra llave → %d", status)
	}

	// Otra cuenta no ve ni toca ese equipo.
	intruso := e.browser()
	e.signup(intruso, "eve@example.com")
	if d := e.ok(intruso, "GET", "/api/devices", nil); len(d["devices"].([]any)) != 0 {
		t.Fatalf("otra cuenta ve equipos ajenos: %v", d)
	}
	if status, _ := e.call(intruso, "POST", "/api/devices/revoke", map[string]string{"name": "legion-de-ana"}, nil); status != 404 {
		t.Fatalf("revocar equipo ajeno → %d", status)
	}

	// Revocar: queda marcado, y su firma deja de servir.
	e.ok(owner, "POST", "/api/devices/revoke", map[string]string{"name": "legion-de-ana"})
	d := e.ok(owner, "GET", "/api/devices", nil)["devices"].([]any)[0].(map[string]any)
	if d["revoked"] != true {
		t.Fatalf("no quedó revocado: %v", d)
	}
	if status, _ := e.call(pc, "GET", "/api/devices", nil, sign); status != 401 {
		t.Fatalf("un equipo revocado sigue entrando a la API → %d", status)
	}
	e.ok(owner, "POST", "/api/devices/remove", map[string]string{"name": "legion-de-ana"})
	if d := e.ok(owner, "GET", "/api/devices", nil); len(d["devices"].([]any)) != 0 {
		t.Fatalf("no se borró: %v", d)
	}
}

func TestEnrollDenyAndNameClash(t *testing.T) {
	e := newEnv(t)
	owner := e.browser()
	e.signup(owner, "ana@example.com")
	pc := &http.Client{}
	_, pub1 := newKey(t)
	_, pub2 := newKey(t)

	a := e.ok(pc, "POST", "/api/enroll/start", map[string]string{"name": "pc", "kind": "pc", "pubkey": pub1})
	e.ok(owner, "POST", "/api/enroll/deny", map[string]string{"code": a["user_code"].(string)})
	if st := e.ok(pc, "POST", "/api/enroll/poll", map[string]string{"device_code": a["device_code"].(string)}); st["state"] != StateDenied {
		t.Fatalf("estado = %v", st)
	}

	b := e.ok(pc, "POST", "/api/enroll/start", map[string]string{"name": "pc", "kind": "pc", "pubkey": pub1})
	e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": b["user_code"].(string)})
	// Otro equipo (otra llave) con el mismo nombre no pisa al primero.
	c := e.ok(pc, "POST", "/api/enroll/start", map[string]string{"name": "pc", "kind": "pc", "pubkey": pub2})
	if status, out := e.call(owner, "POST", "/api/enroll/approve", map[string]string{"code": c["user_code"].(string)}, nil); status != 409 {
		t.Fatalf("nombre repetido → %d %v", status, out)
	}
	// Un código cualquiera no existe.
	if status, _ := e.call(owner, "GET", "/api/enroll/lookup?code=ZZZ-ZZZ", nil, nil); status != 404 {
		t.Fatalf("código inventado → %d", status)
	}
	if st := e.ok(pc, "POST", "/api/enroll/poll", map[string]string{"device_code": "noexiste"}); st["state"] != StateExpired {
		t.Fatalf("device_code inventado = %v", st)
	}
}

func TestCrossOriginPostRejected(t *testing.T) {
	e := newEnv(t)
	status, _ := e.call(&http.Client{}, "POST", "/api/auth/logout", nil, func(r *http.Request, _ []byte) {
		r.Header.Set("Origin", "https://malo.example")
	})
	if status != 403 {
		t.Fatalf("POST desde otro origen → %d", status)
	}
}

// Diez contraseñas malas seguidas y la cuenta deja de aceptar intentos por un rato,
// aunque después venga la correcta.
func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	e.signup(e.browser(), "ana@example.com")
	b := e.browser()
	for i := 0; i < 10; i++ {
		if status, _ := e.call(b, "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "mala-mala-mala"}, nil); status != 401 {
			t.Fatalf("intento %d → %d", i+1, status)
		}
	}
	if status, _ := e.call(b, "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "contraseña-larga"}, nil); status != 429 {
		t.Fatalf("tras 10 fallos → %d, quería 429", status)
	}
}

// Teléfono por QR: el panel muestra un ticket, el teléfono lo usa sin sesión y el
// panel ve el pedido para confirmarlo. El ticket sirve una vez y solo a su cuenta.
func TestEnrollByTicket(t *testing.T) {
	e := newEnv(t)
	owner, intruso := e.browser(), e.browser()
	e.signup(owner, "ana@example.com")
	e.signup(intruso, "eve@example.com")
	_, pub := newKey(t)
	_, pub2 := newKey(t)
	phone := &http.Client{}

	if status, _ := e.call(phone, "POST", "/api/enroll/ticket", nil, nil); status != 401 {
		t.Fatalf("ticket sin sesión → %d", status)
	}
	tk := e.ok(owner, "POST", "/api/enroll/ticket", nil)
	ticket := tk["ticket"].(string)
	if !strings.HasSuffix(tk["url"].(string), "/phone/?ticket="+ticket) {
		t.Fatalf("url del QR = %v", tk["url"])
	}
	if st := e.ok(owner, "GET", "/api/enroll/ticket?ticket="+ticket, nil); st["state"] != "waiting" {
		t.Fatalf("antes de escanear = %v", st)
	}
	// Otra cuenta no puede mirar ese ticket.
	if st := e.ok(intruso, "GET", "/api/enroll/ticket?ticket="+ticket, nil); st["state"] != StateExpired {
		t.Fatalf("otra cuenta ve el ticket: %v", st)
	}

	codes := e.ok(phone, "POST", "/api/enroll/start", map[string]string{"name": "Redmi", "kind": "phone", "pubkey": pub, "ticket": ticket})
	st := e.ok(owner, "GET", "/api/enroll/ticket?ticket="+ticket, nil)
	if st["state"] != "scanned" || st["name"] != "redmi" || st["code"] != codes["user_code"] {
		t.Fatalf("tras escanear = %v", st)
	}
	// Un segundo teléfono con el mismo QR no entra.
	if status, _ := e.call(phone, "POST", "/api/enroll/start", map[string]string{"name": "otro", "kind": "phone", "pubkey": pub2, "ticket": ticket}, nil); status != 400 {
		t.Fatalf("ticket reutilizado → %d", status)
	}
	// Un ticket inventado tampoco.
	if status, _ := e.call(phone, "POST", "/api/enroll/start", map[string]string{"name": "otro", "kind": "phone", "pubkey": pub2, "ticket": "abc"}, nil); status != 400 {
		t.Fatalf("ticket inventado → %d", status)
	}

	e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": st["code"].(string)})
	if res := e.ok(phone, "POST", "/api/enroll/poll", map[string]string{"device_code": codes["device_code"].(string)}); res["state"] != StateApproved || res["device"] != "redmi" {
		t.Fatalf("poll = %v", res)
	}
	// Ya resuelto: el panel deja de mostrarlo.
	if st := e.ok(owner, "GET", "/api/enroll/ticket?ticket="+ticket, nil); st["state"] != StateExpired {
		t.Fatalf("tras aprobar = %v", st)
	}
}
