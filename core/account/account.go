// Package account es el servicio de cuentas: quién es dueño de qué equipos.
//
// Tres cosas:
//   - Cuentas con correo y contraseña (registro con verificación por correo, inicio de
//     sesión y recuperación de contraseña).
//   - Inscripción de equipos sin copiar nada: el equipo nuevo crea su llave, pide una
//     inscripción y el dueño la aprueba con su sesión (un clic en el navegador del mismo
//     equipo, o un código corto desde otro lado; en los dos casos comprueba que el
//     código de la página sea el que muestra el equipo). Por la red viajan llaves públicas y
//     códigos de 10 minutos; ninguna credencial de larga vida.
//   - Al aprobar, la cuenta firma un certificado SSH para la llave del equipo: los
//     demás equipos de la cuenta lo aceptan sin tener que conocerlo de antes.
//
// Como core/signaling, la lógica no sabe dónde corre: en local usa memoria (`rda
// serve-local`) y en AWS una Lambda con DynamoDB, SES y KMS (accounts/lambda).
// El contrato HTTP está en docs/api-cuentas.md.
package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// Errores que el adaptador HTTP traduce a un estado.
var (
	ErrInvalid     = errors.New("datos inválidos")
	ErrUnauthorize = errors.New("inicia sesión")
	// ErrGone: el pedido lo firmó un equipo que la cuenta no tiene o ya revocó (HTTP 410).
	// Es una respuesta definitiva, distinta de un fallo pasajero: el equipo se cierra.
	ErrGone       = errors.New("este equipo ya no es parte de la cuenta")
	ErrForbidden  = errors.New("no permitido")
	ErrNotFound   = errors.New("no existe")
	ErrExists     = errors.New("ya existe")
	ErrTooMany    = errors.New("demasiados intentos: espera unos minutos")
	ErrUnverified = errors.New("falta verificar el correo: revisa tu bandeja de entrada")
)

// Account es una cuenta.
type Account struct {
	ID       string
	Email    string
	Name     string
	PassHash string
	Verified bool
	Created  int64
	// Epoch sube con cada cambio de contraseña (y al verificar el correo). Las sesiones
	// y los enlaces llevan la época con que se crearon: los de una anterior ya no valen.
	Epoch int64
}

// Estados de una inscripción.
const (
	StatePending  = "pending"
	StateApproved = "approved"
	StateDenied   = "denied"
	StateExpired  = "expired"
)

// Enrollment es un equipo pidiendo entrar a una cuenta.
type Enrollment struct {
	CodeHash string // sha256 del device_code (el código en sí solo lo tiene el equipo)
	UserCode string // el que escribe o confirma el dueño
	Name     string
	Kind     string
	PubKey   string
	State    string
	Account  string // quién la aprobó
	Cert     string
	Expires  int64
	// Owner: si el pedido vino del QR del panel, la cuenta que mostró ese QR. Solo ella
	// puede verlo y aprobarlo. Vacío: pedido con código, lo aprueba quien tenga el código.
	Owner string
}

// Plazos.
const (
	EnrollTTL  = 10 * time.Minute
	VerifyTTL  = 24 * time.Hour
	ResetTTL   = 30 * time.Minute
	SessionTTL = 30 * 24 * time.Hour
	// CertTTL: cuánto vale el certificado de un equipo. Cada equipo lo renueva solo; uno
	// revocado no puede, así que su acceso tiene tope aunque algún PC no reciba el aviso.
	CertTTL   = 48 * time.Hour
	PollEvery = 3 // segundos entre preguntas del equipo que espera
	// TicketTTL: cuánto vale el QR del panel. Corto, porque basta verlo para usarlo;
	// igual quien lo use queda esperando la confirmación del dueño.
	TicketTTL = 60 * time.Second
	// TicketGrace: margen sobre TicketTTL. Corto a propósito: el panel sigue mirando el
	// ticket anterior unos segundos tras rotarlo, y el servidor no debe aceptarlo después.
	TicketGrace = 2 * time.Second
)

