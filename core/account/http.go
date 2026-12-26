package account

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/logx"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// SessionCookie es la cookie de sesión del panel.
const SessionCookie = "ns_session"

// DeviceAuthScheme autentica a la CLI: el equipo firma el pedido con su llave.
//
//	Authorization: RDA-Device <base64(ID del equipo)>.<unix>.<firma>
const DeviceAuthScheme = "RDA-Device"

const maxBody = 16 << 10

// APIPayload es lo que firma un equipo para hacer un pedido a la API.
func APIPayload(method, path string, ts int64, body []byte) []byte {
	h := sha256.Sum256(body)
	return []byte("rda-api-v1\n" + method + "\n" + path + "\n" + strconv.FormatInt(ts, 10) + "\n" + hex.EncodeToString(h[:]))
}

// SignRequest agrega a r la autenticación de un equipo (lo usa la CLI).
func SignRequest(r *http.Request, deviceID string, signer ssh.Signer, body []byte) error {
	ts := time.Now().Unix()
	sig, err := signaling.SignWithKey(signer, APIPayload(r.Method, r.URL.Path, ts, body))
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", DeviceAuthScheme+" "+
		base64.RawURLEncoding.EncodeToString([]byte(deviceID))+"."+strconv.FormatInt(ts, 10)+"."+sig)
	return nil
}

// Handler es la API HTTP (todo bajo /api/). Ver docs/api-cuentas.md.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	type h = func(ctx context.Context, r *req) (any, error)
	post := func(path string, fn h) { mux.HandleFunc("POST "+path, s.wrap(fn)) }
	get := func(path string, fn h) { mux.HandleFunc("GET "+path, s.wrap(fn)) }

	post("/api/auth/register", func(ctx context.Context, r *req) (any, error) {
		var in struct{ Email, Name, Password string }
		if err := r.json(&in); err != nil {
			return nil, err
		}
		if err := s.Register(ctx, in.Email, in.Name, in.Password, r.ip()); err != nil {
			return nil, err
		}
		return map[string]string{"message": "Te enviamos un correo para confirmar tu dirección."}, nil
	})
	post("/api/auth/verify", func(ctx context.Context, r *req) (any, error) {
		var in struct{ Token, Password string }
		if err := r.json(&in); err != nil {
			return nil, err
		}
		a, err := s.Verify(ctx, in.Token, in.Password)
		if err != nil {
			return nil, err
		}
		// Demostró la contraseña: queda con la sesión iniciada.
		return r.login(ctx, a)
	})
	post("/api/auth/login", func(ctx context.Context, r *req) (any, error) {
		var in struct{ Email, Password string }
		if err := r.json(&in); err != nil {
			return nil, err
		}
		a, err := s.Login(ctx, in.Email, in.Password, r.ip())
		if err != nil {
			return nil, err
		}
		return r.login(ctx, a)
	})
	post("/api/auth/logout", func(ctx context.Context, r *req) (any, error) {
		if c, err := r.r.Cookie(SessionCookie); err == nil {
			s.EndSession(ctx, c.Value)
		}
		r.cookie("", -1)
		return map[string]bool{"ok": true}, nil
	})
	post("/api/auth/forgot-password", func(ctx context.Context, r *req) (any, error) {
		var in struct{ Email string }
		if err := r.json(&in); err != nil {
			return nil, err
		}
		if err := s.ForgotPassword(ctx, in.Email, r.ip()); err != nil {
			return nil, err
		}
		return map[string]string{"message": "Si ese correo tiene cuenta, te enviamos las instrucciones."}, nil
	})
	post("/api/auth/reset-password", func(ctx context.Context, r *req) (any, error) {
		var in struct {
			Token       string
			NewPassword string `json:"new_password"`
		}
		if err := r.json(&in); err != nil {
			return nil, err
		}
		if err := s.ResetPassword(ctx, in.Token, in.NewPassword); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})
	get("/api/auth/me", func(ctx context.Context, r *req) (any, error) {
		a, err := r.account(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"account": publicAccount(a)}, nil
	})

	post("/api/enroll/start", func(ctx context.Context, r *req) (any, error) {
		var in struct{ Name, Kind, Pubkey, Ticket string }
		if err := r.json(&in); err != nil {
			return nil, err
		}
		return s.EnrollStart(ctx, in.Name, in.Kind, in.Pubkey, r.ip(), in.Ticket)
	})
	post("/api/enroll/ticket", func(ctx context.Context, r *req) (any, error) {
		a, err := r.account(ctx)
		if err != nil {
			return nil, err
		}
		return s.NewTicket(ctx, a.ID)
	})
	get("/api/enroll/ticket", func(ctx context.Context, r *req) (any, error) {
		a, err := r.account(ctx)
		if err != nil {
			return nil, err
		}
		return s.TicketState(ctx, a.ID, r.r.URL.Query().Get("ticket"))
	})
	post("/api/enroll/poll", func(ctx context.Context, r *req) (any, error) {
		var in struct {
			DeviceCode string `json:"device_code"`
		}
		if err := r.json(&in); err != nil {
			return nil, err
		}
		return s.EnrollPoll(ctx, in.DeviceCode)
	})
	get("/api/enroll/lookup", func(ctx context.Context, r *req) (any, error) {
		a, err := r.account(ctx)
		if err != nil {
			return nil, err
		}
		return s.EnrollLookup(ctx, a.ID, r.r.URL.Query().Get("code"))
	})
	post("/api/enroll/approve", func(ctx context.Context, r *req) (any, error) {
		a, err := r.account(ctx)
		if err != nil {
			return nil, err
		}
		var in struct{ Code string }
		if err := r.json(&in); err != nil {
			return nil, err
		}
		name, err := s.EnrollApprove(ctx, a.ID, in.Code)
		if err != nil {
			return nil, err
		}
		return map[string]string{"device": name}, nil
	})
	post("/api/enroll/deny", func(ctx context.Context, r *req) (any, error) {
		a, err := r.account(ctx)
		if err != nil {
			return nil, err
		}
		var in struct{ Code string }
		if err := r.json(&in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, s.EnrollDeny(ctx, a.ID, in.Code)
	})

	get("/api/devices", func(ctx context.Context, r *req) (any, error) {
		a, err := r.account(ctx)
		if err != nil {
			return nil, err
		}
		devs, err := s.Devices(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"devices": devs}, nil
	})
	change := func(fn func(ctx context.Context, account, name string) error) h {
		return func(ctx context.Context, r *req) (any, error) {
			a, err := r.account(ctx)
			if err != nil {
				return nil, err
			}
			var in struct{ Name string }
			if err := r.json(&in); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, fn(ctx, a.ID, in.Name)
		}
	}
	// El certificado lo renueva el propio equipo, firmando el pedido con su llave.
	post("/api/devices/cert", func(ctx context.Context, r *req) (any, error) {
		a, err := r.account(ctx)
		if err != nil {
			return nil, err
		}
		if r.device == "" {
			return nil, ErrForbidden
		}
		cert, err := s.RenewCert(ctx, a.ID, r.device)
		if err != nil {
			return nil, err
		}
		return map[string]string{"cert": cert}, nil
	})
	get("/api/devices/revoked", func(ctx context.Context, r *req) (any, error) {
		a, err := r.account(ctx)
		if err != nil {
			return nil, err
		}
		keys, err := s.RevokedKeys(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"revoked": keys}, nil
	})
	post("/api/devices/revoke", change(s.Revoke))
	post("/api/devices/remove", change(s.Remove))
	return mux
}

