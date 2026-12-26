package account

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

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
	// El enlace pide la contraseña del registro y deja la sesión iniciada.
	e.ok(c, "POST", "/api/auth/verify", map[string]string{"token": e.mail.lastToken(e.t), "password": "contraseña-larga"})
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
	// Abrir el enlace no hace nada sin la contraseña (ni confirma ni inicia sesión).
	if status, _ := e.call(b, "POST", "/api/auth/verify", map[string]string{"token": token}, nil); status != 401 {
		t.Fatalf("verificar sin contraseña → %d", status)
	}
	if status, _ := e.call(b, "GET", "/api/auth/me", nil, nil); status != 401 {
		t.Fatalf("abrir el enlace inició sesión: me → %d", status)
	}
	e.ok(b, "POST", "/api/auth/verify", map[string]string{"token": token, "password": "contraseña-larga"})
	if me := e.ok(b, "GET", "/api/auth/me", nil); me["account"].(map[string]any)["email"] != "ana@example.com" {
		t.Fatalf("me = %v", me)
	}
	// El enlace de verificación sirve una sola vez.
	if status, _ := e.call(e.browser(), "POST", "/api/auth/verify", map[string]string{"token": token, "password": "contraseña-larga"}, nil); status != 400 {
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
	if status, _ := e.call(pc, "GET", "/api/devices", nil, sign); status != 410 {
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
	// Otro equipo (otra llave) con el mismo nombre no pisa al primero: entra como "pc-2".
	c := e.ok(pc, "POST", "/api/enroll/start", map[string]string{"name": "pc", "kind": "pc", "pubkey": pub2})
	if out := e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": c["user_code"].(string)}); out["device"] != "pc-2" {
		t.Fatalf("nombre repetido → %v, quería pc-2", out)
	}
	if res := e.ok(pc, "POST", "/api/enroll/poll", map[string]string{"device_code": c["device_code"].(string)}); res["device"] != "pc-2" {
		t.Fatalf("el equipo no se enteró de su nombre: %v", res)
	}
	if d := e.ok(owner, "GET", "/api/devices", nil)["devices"].([]any); len(d) != 2 {
		t.Fatalf("debían quedar los dos equipos: %v", d)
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
		t.Fatalf("tras 10 intentos → %d, quería 429", status)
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

// Alguien registra el correo de Ana. A Ana le llegan dos correos iguales; abra el que
// abra, la cuenta queda con SU contraseña o no queda verificada: nunca con la del otro.
func TestReRegisterCannotHijack(t *testing.T) {
	for _, anaAbre := range []string{"el suyo", "el del atacante"} {
		t.Run("Ana abre "+anaAbre, func(t *testing.T) {
			e := newEnv(t)
			ana, atacante := e.browser(), e.browser()
			e.ok(ana, "POST", "/api/auth/register", map[string]string{"email": "ana@example.com", "name": "Ana", "password": "la-clave-de-ana"})
			enlaceAna := e.mail.lastToken(t)
			e.ok(atacante, "POST", "/api/auth/register", map[string]string{"email": "ana@example.com", "name": "X", "password": "la-del-atacante"})
			enlaceAtacante := e.mail.lastToken(t) // llega al correo de Ana, no al atacante

			if anaAbre == "el del atacante" {
				// Ana escribe SU contraseña en el enlace del otro: no calza, y no pasa nada.
				if status, _ := e.call(ana, "POST", "/api/auth/verify", map[string]string{"token": enlaceAtacante, "password": "la-clave-de-ana"}, nil); status != 401 {
					t.Fatalf("el enlace del atacante aceptó la contraseña de Ana → %d", status)
				}
				if status, _ := e.call(atacante, "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "la-del-atacante"}, nil); status == 200 {
					t.Fatal("el atacante entró a la cuenta")
				}
			}
			e.ok(ana, "POST", "/api/auth/verify", map[string]string{"token": enlaceAna, "password": "la-clave-de-ana"})
			if status, _ := e.call(atacante, "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "la-del-atacante"}, nil); status != 401 {
				t.Fatalf("el atacante entró con su contraseña → %d", status)
			}
			// El otro enlace queda sin efecto una vez verificada la cuenta, incluso con su contraseña.
			if status, _ := e.call(atacante, "POST", "/api/auth/verify", map[string]string{"token": enlaceAtacante, "password": "la-del-atacante"}, nil); status != 400 {
				t.Fatalf("un segundo enlace cambió la cuenta ya verificada → %d", status)
			}
			e.ok(e.browser(), "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "la-clave-de-ana"})
		})
	}
}

// Una contraseña más larga de lo que admite el cifrado se rechaza con un mensaje claro,
// y en la recuperación no gasta el enlace.
func TestLongPasswordRejectedCleanly(t *testing.T) {
	e := newEnv(t)
	b := e.browser()
	larga := strings.Repeat("ñ", 40) // 80 bytes
	if status, _ := e.call(b, "POST", "/api/auth/register", map[string]string{"email": "ana@example.com", "name": "Ana", "password": larga}, nil); status != 400 {
		t.Fatalf("registro con contraseña de 80 bytes → %d", status)
	}
	e.signup(b, "ana@example.com")
	e.ok(b, "POST", "/api/auth/forgot-password", map[string]string{"email": "ana@example.com"})
	enlace := e.mail.lastToken(t)
	if status, _ := e.call(b, "POST", "/api/auth/reset-password", map[string]string{"token": enlace, "new_password": larga}, nil); status != 400 {
		t.Fatalf("reset con contraseña de 80 bytes → %d", status)
	}
	e.ok(b, "POST", "/api/auth/reset-password", map[string]string{"token": enlace, "new_password": "una-que-si-sirve"})
}

// Cambiar la contraseña saca a quien ya estaba dentro y anula los enlaces anteriores.
func TestResetClosesSessionsAndOldLinks(t *testing.T) {
	e := newEnv(t)
	intruso := e.browser()
	e.signup(intruso, "ana@example.com") // una sesión abierta antes del cambio
	e.ok(intruso, "POST", "/api/auth/forgot-password", map[string]string{"email": "ana@example.com"})
	viejo := e.mail.lastToken(t)
	e.ok(intruso, "POST", "/api/auth/forgot-password", map[string]string{"email": "ana@example.com"})
	nuevo := e.mail.lastToken(t)

	e.ok(e.browser(), "POST", "/api/auth/reset-password", map[string]string{"token": nuevo, "new_password": "contraseña-nueva"})
	if status, _ := e.call(intruso, "GET", "/api/auth/me", nil, nil); status != 401 {
		t.Fatalf("la sesión anterior sobrevivió al cambio de contraseña → %d", status)
	}
	if status, _ := e.call(e.browser(), "POST", "/api/auth/reset-password", map[string]string{"token": viejo, "new_password": "otra-distinta-1"}, nil); status != 400 {
		t.Fatalf("un enlace de recuperación anterior siguió sirviendo → %d", status)
	}
	e.ok(e.browser(), "POST", "/api/auth/login", map[string]string{"email": "ana@example.com", "password": "contraseña-nueva"})
}

// El certificado vence y el equipo lo renueva solo; revocado o quitado, ya no puede, y
// su llave aparece en la lista que consultan los demás equipos.
func TestCertRenewalAndRevocationFeed(t *testing.T) {
	e := newEnv(t)
	owner := e.browser()
	e.signup(owner, "ana@example.com")
	var avisos []string
	e.svc.OnRevoke = func(_ context.Context, _, name, key string) { avisos = append(avisos, name+" "+key) }
	enroll := func(name string) (ssh.Signer, string, string) {
		signer, pub := newKey(t)
		c := e.ok(&http.Client{}, "POST", "/api/enroll/start", map[string]string{"name": name, "kind": "pc", "pubkey": pub})
		e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": c["user_code"].(string)})
		res := e.ok(&http.Client{}, "POST", "/api/enroll/poll", map[string]string{"device_code": c["device_code"].(string)})
		return signer, res["account"].(string) + "/" + name, res["cert"].(string)
	}
	laptop, laptopID, cert := enroll("laptop")
	pc, pcID, _ := enroll("pc")
	signed := func(signer ssh.Signer, id string) func(*http.Request, []byte) {
		return func(r *http.Request, b []byte) { SignRequest(r, id, signer, b) }
	}

	k, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(cert))
	if left := time.Until(time.Unix(int64(k.(*ssh.Certificate).ValidBefore), 0)); left > CertTTL || left < CertTTL-time.Hour {
		t.Fatalf("el certificado debía valer ~%v, vale %v", CertTTL, left)
	}
	status, out := e.call(&http.Client{}, "POST", "/api/devices/cert", nil, signed(laptop, laptopID))
	if status != 200 || !strings.HasPrefix(out["cert"].(string), "ssh-ed25519-cert") {
		t.Fatalf("renovar → %d %v", status, out)
	}
	// Con la sesión del panel no hay equipo que renovar.
	if status, _ := e.call(owner, "POST", "/api/devices/cert", nil, nil); status != 403 {
		t.Fatalf("renovar sin ser un equipo → %d", status)
	}

	avisos = nil // las aprobaciones de arriba también avisan (que la lista pudo cambiar)
	e.ok(owner, "POST", "/api/devices/revoke", map[string]string{"name": "laptop"})
	if len(avisos) != 1 || !strings.HasPrefix(avisos[0], "laptop SHA256:") {
		t.Fatalf("no se avisó la revocación: %v", avisos)
	}
	if status, _ := e.call(&http.Client{}, "POST", "/api/devices/cert", nil, signed(laptop, laptopID)); status != 410 {
		t.Fatalf("un equipo revocado renovó su certificado → %d", status)
	}
	status, feed := e.call(&http.Client{}, "GET", "/api/devices/revoked", nil, signed(pc, pcID))
	if status != 200 || len(feed["revoked"].([]any)) != 1 || feed["revoked"].([]any)[0] != strings.TrimPrefix(avisos[0], "laptop ") {
		t.Fatalf("lista de revocados = %d %v", status, feed)
	}

	// Quitado: desaparece del panel, pero su llave sigue en la lista de revocados; y el
	// nombre queda libre para un equipo nuevo, SIN que eso le devuelva validez a la llave vieja.
	e.ok(owner, "POST", "/api/devices/remove", map[string]string{"name": "laptop"})
	if d := e.ok(owner, "GET", "/api/devices", nil)["devices"].([]any); len(d) != 1 {
		t.Fatalf("el equipo quitado sigue en el panel: %v", d)
	}
	revocadas := func() []any {
		_, feed := e.call(&http.Client{}, "GET", "/api/devices/revoked", nil, signed(pc, pcID))
		return feed["revoked"].([]any)
	}
	if len(revocadas()) != 1 {
		t.Fatalf("la llave del equipo quitado dejó de estar revocada: %v", revocadas())
	}
	if _, id, _ := enroll("laptop"); !strings.HasSuffix(id, "/laptop") {
		t.Fatalf("el nombre de un equipo quitado no quedó libre: %s", id)
	}
	if len(revocadas()) != 1 {
		t.Fatalf("reusar el nombre borró la llave vieja de los revocados: %v", revocadas())
	}

	// El mismo equipo (misma llave) que el dueño vuelve a aprobar: su llave vuelve a valer.
	pub := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(laptop.PublicKey())))
	c := e.ok(&http.Client{}, "POST", "/api/enroll/start", map[string]string{"name": "laptop-viejo", "kind": "pc", "pubkey": pub})
	antes := len(avisos)
	e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": c["user_code"].(string)})
	if len(revocadas()) != 0 {
		t.Fatalf("la llave que el dueño volvió a aprobar sigue revocada: %v", revocadas())
	}
	if len(avisos) != antes+1 || !strings.HasSuffix(avisos[len(avisos)-1], " ") {
		t.Fatalf("no se avisó a los equipos que la lista cambió: %v", avisos[antes:])
	}
}

