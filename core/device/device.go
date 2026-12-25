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
	"strings"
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
	for {
		var res account.EnrollResult
		if err := c.do(ctx, http.MethodPost, "/api/enroll/poll", map[string]string{"device_code": codes.DeviceCode}, &res, nil); err != nil {
			return nil, err
		}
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

// Signaling arma la conexión de señalización de este equipo. role "" = agente;
// signaling.RoleClient = cliente (convive con el agente).
func (c *Config) Signaling(signer ssh.Signer, role string) signaling.ClientConfig {
	return signaling.ClientConfig{URL: c.SignalingURL, Device: c.ID(), Signer: signer, Role: role}
}
