package account

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// EnrollCodes es lo que recibe el equipo nuevo al pedir una inscripción.
type EnrollCodes struct {
	DeviceCode        string `json:"device_code"` // solo para este equipo: con él pregunta el resultado
	UserCode          string `json:"user_code"`   // para el dueño
	VerifyURL         string `json:"verify_url"`
	VerifyURLComplete string `json:"verify_url_complete"`
	ExpiresIn         int    `json:"expires_in"`
	Interval          int    `json:"interval"`
}

// EnrollResult es la respuesta a "¿ya me aprobaron?".
type EnrollResult struct {
	State        string `json:"state"`
	Device       string `json:"device,omitempty"`
	Account      string `json:"account,omitempty"`
	AccountEmail string `json:"account_email,omitempty"`
	Cert         string `json:"cert,omitempty"` // la llave pública del equipo, firmada por la cuenta
	CA           string `json:"ca,omitempty"`   // llave pública con que firma la cuenta
	SignalingURL string `json:"signaling_url,omitempty"`
}

// Pending es lo que ve el dueño antes de aprobar.
type Pending struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Fingerprint string `json:"fingerprint"`
	ExpiresIn   int    `json:"expires_in"`
}

// DeviceInfo es un equipo en el panel.
type DeviceInfo struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Online      bool   `json:"online"`
	Revoked     bool   `json:"revoked"`
	Fingerprint string `json:"fingerprint"`
	CreatedAt   string `json:"created_at"`
	LastSeen    string `json:"last_seen"`
}

func fingerprint(pubKey string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pubKey))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

// EnrollStart registra el pedido de un equipo nuevo. No requiere sesión: todavía no
// pertenece a nadie, y lo único que entrega son códigos que vencen.
//
// ticket (opcional) es el del QR del panel: asocia el pedido a ese panel, que lo
// muestra para confirmarlo sin que nadie escriba el código.
func (s *Service) EnrollStart(ctx context.Context, name, kind, pubKey, ip, ticket string) (EnrollCodes, error) {
	name = CleanDeviceName(name)
	if !nameRe.MatchString(name) {
		return EnrollCodes{}, fmt.Errorf("%w: el nombre del equipo solo puede tener letras, números y guiones", ErrInvalid)
	}
	if kind != signaling.KindPC && kind != signaling.KindPhone {
		return EnrollCodes{}, fmt.Errorf("%w: kind debe ser pc o phone", ErrInvalid)
	}
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pubKey))
	if _, isCert := k.(*ssh.Certificate); err != nil || isCert || len(pubKey) > 1000 {
		// Tiene que ser una llave, no un certificado (firmar un certificado sobre otro falla).
		return EnrollCodes{}, fmt.Errorf("%w: llave pública inválida", ErrInvalid)
	}
	pubKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
	if err := s.limit(ctx, "enroll:"+ip, 20, time.Hour); err != nil {
		return EnrollCodes{}, err
	}
	codes := EnrollCodes{
		DeviceCode: randomHex(32),
		UserCode:   randomUserCode(),
		VerifyURL:  s.BaseURL + "/activate/",
		ExpiresIn:  int(EnrollTTL.Seconds()),
		Interval:   PollEvery,
	}
	codes.VerifyURLComplete = codes.VerifyURL + "?code=" + codes.UserCode
	owner := ""
	if ticket != "" {
		// De un solo uso: el segundo que lo escanee no entra.
		if owner, err = s.takeToken(ctx, tokTicket, ticket); err != nil {
			return EnrollCodes{}, fmt.Errorf("%w: ese QR ya venció o ya se usó: espera a que cambie y escanéalo de nuevo", ErrInvalid)
		}
	}
	exp := time.Now().Add(EnrollTTL).Unix()
	if err := s.Store.PutEnrollment(ctx, Enrollment{
		CodeHash: hashOf(codes.DeviceCode), UserCode: codes.UserCode, Name: name, Kind: kind,
		PubKey: pubKey, State: StatePending, Expires: exp, Owner: owner,
	}); err != nil {
		return EnrollCodes{}, err
	}
	if owner != "" {
		if err := s.Store.PutToken(ctx, tokScanned, hashOf(ticket), owner+"|"+codes.UserCode, exp); err != nil {
			return EnrollCodes{}, err
		}
	}
	return codes, nil
}