type failingDrop struct {
	*MemStore
	fails int
}

func (f *failingDrop) DropConnections(ctx context.Context, id string) error {
	if f.fails > 0 {
		f.fails--
		return errors.New("fallo pasajero")
	}
	return f.MemStore.DropConnections(ctx, id)
}

// Si quitar un equipo falla a medias, igual queda revocado y avisado, y se puede reintentar.
func TestRemoveCanBeRetried(t *testing.T) {
	e := newEnv(t)
	owner := e.browser()
	e.signup(owner, "ana@example.com")
	_, pub := newKey(t)
	c := e.ok(&http.Client{}, "POST", "/api/enroll/start", map[string]string{"name": "pc", "kind": "pc", "pubkey": pub})
	e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": c["user_code"].(string)})
	avisos := 0
	e.svc.OnRevoke = func(context.Context, string, string, string) { avisos++ }
	e.svc.Store = &failingDrop{MemStore: e.store, fails: 1}

	if status, _ := e.call(owner, "POST", "/api/devices/remove", map[string]string{"name": "pc"}, nil); status != 500 {
		t.Fatalf("el primer intento debía fallar → %d", status)
	}
	if avisos != 1 {
		t.Fatalf("aunque falló el corte, los equipos debían enterarse: avisos=%d", avisos)
	}
	d := e.ok(owner, "GET", "/api/devices", nil)["devices"].([]any)
	if len(d) != 1 || d[0].(map[string]any)["revoked"] != true {
		t.Fatalf("tras el fallo debía seguir en la lista, revocado: %v", d)
	}
	e.ok(owner, "POST", "/api/devices/remove", map[string]string{"name": "pc"})
	if d := e.ok(owner, "GET", "/api/devices", nil)["devices"].([]any); len(d) != 0 {
		t.Fatalf("el reintento no lo quitó: %v", d)
	}
}