// Tipos de token de un solo uso (y de sesión).
const (
	tokVerify  = "verify"
	tokReset   = "reset"
	tokSession = "session"
	tokTicket  = "ticket"  // QR del panel sin usar → cuenta que lo mostró
	tokScanned = "scanned" // QR ya usado → "cuenta|código" del pedido que generó
)

// Store guarda cuentas, tokens e inscripciones. Los dispositivos son los mismos de
// la señalización (una sola tabla).
type Store interface {
	CreateAccount(ctx context.Context, a Account) error // ErrExists si el correo ya está
	Account(ctx context.Context, id string) (Account, error)
	AccountByEmail(ctx context.Context, email string) (Account, error)
	UpdateAccount(ctx context.Context, a Account) error

	// Tokens: se guarda el hash, nunca el token.
	PutToken(ctx context.Context, kind, hash, value string, exp int64) error
	Token(ctx context.Context, kind, hash string) (string, error)
	DeleteToken(ctx context.Context, kind, hash string) error

	PutEnrollment(ctx context.Context, e Enrollment) error
	Enrollment(ctx context.Context, codeHash string) (Enrollment, error)
	EnrollmentByUserCode(ctx context.Context, userCode string) (Enrollment, error)

	Device(ctx context.Context, id string) (signaling.Device, error)
	PutDevice(ctx context.Context, d signaling.Device, ifNew bool) error
	DeleteDevice(ctx context.Context, id string) error
	DropConnections(ctx context.Context, id string) error
	AccountDevices(ctx context.Context, account string) ([]signaling.Device, map[string]bool, error)

	// Llaves que la cuenta ya no acepta, por huella. Van aparte de los dispositivos: no
	// dependen de que el equipo siga en la lista ni de cómo se llame. exp: hasta cuándo
	// hace falta recordarla (cuando su último certificado ya venció, deja de importar).
	RevokeKey(ctx context.Context, account, fingerprint string, exp int64) error
	UnrevokeKey(ctx context.Context, account, fingerprint string) error
	RevokedKeys(ctx context.Context, account string) ([]string, error)
	KeyRevoked(ctx context.Context, account, fingerprint string) (bool, error)

	// Hit cuenta un intento bajo key y devuelve cuántos van en la ventana.
	Hit(ctx context.Context, key string, window time.Duration) (int, error)
}

// Mailer envía un correo (SES en AWS; en local se imprime en la terminal).
type Mailer interface {
	Send(ctx context.Context, to, subject, html, text string) error
}

// Service es la lógica de cuentas.
type Service struct {
	// OnRevoke (opcional) avisa a los equipos de la cuenta que cambió la lista de llaves
	// revocadas (ver signaling.Hub.NotifyRevoked). keyFingerprint es la llave recién
	// revocada, o "" si solo hay que volver a pedir la lista (una llave volvió a valer).
	OnRevoke func(ctx context.Context, account, name, keyFingerprint string)

	Store  Store
	Mailer Mailer
	// CA firma los certificados de los equipos (KMS en AWS, una llave local en desarrollo).
	CA ssh.Signer
	// BaseURL es el origen del panel (https://…), sin barra final: va en los correos
	// y en el enlace de aprobación.
	BaseURL string
	// SignalingURL se le entrega a cada equipo aprobado.
	SignalingURL string
}

// okPassword: entre 8 caracteres y 72 bytes (más que eso, bcrypt lo rechaza).
func okPassword(p string) bool { return len(p) >= 8 && len(p) <= 72 }

const passwordRule = "la contraseña debe tener entre 8 y 72 caracteres"

var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("sin-cuenta"), bcrypt.DefaultCost)

func hashOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Sin 0/O, 1/I/L ni vocales (para que no salgan palabras): fácil de dictar.
const codeAlphabet = "23456789BCDFGHJKMNPQRSTVWXZ"