// Ticket es lo que el panel pone en el QR.
type Ticket struct {
	Ticket    string `json:"ticket"`
	URL       string `json:"url"`
	ExpiresIn int    `json:"expires_in"`
}

// TicketStatus es lo que ve el panel mientras muestra el QR.
type TicketStatus struct {
	State       string `json:"state"` // waiting, scanned, expired
	Name        string `json:"name,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Code        string `json:"code,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	ExpiresIn   int    `json:"expires_in,omitempty"`
}

// NewTicket crea el ticket de un QR para la cuenta.
func (s *Service) NewTicket(ctx context.Context, account string) (Ticket, error) {
	if err := s.limit(ctx, "ticket:"+account, 240, time.Hour); err != nil { // el panel pide uno por minuto
		return Ticket{}, err
	}
	t := randomHex(16)
	if err := s.Store.PutToken(ctx, tokTicket, hashOf(t), account, time.Now().Add(TicketTTL+TicketGrace).Unix()); err != nil {
		return Ticket{}, err
	}
	return Ticket{Ticket: t, URL: s.BaseURL + "/phone/?ticket=" + t, ExpiresIn: int(TicketTTL.Seconds())}, nil
}

// TicketState dice si alguien ya usó el QR y, si es así, qué equipo pide entrar.
func (s *Service) TicketState(ctx context.Context, account, ticket string) (TicketStatus, error) {
	h := hashOf(ticket)
	if v, err := s.Store.Token(ctx, tokScanned, h); err == nil {
		owner, code, _ := strings.Cut(v, "|")
		if owner != account {
			return TicketStatus{State: StateExpired}, nil
		}
		e, err := s.Store.EnrollmentByUserCode(ctx, code)
		if err != nil || e.State != StatePending || time.Now().Unix() > e.Expires {
			return TicketStatus{State: StateExpired}, nil
		}
		return TicketStatus{State: "scanned", Name: e.Name, Kind: e.Kind, Code: e.UserCode,
			Fingerprint: fingerprint(e.PubKey), ExpiresIn: int(e.Expires - time.Now().Unix())}, nil
	}
	if owner, err := s.Store.Token(ctx, tokTicket, h); err == nil && owner == account {
		return TicketStatus{State: "waiting"}, nil
	}
	return TicketStatus{State: StateExpired}, nil
}

// EnrollPoll responde al equipo que espera.
func (s *Service) EnrollPoll(ctx context.Context, deviceCode string) (EnrollResult, error) {
	e, err := s.Store.Enrollment(ctx, hashOf(deviceCode))
	if err != nil {
		return EnrollResult{State: StateExpired}, nil
	}
	if time.Now().Unix() > e.Expires {
		return EnrollResult{State: StateExpired}, nil
	}
	if e.State != StateApproved {
		return EnrollResult{State: e.State}, nil
	}
	a, err := s.Store.Account(ctx, e.Account)
	if err != nil {
		return EnrollResult{}, err
	}
	return EnrollResult{
		State: StateApproved, Device: e.Name, Account: e.Account, AccountEmail: a.Email, Cert: e.Cert,
		CA: s.CAPublicKey(), SignalingURL: s.SignalingURL,
	}, nil
}

// CAPublicKey es la llave pública con que la cuenta firma (línea authorized_keys).
func (s *Service) CAPublicKey() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.CA.PublicKey())))
}