// La identidad de un equipo es su llave: inscribirlo de nuevo con otro nombre lo
// renombra, no lo duplica. Y dejar fuera "un equipo" deja fuera su llave: no puede
// renovar su certificado ni aprobar otros equipos, se llame como se llame.
func TestOneKeyOneDevice(t *testing.T) {
	e := newEnv(t)
	owner := e.browser()
	e.signup(owner, "ana@example.com")
	signer, pub := newKey(t)
	enroll := func(name string) string {
		c := e.ok(&http.Client{}, "POST", "/api/enroll/start", map[string]string{"name": name, "kind": "pc", "pubkey": pub})
		e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": c["user_code"].(string)})
		res := e.ok(&http.Client{}, "POST", "/api/enroll/poll", map[string]string{"device_code": c["device_code"].(string)})
		return res["account"].(string)
	}
	names := func() []string {
		var out []string
		for _, d := range e.ok(owner, "GET", "/api/devices", nil)["devices"].([]any) {
			out = append(out, d.(map[string]any)["name"].(string))
		}
		return out
	}
	account := enroll("viejo")
	enroll("nuevo") // la misma llave, con otro nombre (rda login -force -name nuevo)
	if got := names(); len(got) != 1 || got[0] != "nuevo" {
		t.Fatalf("la misma llave debía quedar una sola vez, como \"nuevo\": %v", got)
	}
	as := func(name string) func(*http.Request, []byte) {
		return func(r *http.Request, b []byte) { SignRequest(r, account+"/"+name, signer, b) }
	}
	// El nombre viejo ya no existe: no sirve para firmar pedidos.
	if status, _ := e.call(&http.Client{}, "POST", "/api/devices/cert", nil, as("viejo")); status != 410 {
		t.Fatalf("el nombre anterior siguió sirviendo → %d", status)
	}
	if status, _ := e.call(&http.Client{}, "POST", "/api/devices/cert", nil, as("nuevo")); status != 200 {
		t.Fatalf("el equipo vigente no pudo renovar → %d", status)
	}

	// Datos de antes del cambio: la misma llave quedó con dos nombres. Quitar uno deja fuera a los dos.
	e.store.PutDevice(context.Background(), signaling.Device{Account: account, Name: "duplicado", Kind: "pc", PubKey: pub}, true)
	e.ok(owner, "POST", "/api/devices/remove", map[string]string{"name": "duplicado"})
	if got := names(); len(got) != 0 {
		t.Fatalf("quitar una entrada debía quitar todas las de esa llave: %v", got)
	}
	_, otra := newKey(t)
	c := e.ok(&http.Client{}, "POST", "/api/enroll/start", map[string]string{"name": "intruso", "kind": "pc", "pubkey": otra})
	for _, name := range []string{"nuevo", "duplicado"} {
		if status, _ := e.call(&http.Client{}, "POST", "/api/devices/cert", nil, as(name)); status != 410 {
			t.Fatalf("la llave quitada renovó su certificado como %q → %d", name, status)
		}
		if status, _ := e.call(&http.Client{}, "POST", "/api/enroll/approve", map[string]string{"code": c["user_code"].(string)}, as(name)); status != 410 {
			t.Fatalf("la llave quitada aprobó otro equipo como %q → %d", name, status)
		}
	}
}