func randomUserCode() string {
	b := make([]byte, 6)
	rand.Read(b)
	out := make([]byte, 0, 7)
	for i, x := range b {
		if i == 3 {
			out = append(out, '-')
		}
		out = append(out, codeAlphabet[int(x)%len(codeAlphabet)])
	}
	return string(out)
}

// NormalizeUserCode acepta el código como lo escriba la persona ("k7m 42q").
func NormalizeUserCode(s string) string {
	var out []rune
	for _, r := range strings.ToUpper(s) {
		if strings.ContainsRune(codeAlphabet, r) {
			out = append(out, r)
		}
	}
	if len(out) != 6 {
		return ""
	}
	return string(out[:3]) + "-" + string(out[3:])
}

var (
	// Sin espacios ni los signos de las formas "Nombre <correo>" o con comentarios: una
	// dirección, nada más (si no, variantes de un mismo buzón contaban como correos distintos).
	emailRe = regexp.MustCompile("^[^@\\s<>()\\[\\],;:\"\\\\]+@[^@\\s<>()\\[\\],;:\"\\\\]+\\.[^@\\s<>()\\[\\],;:\"\\\\]+$")
	nameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)
)

// CleanDeviceName deja un nombre de equipo aceptable ("Jose's MacBook Pro" → "joses-macbook-pro").
func CleanDeviceName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ' || r == '.':
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 31 {
		out = strings.Trim(out[:31], "-")
	}
	return out
}

func (s *Service) limit(ctx context.Context, key string, max int, window time.Duration) error {
	n, err := s.Store.Hit(ctx, key, window)
	if err != nil {
		return err
	}
	if n > max {
		return ErrTooMany
	}
	return nil
}

// ── Cuentas ──────────────────────────────────────────────────────────────────

// Los límites van por correo (protegen a una cuenta de que le adivinen la contraseña o
// la llenen de correos) y por IP (frenan a quien prueba muchos correos distintos).

// Register crea la cuenta y envía el correo de verificación. Si el correo ya existe
// responde igual (no revela quién tiene cuenta) y, si aún no verificó, reenvía.
func (s *Service) Register(ctx context.Context, email, name, password, ip string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	if !emailRe.MatchString(email) || len(email) > 200 || len(name) > 80 {
		return fmt.Errorf("%w: correo inválido", ErrInvalid)
	}
	if !okPassword(password) {
		return fmt.Errorf("%w: %s", ErrInvalid, passwordRule)
	}
	if err := s.limit(ctx, "register-ip:"+ip, 10, time.Hour); err != nil {
		return err
	}
	if err := s.limit(ctx, "register:"+email, 5, time.Hour); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	a := Account{ID: randomHex(5), Email: email, Name: name, PassHash: string(hash), Created: time.Now().Unix()}
	switch err := s.Store.CreateAccount(ctx, a); {
	case errors.Is(err, ErrExists):
		old, err := s.Store.AccountByEmail(ctx, email)
		if err != nil || old.Verified {
			return nil
		}
		// Aún sin verificar: se manda otro enlace, pero la cuenta NO se toca. El nombre y
		// la contraseña de este intento viajan con SU enlace y solo valen si se abre ese.
		// Si no, alguien podría registrar el correo de otro y dejarle puesta su contraseña.
		a.ID = old.ID
	case err != nil:
		return err
	}
	value, _ := json.Marshal(pendingVerify{ID: a.ID, Name: name, Hash: string(hash)})
	token := randomHex(32)
	if err := s.Store.PutToken(ctx, tokVerify, hashOf(token), string(value), time.Now().Add(VerifyTTL).Unix()); err != nil {
		return err
	}
	html, text := verifyEmail(name, s.BaseURL+"/verify/?token="+token)
	return s.Mailer.Send(ctx, email, "Confirma tu correo — NetSpider", html, text)
}

// pendingVerify es lo que guarda un enlace de verificación: con qué nombre y contraseña
// queda la cuenta si se abre ESE enlace.
type pendingVerify struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Hash string `json:"hash"`
}