func (s *Service) pending(ctx context.Context, account, userCode string) (Enrollment, error) {
	// El código corto se puede adivinar probando: pocos intentos por cuenta.
	if err := s.limit(ctx, "code:"+account, 15, 10*time.Minute); err != nil {
		return Enrollment{}, err
	}
	code := NormalizeUserCode(userCode)
	if code == "" {
		return Enrollment{}, fmt.Errorf("%w: el código tiene 6 caracteres, como K7M-42Q", ErrInvalid)
	}
	e, err := s.Store.EnrollmentByUserCode(ctx, code)
	if err != nil || e.State != StatePending || time.Now().Unix() > e.Expires {
		return Enrollment{}, fmt.Errorf("%w: ese código no existe o ya venció", ErrNotFound)
	}
	// Un pedido que vino del QR de una cuenta es de esa cuenta: para las demás no existe,
	// aunque alguien alcance a ver su código en la pantalla.
	if e.Owner != "" && e.Owner != account {
		return Enrollment{}, fmt.Errorf("%w: ese código no existe o ya venció", ErrNotFound)
	}
	return e, nil
}

// EnrollLookup muestra al dueño qué equipo hay detrás de un código.
func (s *Service) EnrollLookup(ctx context.Context, account, userCode string) (Pending, error) {
	e, err := s.pending(ctx, account, userCode)
	if err != nil {
		return Pending{}, err
	}
	return Pending{Name: e.Name, Kind: e.Kind, Fingerprint: fingerprint(e.PubKey),
		ExpiresIn: int(e.Expires - time.Now().Unix())}, nil
}

// EnrollApprove suma el equipo a la cuenta: firma su certificado y lo crea.
//
// La identidad de un equipo es su llave; el nombre es una etiqueta. Por eso una llave
// aparece UNA sola vez en la cuenta: si ya estaba inscrita con otro nombre (el mismo
// equipo que se inscribe de nuevo), esa entrada se reemplaza en vez de duplicarse. Así
// quitar o revocar "un equipo" siempre abarca todo lo que esa llave puede hacer.
func (s *Service) EnrollApprove(ctx context.Context, account, userCode string) (string, error) {
	e, err := s.pending(ctx, account, userCode)
	if err != nil {
		return "", err
	}
	devs, _, err := s.Store.AccountDevices(ctx, account)
	if err != nil {
		return "", err // sin poder leer la cuenta no se aprueba nada (podría pisar a otro equipo)
	}
	owner := map[string]string{} // nombre → llave
	for _, d := range devs {
		owner[d.Name] = d.PubKey
	}
	// Si el nombre ya está tomado por OTRA llave (p. ej. se reinstaló la app y el teléfono
	// viejo sigue en la lista), este equipo entra como "nombre-2", "nombre-3"… El viejo no
	// se toca: lo quita el dueño cuando quiera.
	base := e.Name
	for i := 2; ; i++ {
		if key, taken := owner[e.Name]; !taken || key == e.PubKey {
			break
		}
		if i > 50 {
			return "", fmt.Errorf("%w: ya hay demasiados equipos llamados %q; quita alguno del panel", ErrExists, base)
		}
		suffix := fmt.Sprintf("-%d", i)
		e.Name = strings.TrimRight(base[:min(len(base), 31-len(suffix))], "-") + suffix
	}
	cert, err := s.sign(e.PubKey, account, e.Name)
	if err != nil {
		return "", err
	}
	// Si el nombre estaba libre, se crea con condición: dos aprobaciones a la vez no se pisan.
	_, same := owner[e.Name]
	err = s.Store.PutDevice(ctx, signaling.Device{
		Name: e.Name, Account: account, Kind: e.Kind, PubKey: e.PubKey, Created: time.Now().Unix(),
	}, !same)
	if errors.Is(err, signaling.ErrExists) {
		return "", fmt.Errorf("%w: otro equipo tomó ese nombre en este instante: aprueba de nuevo", ErrExists)
	}
	if err != nil {
		return "", err
	}
	// La misma llave con otro nombre: es este mismo equipo, renombrado. La entrada vieja
	// sale DESPUÉS de crear la nueva: si algo falla a mitad, el equipo sigue en la lista
	// (a lo más dos veces, y aprobar de nuevo lo ordena), nunca desaparece.
	for _, d := range devs {
		if d.PubKey == e.PubKey && d.Name != e.Name {
			if err := s.Store.DropConnections(ctx, d.ID()); err != nil {
				return "", err
			}
			if err := s.Store.DeleteDevice(ctx, d.ID()); err != nil {
				return "", err
			}
		}
	}
	// El dueño aprueba esta llave ahora: si estaba revocada de antes (el mismo equipo que
	// salió de la cuenta y vuelve), deja de estarlo, y los equipos vuelven a pedir la lista.
	if fp := fingerprint(e.PubKey); fp != "" {
		if err := s.Store.UnrevokeKey(ctx, account, fp); err != nil {
			return "", err
		}
		if s.OnRevoke != nil {
			s.OnRevoke(ctx, account, e.Name, "")
		}
	}
	e.State, e.Account, e.Cert = StateApproved, account, cert
	return e.Name, s.Store.PutEnrollment(ctx, e)
}