// Un pedido que vino del QR de una cuenta solo lo ve y lo aprueba esa cuenta, aunque
// otra persona con sesión alcance a ver el código.
func TestTicketEnrollmentBelongsToItsAccount(t *testing.T) {
	e := newEnv(t)
	owner, otra := e.browser(), e.browser()
	e.signup(owner, "ana@example.com")
	e.signup(otra, "eve@example.com")
	_, pub := newKey(t)
	ticket := e.ok(owner, "POST", "/api/enroll/ticket", nil)["ticket"].(string)
	c := e.ok(&http.Client{}, "POST", "/api/enroll/start", map[string]string{"name": "redmi", "kind": "phone", "pubkey": pub, "ticket": ticket})
	code := c["user_code"].(string)

	if status, _ := e.call(otra, "GET", "/api/enroll/lookup?code="+code, nil, nil); status != 404 {
		t.Fatalf("otra cuenta pudo ver el pedido del QR → %d", status)
	}
	if status, _ := e.call(otra, "POST", "/api/enroll/approve", map[string]string{"code": code}, nil); status != 404 {
		t.Fatalf("otra cuenta aprobó el pedido del QR → %d", status)
	}
	if st := e.ok(&http.Client{}, "POST", "/api/enroll/poll", map[string]string{"device_code": c["device_code"].(string)}); st["state"] != StatePending {
		t.Fatalf("el pedido cambió de estado: %v", st)
	}
	e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": code})
}