// Verify confirma el correo con el token del enlace Y la contraseña que eligió quien
// pidió ese enlace. Sin la contraseña, el enlace no hace nada.
//
// Por qué: si alguien registra el correo de otra persona, a esa persona le llegan dos
// correos iguales (el suyo y el del otro). Cada enlace lleva la contraseña de SU
// registro; como hay que escribirla, el enlace del otro no le sirve a la dueña del
// correo (no la sabe) y el de ella no le sirve al otro (no lo recibe). Y abrir un
// enlace ajeno no deja ninguna sesión iniciada.
func (s *Service) Verify(ctx context.Context, token, password string) (Account, error) {
	bad := fmt.Errorf("%w: el enlace no es válido o ya venció", ErrInvalid)
	if token == "" {
		return Account{}, bad
	}
	h := hashOf(token)
	raw, err := s.Store.Token(ctx, tokVerify, h)
	if err != nil {
		return Account{}, bad
	}
	var v pendingVerify
	if json.Unmarshal([]byte(raw), &v) != nil || v.ID == "" || v.Hash == "" {
		return Account{}, bad
	}
	// Pocos intentos por enlace: después hay que registrarse de nuevo.
	if err := s.limit(ctx, "verify:"+h, 5, VerifyTTL); err != nil {
		if errors.Is(err, ErrTooMany) { // un fallo pasajero del contador no gasta el enlace
			s.Store.DeleteToken(ctx, tokVerify, h)
			return Account{}, fmt.Errorf("%w: demasiados intentos con este enlace. Regístrate de nuevo para recibir otro", ErrInvalid)
		}
		return Account{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(v.Hash), []byte(password)) != nil {
		return Account{}, fmt.Errorf("%w: esa no es la contraseña con que pediste este enlace. Si te llegaron dos correos, prueba con el otro", ErrUnauthorize)
	}
	if err := s.Store.DeleteToken(ctx, tokVerify, h); err != nil {
		return Account{}, err
	}
	a, err := s.Store.Account(ctx, v.ID)
	if err != nil {
		return Account{}, bad
	}
	if a.Verified {
		// Otro enlace de la misma cuenta ya se usó: los demás quedan sin efecto.
		return Account{}, fmt.Errorf("%w: este correo ya está confirmado: inicia sesión", ErrInvalid)
	}
	a.Name, a.PassHash, a.Verified = v.Name, v.Hash, true
	a.Epoch++
	return a, s.Store.UpdateAccount(ctx, a)
}

func (s *Service) takeToken(ctx context.Context, kind, token string) (string, error) {
	if token == "" {
		return "", ErrNotFound
	}
	h := hashOf(token)
	v, err := s.Store.Token(ctx, kind, h)
	if err != nil {
		return "", err
	}
	return v, s.Store.DeleteToken(ctx, kind, h)
}

// Login comprueba correo y contraseña.
func (s *Service) Login(ctx context.Context, email, password, ip string) (Account, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if err := s.limit(ctx, "login-ip:"+ip, 40, 15*time.Minute); err != nil {
		return Account{}, err
	}
	// Por correo Y origen: quien prueba contraseñas se bloquea a sí mismo, no al dueño de
	// la cuenta (antes bastaba saber un correo para dejarlo sin entrar). El tope por correo
	// solo, más alto, frena a quien reparta los intentos entre muchas direcciones.
	if err := s.limit(ctx, "login:"+email+"|"+ip, 10, 15*time.Minute); err != nil {
		return Account{}, err
	}
	if err := s.limit(ctx, "login:"+email, 200, 15*time.Minute); err != nil {
		return Account{}, err
	}
	a, err := s.Store.AccountByEmail(ctx, email)
	if err != nil {
		// Mismo trabajo que con una cuenta real: no revelar por el tiempo si existe.
		bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return Account{}, fmt.Errorf("%w: correo o contraseña incorrectos", ErrUnauthorize)
	}
	if bcrypt.CompareHashAndPassword([]byte(a.PassHash), []byte(password)) != nil {
		return Account{}, fmt.Errorf("%w: correo o contraseña incorrectos", ErrUnauthorize)
	}
	if !a.Verified {
		return Account{}, ErrUnverified
	}
	return a, nil
}

// stamp une la cuenta con su época: es el valor de una sesión o de un enlace de recuperación.
func stamp(a Account) string { return a.ID + "|" + strconv.FormatInt(a.Epoch, 10) }

// stamped devuelve la cuenta de un valor hecho con stamp, solo si la época sigue vigente.
func (s *Service) stamped(ctx context.Context, value string) (Account, error) {
	id, epoch, _ := strings.Cut(value, "|")
	a, err := s.Store.Account(ctx, id)
	if err != nil {
		return Account{}, err
	}
	if epoch != strconv.FormatInt(a.Epoch, 10) {
		return Account{}, ErrNotFound // creada antes del último cambio de contraseña
	}
	return a, nil
}

// NewSession abre una sesión y devuelve su token (va en la cookie).
func (s *Service) NewSession(ctx context.Context, a Account) (string, error) {
	token := randomHex(32)
	return token, s.Store.PutToken(ctx, tokSession, hashOf(token), stamp(a), time.Now().Add(SessionTTL).Unix())
}

// SessionAccount devuelve la cuenta de una sesión.
func (s *Service) SessionAccount(ctx context.Context, token string) (Account, error) {
	if token == "" {
		return Account{}, ErrUnauthorize
	}
	value, err := s.Store.Token(ctx, tokSession, hashOf(token))
	if err != nil {
		return Account{}, ErrUnauthorize
	}
	a, err := s.stamped(ctx, value)
	if err != nil {
		return Account{}, ErrUnauthorize
	}
	return a, nil
}

// EndSession cierra una sesión.
func (s *Service) EndSession(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.Store.DeleteToken(ctx, tokSession, hashOf(token))
}

// ForgotPassword envía el enlace para cambiar la contraseña, si la cuenta existe.
// Responde igual exista o no.
func (s *Service) ForgotPassword(ctx context.Context, email, ip string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if !emailRe.MatchString(email) {
		return fmt.Errorf("%w: correo inválido", ErrInvalid)
	}
	if err := s.limit(ctx, "forgot-ip:"+ip, 10, time.Hour); err != nil {
		return err
	}
	if err := s.limit(ctx, "forgot:"+email, 3, time.Hour); err != nil {
		return err
	}
	a, err := s.Store.AccountByEmail(ctx, email)
	if err != nil {
		return nil
	}
	token := randomHex(32)
	if err := s.Store.PutToken(ctx, tokReset, hashOf(token), stamp(a), time.Now().Add(ResetTTL).Unix()); err != nil {
		return err
	}
	html, text := resetEmail(a.Name, s.BaseURL+"/reset/?token="+token)
	return s.Mailer.Send(ctx, a.Email, "Recupera tu contraseña — NetSpider", html, text)
}

// ResetPassword cambia la contraseña con el token del correo. Recibir ese correo
// también prueba que la dirección es de quien dice: la cuenta queda verificada.
func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	if !okPassword(password) { // antes de gastar el enlace
		return fmt.Errorf("%w: %s", ErrInvalid, passwordRule)
	}
	bad := fmt.Errorf("%w: el enlace no es válido o ya venció", ErrInvalid)
	value, err := s.takeToken(ctx, tokReset, token)
	if err != nil {
		return bad
	}
	a, err := s.stamped(ctx, value) // un enlace pedido antes de otro cambio de contraseña ya no vale
	if err != nil {
		return bad
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	// Subir la época cierra todas las sesiones abiertas y anula los demás enlaces: si
	// alguien más había entrado, cambiar la contraseña lo deja fuera.
	a.PassHash, a.Verified = string(hash), true
	a.Epoch++
	return s.Store.UpdateAccount(ctx, a)
}
