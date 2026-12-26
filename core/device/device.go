// Package device es la identidad de ESTE equipo dentro de una cuenta: su llave (que
// nace aquí y no sale), y lo que recibió al ser aprobado (nombre, certificado, llave
// pública de la cuenta, URL de la señalización). Nada de eso último es secreto.
//
// Lo usan el agente, la CLI y la app de escritorio.
package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/account"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
	"github.com/jmbustos1/remote-dev-access/core/sshserver"
)

// DefaultAPI es el panel de producción.
const DefaultAPI = "https://app.netspider.aetern.dev"

// Config es lo que guarda un equipo inscrito (account.json).
type Config struct {
	API          string `json:"api"`           // origen del panel y la API
	SignalingURL string `json:"signaling_url"` // wss://…
	Account      string `json:"account"`
	AccountEmail string `json:"account_email"`
	Device       string `json:"device"` // nombre corto
	Cert         string `json:"cert"`   // la llave pública de este equipo, firmada por la cuenta
	CA           string `json:"ca"`     // llave pública con que firma la cuenta
}

// ID es el identificador completo del equipo ("<cuenta>/<nombre>").
func (c *Config) ID() string { return signaling.DeviceID(c.Account, c.Device) }

// CAKey es la llave pública de la cuenta.
func (c *Config) CAKey() (ssh.PublicKey, error) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.CA))
	return k, err
}

// Dir es la carpeta de configuración: ~/.config/rda, o $RDA_HOME (para tener varias
// identidades en una misma máquina, p. ej. en pruebas).
func Dir() string {
	if d := os.Getenv("RDA_HOME"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "rda")
}

func configPath(dir string) string { return filepath.Join(dir, "account.json") }

// KeyPath es la llave de este equipo. Es la misma que ya usaba el agente como llave
// del PC: los clientes que la tenían recordada la siguen reconociendo.
func KeyPath(dir string) string { return filepath.Join(dir, "host_ed25519") }

// Load lee la inscripción de este equipo. os.ErrNotExist si no está inscrito.
func Load(dir string) (*Config, error) {
	data, err := os.ReadFile(configPath(dir))
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", configPath(dir), err)
	}
	if c.Account == "" || c.Device == "" || c.SignalingURL == "" {
		return nil, fmt.Errorf("%s está incompleto: vuelve a inscribir este equipo", configPath(dir))
	}
	return &c, nil
}

// Save guarda la inscripción.
func (c *Config) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(configPath(dir), append(data, '\n'), 0o600)
}