type failingDelete struct {
	*MemStore
	fails int
}

func (f *failingDelete) DeleteDevice(ctx context.Context, id string) error {
	if f.fails > 0 {
		f.fails--
		return errors.New("fallo pasajero")
	}
	return f.MemStore.DeleteDevice(ctx, id)
}

// Renombrar (la misma llave, otro nombre) crea la entrada nueva antes de borrar la vieja:
// si falla a mitad, el equipo no desaparece de la cuenta, y aprobar de nuevo lo ordena.
func TestRenameNeverLosesTheDevice(t *testing.T) {
	e := newEnv(t)
	owner := e.browser()
	e.signup(owner, "ana@example.com")
	_, pub := newKey(t)
	start := func(name string) string {
		return e.ok(&http.Client{}, "POST", "/api/enroll/start", map[string]string{"name": name, "kind": "pc", "pubkey": pub})["user_code"].(string)
	}
	e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": start("viejo")})
	code := start("nuevo")
	e.svc.Store = &failingDelete{MemStore: e.store, fails: 1}
	if status, _ := e.call(owner, "POST", "/api/enroll/approve", map[string]string{"code": code}, nil); status != 500 {
		t.Fatalf("el primer intento debía fallar → %d", status)
	}
	if d := e.ok(owner, "GET", "/api/devices", nil)["devices"].([]any); len(d) == 0 {
		t.Fatal("el equipo desapareció de la cuenta: ya no se podría revocar")
	}
	e.ok(owner, "POST", "/api/enroll/approve", map[string]string{"code": code})
	d := e.ok(owner, "GET", "/api/devices", nil)["devices"].([]any)
	if len(d) != 1 || d[0].(map[string]any)["name"] != "nuevo" {
		t.Fatalf("tras reintentar debía quedar una vez, como \"nuevo\": %v", d)
	}
}

// Probar contraseñas bloquea a quien las prueba, no al dueño de la cuenta.
func TestLoginLockoutIsPerOrigin(t *testing.T) {
	e := newEnv(t)
	e.signup(e.browser(), "ana@example.com")
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		e.svc.Login(ctx, "ana@example.com", "no-es-la-clave", "203.0.113.9")
	}
	if _, err := e.svc.Login(ctx, "ana@example.com", "contraseña-larga", "203.0.113.9"); !errors.Is(err, ErrTooMany) {
		t.Fatalf("el origen que probó 10 contraseñas debía quedar bloqueado: %v", err)
	}
	if _, err := e.svc.Login(ctx, "ana@example.com", "contraseña-larga", "198.51.100.7"); err != nil {
		t.Fatalf("la dueña, desde otra red, no pudo entrar: %v", err)
	}
}

// Un correo es una dirección sola: nada de "Nombre <correo>" ni variantes.
func TestEmailMustBeAPlainAddress(t *testing.T) {
	e := newEnv(t)
	for _, bad := range []string{"a<victima@example.com>", "victima@example.com,otra@example.com", "\"x\"@example.com", "a(b)@example.com"} {
		if err := e.svc.Register(context.Background(), bad, "Ana", "contraseña-larga", "203.0.113.9"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q debía rechazarse: %v", bad, err)
		}
	}
	if err := e.svc.Register(context.Background(), "ana+rda@example.com", "Ana", "contraseña-larga", "203.0.113.9"); err != nil {
		t.Errorf("un correo normal con + fue rechazado: %v", err)
	}
}