// EnrollDeny rechaza un pedido.
func (s *Service) EnrollDeny(ctx context.Context, account, userCode string) error {
	e, err := s.pending(ctx, account, userCode)
	if err != nil {
		return err
	}
	e.State = StateDenied
	return s.Store.PutEnrollment(ctx, e)
}

// sign emite el certificado: "esta llave es el equipo <nombre> de la cuenta <cuenta>".
// Vale CertTTL y cada equipo lo renueva solo (RenewCert). No es un acceso que caduque
// para el dueño (nadie vuelve a aprobar nada): es el tope para un equipo revocado.
func (s *Service) sign(pubKey, account, name string) (string, error) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pubKey))
	if err != nil {
		return "", err
	}
	now := time.Now()
	cert := &ssh.Certificate{
		Key:             k,
		KeyId:           signaling.DeviceID(account, name),
		CertType:        ssh.UserCert,
		ValidPrincipals: []string{account},
		ValidAfter:      uint64(now.Add(-5 * time.Minute).Unix()),
		ValidBefore:     uint64(now.Add(CertTTL).Unix()),
	}
	if err := cert.SignCert(rand.Reader, s.CA); err != nil {
		return "", fmt.Errorf("firmar el certificado: %w", err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(cert))), nil
}

// RenewCert entrega un certificado nuevo a un equipo de la cuenta que sigue vigente.
// Lo pide el propio equipo, firmando con su llave; uno revocado o quitado no puede.
func (s *Service) RenewCert(ctx context.Context, account, name string) (string, error) {
	d, err := s.own(ctx, account, name)
	if err != nil {
		return "", err
	}
	if d.Revoked {
		return "", ErrForbidden
	}
	return s.sign(d.PubKey, account, name)
}

// RevokedKeys son las huellas de las llaves que la cuenta ya no acepta (equipos
// revocados o quitados). Es la lista que manda: cada agente la pide al conectarse, cada
// tanto, y cuando recibe un aviso.
func (s *Service) RevokedKeys(ctx context.Context, account string) ([]string, error) {
	out, err := s.Store.RevokedKeys(ctx, account)
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func rfc3339(unix int64) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}