// Forget borra la inscripción de este equipo (la llave se conserva).
func Forget(dir string) error {
	err := os.Remove(configPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Key carga (o crea) la llave de este equipo. Devuelve también la privada en PEM
// (para el cliente SSH) y la pública en una línea.
func Key(dir string) (signer ssh.Signer, privPEM, pub string, err error) {
	if signer, err = sshserver.LoadOrCreateHostKey(KeyPath(dir)); err != nil {
		return nil, "", "", err
	}
	data, err := os.ReadFile(KeyPath(dir))
	if err != nil {
		return nil, "", "", err
	}
	return signer, string(data), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}

// Client habla con la API de cuentas.
type Client struct {
	API  string
	HTTP *http.Client
}

func (c *Client) do(ctx context.Context, method, path string, in, out any, sign func(*http.Request, []byte) error) error {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	r, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.API, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	if sign != nil {
		if err := sign(r, body); err != nil {
			return err
		}
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(r)
	if err != nil {
		return fmt.Errorf("no se pudo hablar con %s: %w", c.API, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusGone {
		return ErrGone
	}
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("%s respondió %d", c.API, resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Start pide inscribir este equipo y devuelve los códigos.
func (c *Client) Start(ctx context.Context, name, kind, pub string) (account.EnrollCodes, error) {
	var codes account.EnrollCodes
	err := c.do(ctx, http.MethodPost, "/api/enroll/start", map[string]string{"name": name, "kind": kind, "pubkey": pub}, &codes, nil)
	return codes, err
}

// Wait pregunta hasta que el dueño apruebe (o rechace, o venza) y devuelve la
// inscripción lista para guardar.
func (c *Client) Wait(ctx context.Context, codes account.EnrollCodes) (*Config, error) {
	every := time.Duration(max(codes.Interval, 1)) * time.Second
	failures := 0
	for {
		var res account.EnrollResult
		if err := c.do(ctx, http.MethodPost, "/api/enroll/poll", map[string]string{"device_code": codes.DeviceCode}, &res, nil); err != nil {
			// Un corte de red no anula el pedido: se sigue preguntando. Solo se abandona
			// si falla muchas veces seguidas (el pedido igual vence solo en el servidor).
			if failures++; failures > 20 || ctx.Err() != nil {
				return nil, err
			}
			select {
			case <-time.After(every):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		failures = 0
		switch res.State {
		case account.StateApproved:
			return &Config{API: c.API, SignalingURL: res.SignalingURL, Account: res.Account, AccountEmail: res.AccountEmail,
				Device: res.Device, Cert: res.Cert, CA: res.CA}, nil
		case account.StateDenied:
			return nil, errors.New("la inscripción fue rechazada")
		case account.StateExpired:
			return nil, errors.New("el código venció sin que lo aprobaran: inténtalo de nuevo")
		}
		select {
		case <-time.After(every):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Signed hace un pedido a la API en nombre de la cuenta, firmado con la llave de
// este equipo (aprobar otro equipo, listar, revocar).
func (c *Client) Signed(ctx context.Context, cfg *Config, signer ssh.Signer, method, path string, in, out any) error {
	return c.do(ctx, method, path, in, out, func(r *http.Request, body []byte) error {
		return account.SignRequest(r, cfg.ID(), signer, body)
	})
}

// CertExpiresSoon dice si conviene renovar el certificado: le queda menos de la mitad
// de su vida, ya venció, no se puede leer, o es de los antiguos sin vencimiento.
func CertExpiresSoon(cert string) bool {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(cert))
	c, ok := k.(*ssh.Certificate)
	if err != nil || !ok || c.ValidBefore == ssh.CertTimeInfinity {
		return true
	}
	return time.Until(time.Unix(int64(c.ValidBefore), 0)) < account.CertTTL/2
}

// Renew pide un certificado nuevo si al actual le queda poco y lo guarda. Sin red se
// sigue con el que hay (si ya venció, el otro equipo lo rechazará con un mensaje claro).
func (c *Client) Renew(ctx context.Context, cfg *Config, signer ssh.Signer, dir string) error {
	if !CertExpiresSoon(cfg.Cert) {
		return nil
	}
	var out struct{ Cert string }
	if err := c.Signed(ctx, cfg, signer, http.MethodPost, "/api/devices/cert", nil, &out); err != nil {
		return err
	}
	cfg.Cert = out.Cert
	return cfg.Save(dir)
}

// ErrGone: la cuenta respondió que este equipo ya no es suyo (lo quitaron, lo revocaron o
// se inscribió de nuevo con otro nombre). Es definitivo, no un fallo de red.
var ErrGone = errors.New("este equipo ya no es parte de la cuenta")

// Revocations son las llaves que la cuenta ya no acepta, vistas desde este equipo. La
// lista que manda es la de la cuenta (Sync); los avisos que llegan por la señalización
// la adelantan. Se guarda en disco para sobrevivir a un reinicio.
type Revocations struct {
	path string
	// syncMu: una actualización a la vez. Dos solapadas podían borrar una revocación
	// reciente (la segunda la anotaba como "de la cuenta" y la primera, con una lista
	// anterior, la descartaba).
	syncMu sync.Mutex
	mu     sync.Mutex
	// huella "SHA256:…" → cuándo la anotó un aviso (cero = vino en la lista de la cuenta)
	keys map[string]time.Time
	// gone: la cuenta dijo que ESTE equipo ya no es suyo. Mientras dure, toda llave cuenta
	// como revocada: no entra nadie y lo abierto se cierra (ver Sync).
	gone bool
}

// LoadRevocations lee revoked.json de la carpeta de configuración.
func LoadRevocations(dir string) *Revocations {
	r := &Revocations{path: filepath.Join(dir, "revoked.json"), keys: map[string]time.Time{}}
	var list []string
	if data, err := os.ReadFile(r.path); err == nil && json.Unmarshal(data, &list) == nil {
		for _, k := range list {
			r.keys[k] = time.Time{}
		}
	}
	return r
}

// Has dice si esa llave está revocada.
func (r *Revocations) Has(keyFingerprint string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.keys[keyFingerprint]
	return ok || r.gone
}

// Gone dice si la cuenta ya no reconoce a este equipo.
func (r *Revocations) Gone() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gone
}

func (r *Revocations) saveLocked() {
	list := make([]string, 0, len(r.keys))
	for k := range r.keys {
		list = append(list, k)
	}
	sort.Strings(list)
	data, _ := json.Marshal(list)
	os.WriteFile(r.path, data, 0o600)
}

// Add suma una llave revocada (por un aviso).
func (r *Revocations) Add(keyFingerprint string) {
	if keyFingerprint == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys[keyFingerprint] = time.Now()
	r.saveLocked()
}

// Sync trae la lista de la cuenta y reemplaza la local, conservando solo lo que un aviso
// haya anotado DURANTE la consulta (la respuesta pudo armarse antes). Lo anotado antes
// de empezar ya está en la lista de la cuenta si sigue vigente: la cuenta escribe la
// llave revocada antes de avisar. Por eso una llave que la cuenta volvió a aceptar (el
// mismo equipo que salió y volvió a entrar) se olvida aquí.
func (r *Revocations) Sync(ctx context.Context, c *Client, cfg *Config, signer ssh.Signer) error {
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	start := time.Now()
	var out struct{ Revoked []string }
	if err := c.Signed(ctx, cfg, signer, http.MethodGet, "/api/devices/revoked", nil, &out); err != nil {
		if errors.Is(err, ErrGone) {
			// Sin lista que aplicar, este equipo no puede saber a quién dejar entrar: se
			// cierra del todo. Un fallo pasajero (red, servidor) no llega aquí.
			r.mu.Lock()
			r.gone = true
			r.mu.Unlock()
		}
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gone = false
	next := map[string]time.Time{}
	for _, k := range out.Revoked {
		next[k] = time.Time{}
	}
	for k, at := range r.keys {
		if at.After(start) {
			next[k] = at
		}
	}
	r.keys = next
	r.saveLocked()
	return nil
}

// Notice interpreta un aviso "revoked" de la señalización. ok=false si no era un aviso.
// Si trae una llave, queda anotada y cut dice de qué equipo hay que cortar las sesiones
// ahora; en todos los casos conviene volver a pedir la lista (Sync).
func (r *Revocations) Notice(in signaling.Incoming) (cut string, ok bool) {
	if in.Type != "revoked" {
		return "", false
	}
	var n signaling.RevokedNotice
	if json.Unmarshal(in.Data, &n) != nil {
		return "", false
	}
	if n.Key == "" {
		return "", true // la lista cambió (p. ej. una llave volvió a valer): solo volver a pedirla
	}
	r.Add(n.Key)
	return n.Name, true
}

// Signaling arma la conexión de señalización de este equipo. role "" = agente;
// signaling.RoleClient = cliente (convive con el agente).
func (c *Config) Signaling(signer ssh.Signer, role string) signaling.ClientConfig {
	return signaling.ClientConfig{URL: c.SignalingURL, Device: c.ID(), Signer: signer, Role: role}
}
