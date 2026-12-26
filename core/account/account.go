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
	"errors"
	"fmt"
	"regexp"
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
	ErrForbidden   = errors.New("no permitido")
	ErrNotFound    = errors.New("no existe")
	ErrExists      = errors.New("ya existe")
	ErrTooMany     = errors.New("demasiados intentos: espera unos minutos")
	ErrUnverified  = errors.New("falta verificar el correo: revisa tu bandeja de entrada")
)

// Account es una cuenta.
type Account struct {
	ID       string
	Email    string
	Name     string
	PassHash string
	Verified bool
	Created  int64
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
}

// Plazos.
const (
	EnrollTTL  = 10 * time.Minute
	VerifyTTL  = 24 * time.Hour
	ResetTTL   = 30 * time.Minute
	SessionTTL = 30 * 24 * time.Hour
	PollEvery  = 3 // segundos entre preguntas del equipo que espera
	// TicketTTL: cuánto vale el QR del panel. Corto, porque basta verlo para usarlo;
	// igual quien lo use queda esperando la confirmación del dueño.
	TicketTTL = 60 * time.Second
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

	// Hit cuenta un intento bajo key y devuelve cuántos van en la ventana.
	Hit(ctx context.Context, key string, window time.Duration) (int, error)
}

// Mailer envía un correo (SES en AWS; en local se imprime en la terminal).
type Mailer interface {
	Send(ctx context.Context, to, subject, html, text string) error
}

// Service es la lógica de cuentas.
type Service struct {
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
	emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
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
	if !emailRe.MatchString(email) || len(email) > 200 || len(password) < 8 || len(password) > 200 || len(name) > 80 {
		return fmt.Errorf("%w: correo válido y contraseña de 8 caracteres o más", ErrInvalid)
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
		// No verificada: quien se registra ahora define nombre y contraseña.
		old.Name, old.PassHash = name, string(hash)
		if err := s.Store.UpdateAccount(ctx, old); err != nil {
			return err
		}
		a = old
	case err != nil:
		return err
	}
	token := randomHex(32)
	if err := s.Store.PutToken(ctx, tokVerify, hashOf(token), a.ID, time.Now().Add(VerifyTTL).Unix()); err != nil {
		return err
	}
	html, text := verifyEmail(a.Name, s.BaseURL+"/verify/?token="+token)
	return s.Mailer.Send(ctx, a.Email, "Confirma tu correo — NetSpider", html, text)
}

// Verify confirma el correo con el token del enlace y devuelve la cuenta.
func (s *Service) Verify(ctx context.Context, token string) (Account, error) {
	id, err := s.takeToken(ctx, tokVerify, token)
	if err != nil {
		return Account{}, fmt.Errorf("%w: el enlace no es válido o ya venció", ErrInvalid)
	}
	a, err := s.Store.Account(ctx, id)
	if err != nil {
		return Account{}, err
	}
	a.Verified = true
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
	if err := s.limit(ctx, "login:"+email, 10, 15*time.Minute); err != nil {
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

// NewSession abre una sesión y devuelve su token (va en la cookie).
func (s *Service) NewSession(ctx context.Context, account string) (string, error) {
	token := randomHex(32)
	return token, s.Store.PutToken(ctx, tokSession, hashOf(token), account, time.Now().Add(SessionTTL).Unix())
}

// SessionAccount devuelve la cuenta de una sesión.
func (s *Service) SessionAccount(ctx context.Context, token string) (Account, error) {
	if token == "" {
		return Account{}, ErrUnauthorize
	}
	id, err := s.Store.Token(ctx, tokSession, hashOf(token))
	if err != nil {
		return Account{}, ErrUnauthorize
	}
	return s.Store.Account(ctx, id)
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
	if err := s.Store.PutToken(ctx, tokReset, hashOf(token), a.ID, time.Now().Add(ResetTTL).Unix()); err != nil {
		return err
	}
	html, text := resetEmail(a.Name, s.BaseURL+"/reset/?token="+token)
	return s.Mailer.Send(ctx, a.Email, "Recupera tu contraseña — NetSpider", html, text)
}

// ResetPassword cambia la contraseña con el token del correo. Recibir ese correo
// también prueba que la dirección es de quien dice: la cuenta queda verificada.
func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	if len(password) < 8 || len(password) > 200 {
		return fmt.Errorf("%w: la contraseña debe tener 8 caracteres o más", ErrInvalid)
	}
	id, err := s.takeToken(ctx, tokReset, token)
	if err != nil {
		return fmt.Errorf("%w: el enlace no es válido o ya venció", ErrInvalid)
	}
	a, err := s.Store.Account(ctx, id)
	if err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	a.PassHash, a.Verified = string(hash), true
	return s.Store.UpdateAccount(ctx, a)
}