func publicAccount(a Account) map[string]string {
	return map[string]string{"id": a.ID, "email": a.Email, "name": a.Name}
}

// req es un pedido en curso: el cuerpo ya leído y cómo responder.
type req struct {
	s    *Service
	r    *http.Request
	w    http.ResponseWriter
	body []byte
	// device: nombre del equipo que firmó el pedido ("" si vino con la cookie del panel).
	device string
}

func (r *req) json(v any) error {
	d := json.NewDecoder(bytes.NewReader(r.body))
	if err := d.Decode(v); err != nil {
		return errors.Join(ErrInvalid, errors.New("JSON inválido"))
	}
	return nil
}

// ip del cliente, para limitar intentos: la de la conexión. X-Forwarded-For no se usa
// (lo puede escribir cualquiera); en AWS, el adaptador de la Lambda pone aquí la IP
// que informa CloudFront.
func (r *req) ip() string {
	host, _, err := net.SplitHostPort(r.r.RemoteAddr)
	if err != nil {
		return r.r.RemoteAddr
	}
	return host
}

func (r *req) cookie(value string, maxAge int) {
	http.SetCookie(r.w, &http.Cookie{
		Name: SessionCookie, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true,
		Secure: strings.HasPrefix(r.s.BaseURL, "https://"), SameSite: http.SameSiteLaxMode,
	})
}

func (r *req) login(ctx context.Context, a Account) (any, error) {
	token, err := r.s.NewSession(ctx, a)
	if err != nil {
		return nil, err
	}
	r.cookie(token, int(SessionTTL.Seconds()))
	return map[string]any{"account": publicAccount(a)}, nil
}