// Devices lista los equipos de la cuenta.
func (s *Service) Devices(ctx context.Context, account string) ([]DeviceInfo, error) {
	devs, online, err := s.Store.AccountDevices(ctx, account)
	if err != nil {
		return nil, err
	}
	out := make([]DeviceInfo, 0, len(devs))
	for _, d := range devs {
		out = append(out, DeviceInfo{
			Name: d.Name, Kind: d.Kind, Online: online[d.Name] && !d.Revoked, Revoked: d.Revoked,
			Fingerprint: fingerprint(d.PubKey),
			CreatedAt:   rfc3339(d.Created), LastSeen: rfc3339(d.LastSeen),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Service) own(ctx context.Context, account, name string) (signaling.Device, error) {
	if !nameRe.MatchString(name) {
		return signaling.Device{}, ErrNotFound
	}
	d, err := s.Store.Device(ctx, signaling.DeviceID(account, name))
	if err != nil {
		if errors.Is(err, signaling.ErrNotFound) {
			return signaling.Device{}, ErrNotFound
		}
		return signaling.Device{}, err
	}
	return d, nil
}

// sameKey son todas las entradas de la cuenta con la llave de d (normalmente solo d;
// más de una solo en datos anteriores a que la llave fuera única). Dejar fuera "un
// equipo" es dejar fuera su llave, se llame como se llame.
func (s *Service) sameKey(ctx context.Context, d signaling.Device) ([]signaling.Device, error) {
	devs, _, err := s.Store.AccountDevices(ctx, d.Account)
	if err != nil {
		return nil, err
	}
	out := []signaling.Device{d}
	for _, o := range devs {
		if o.PubKey == d.PubKey && o.Name != d.Name {
			out = append(out, o)
		}
	}
	return out, nil
}

// lockOut deja a un equipo fuera. El orden importa, y cada paso se puede repetir: si
// uno falla, el equipo sigue en la lista (revocado) y basta con reintentar.
//  1. Su llave queda revocada (los demás equipos la rechazan y cortan sus sesiones; el
//     servicio deja de aceptar pedidos firmados con ella).
//  2. Toda entrada con esa llave queda marcada: no puede volver a la señalización.
//  3. Se cortan sus conexiones de señalización.
//  4. Se avisa a las conexiones de la cuenta.
func (s *Service) lockOut(ctx context.Context, d signaling.Device) ([]signaling.Device, error) {
	all, err := s.sameKey(ctx, d)
	if err != nil {
		return nil, err
	}
	fp := fingerprint(d.PubKey)
	if fp != "" {
		// Hasta que venza el último certificado que pudo recibir, y un día de margen.
		if err := s.Store.RevokeKey(ctx, d.Account, fp, time.Now().Add(CertTTL+24*time.Hour).Unix()); err != nil {
			return nil, err
		}
	}
	var first error
	for _, o := range all {
		o.Revoked = true
		if err := s.Store.PutDevice(ctx, o, false); err != nil && first == nil {
			first = err
		}
	}
	// El aviso sale antes de cortar la conexión del revocado: así también le llega a él, y
	// su agente cierra las terminales que otros tengan abiertas en ese equipo. Ya está
	// marcado, así que no puede volver a conectarse. Aunque algo haya fallado, se avisa.
	if s.OnRevoke != nil {
		s.OnRevoke(ctx, d.Account, d.Name, fp)
	}
	for _, o := range all {
		if err := s.Store.DropConnections(ctx, o.ID()); err != nil && first == nil {
			first = err
		}
	}
	return all, first
}

// Revoke deja a un equipo fuera: no puede volver a la señalización ni renovar su
// certificado, y las sesiones que tenga abiertas se cortan. Sigue en la lista, marcado.
func (s *Service) Revoke(ctx context.Context, account, name string) error {
	d, err := s.own(ctx, account, name)
	if err != nil {
		return err
	}
	_, err = s.lockOut(ctx, d)
	return err
}

// Remove quita un equipo de la cuenta: lo deja fuera igual que Revoke y después lo
// borra de la lista. Su llave sigue revocada mientras su certificado pueda valer.
func (s *Service) Remove(ctx context.Context, account, name string) error {
	d, err := s.own(ctx, account, name)
	if err != nil {
		return err
	}
	all, err := s.lockOut(ctx, d)
	if err != nil {
		return err // el equipo sigue en la lista: se puede reintentar
	}
	for _, o := range all {
		if err := s.Store.DeleteDevice(ctx, o.ID()); err != nil {
			return err
		}
	}
	return nil
}