// account identifica a quien hace el pedido: por la cookie del panel o por la firma
// de un equipo de la cuenta (CLI).
func (r *req) account(ctx context.Context) (Account, error) {
	if auth := r.r.Header.Get("Authorization"); strings.HasPrefix(auth, DeviceAuthScheme+" ") {
		return r.deviceAccount(ctx, strings.TrimPrefix(auth, DeviceAuthScheme+" "))
	}
	c, err := r.r.Cookie(SessionCookie)
	if err != nil {
		return Account{}, ErrUnauthorize
	}
	return r.s.SessionAccount(ctx, c.Value)
}

func (r *req) deviceAccount(ctx context.Context, cred string) (Account, error) {
	parts := strings.SplitN(cred, ".", 3)
	if len(parts) != 3 {
		return Account{}, ErrUnauthorize
	}
	rawID, err := base64.RawURLEncoding.DecodeString(parts[0])
	ts, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || err2 != nil {
		return Account{}, ErrUnauthorize
	}
	// La firma vale 2 minutos: un pedido capturado no se puede repetir después.
	if d := time.Now().Unix() - ts; d > 120 || d < -120 {
		return Account{}, errors.Join(ErrUnauthorize, errors.New("revisa la hora de este equipo"))
	}
	d, err := r.s.Store.Device(ctx, string(rawID))
	if errors.Is(err, signaling.ErrNotFound) {
		return Account{}, ErrGone
	}
	if err != nil {
		return Account{}, err // fallo pasajero: no es lo mismo que "ya no eres de la cuenta"
	}
	if d.Revoked || d.Account == "" {
		return Account{}, ErrGone
	}
	if signaling.VerifyKeySignature(d.PubKey, APIPayload(r.r.Method, r.r.URL.Path, ts, r.body), parts[2]) != nil {
		return Account{}, ErrUnauthorize
	}
	// La llave manda: si la cuenta la revocó, no vale con ningún nombre.
	revoked, err := r.s.Store.KeyRevoked(ctx, d.Account, fingerprint(d.PubKey))
	if err != nil {
		return Account{}, err
	}
	if revoked {
		return Account{}, ErrGone
	}
	r.device = d.Name
	return r.s.Store.Account(ctx, d.Account)
}

// sameOrigin rechaza los POST que vienen de otra página (la cookie es SameSite=Lax,
// esto es una segunda barrera).
func (s *Service) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // la CLI y la app no mandan Origin
	}
	base, err := url.Parse(s.BaseURL)
	got, err2 := url.Parse(origin)
	return err == nil && err2 == nil && base.Host == got.Host
}

func (s *Service) wrap(fn func(ctx context.Context, r *req) (any, error)) http.HandlerFunc {
	log := logx.For(logx.StageSignaling)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fail := func(status int, msg string) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"error": msg})
		}
		if r.Method == http.MethodPost && !s.sameOrigin(r) {
			fail(http.StatusForbidden, "origen no permitido")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			fail(http.StatusRequestEntityTooLarge, "pedido demasiado grande")
			return
		}
		out, err := fn(r.Context(), &req{s: s, r: r, w: w, body: body})
		if err != nil {
			status := http.StatusInternalServerError
			switch {
			case errors.Is(err, ErrInvalid):
				status = http.StatusBadRequest
			case errors.Is(err, ErrGone):
				status = http.StatusGone
			case errors.Is(err, ErrUnauthorize):
				status = http.StatusUnauthorized
			case errors.Is(err, ErrForbidden), errors.Is(err, ErrUnverified):
				status = http.StatusForbidden
			case errors.Is(err, ErrNotFound):
				status = http.StatusNotFound
			case errors.Is(err, ErrExists):
				status = http.StatusConflict
			case errors.Is(err, ErrTooMany):
				status = http.StatusTooManyRequests
			}
			msg := userMessage(err)
			if status == http.StatusInternalServerError {
				log.Error("API de cuentas", "ruta", r.URL.Path, "err", err)
				msg = "error interno"
			}
			fail(status, msg)
			return
		}
		json.NewEncoder(w).Encode(out)
	}
}

// userMessage deja solo la parte para la persona ("datos inválidos: correo…" → "correo…").
func userMessage(err error) string {
	msg := err.Error()
	for _, base := range []error{ErrInvalid, ErrUnauthorize, ErrNotFound, ErrExists} {
		if p := base.Error() + ": "; strings.HasPrefix(msg, p) {
			return strings.TrimPrefix(msg, p)
		}
	}
	if i := strings.IndexByte(msg, '\n'); i >= 0 { // errors.Join
		return msg[i+1:]
	}
	return msg
}
