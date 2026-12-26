package mobile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/account"
	"github.com/jmbustos1/remote-dev-access/core/rendezvous"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// Cuenta: el teléfono se inscribe igual que un PC (ver core/account). Su llave nace
// en el teléfono y no sale de él; por la red van la pública y códigos que vencen.

func apiCall(ctx context.Context, api, method, path string, in, out any, sign func(*http.Request, []byte) error) error {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	r, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(api, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	if sign != nil {
		if err := sign(r, body); err != nil {
			return err
		}
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(r)
	if err != nil {
		return fmt.Errorf("no se pudo hablar con el servidor: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("el servidor respondió %d", resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// EnrollCodes es lo que recibe el teléfono al pedir entrar a una cuenta.
type EnrollCodes struct {
	DeviceCode string // solo para este teléfono: con él pregunta el resultado
	UserCode   string // el que se compara con la página de aprobación
	VerifyURL  string // página de aprobación, con el código ya puesto
	ExpiresIn  int
	Interval   int // segundos entre preguntas
}

// EnrollStart pide inscribir este teléfono. ticket es el del QR del panel ("" si no
// se llegó por un QR: entonces se aprueba en VerifyURL).
func EnrollStart(api, name, publicKey, ticket string) (*EnrollCodes, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var c account.EnrollCodes
	in := map[string]string{"name": name, "kind": signaling.KindPhone, "pubkey": publicKey, "ticket": ticket}
	if err := apiCall(ctx, api, http.MethodPost, "/api/enroll/start", in, &c, nil); err != nil {
		return nil, err
	}
	return &EnrollCodes{DeviceCode: c.DeviceCode, UserCode: c.UserCode, VerifyURL: c.VerifyURLComplete,
		ExpiresIn: c.ExpiresIn, Interval: max(c.Interval, 1)}, nil
}

// Enrollment es la respuesta a "¿ya me aprobaron?". State: pending, approved,
// denied o expired; el resto viene solo con approved.
type Enrollment struct {
	State        string
	Account      string
	AccountEmail string
	Device       string
	Cert         string
	CA           string
	SignalingURL string
}

// EnrollPoll pregunta una vez por el resultado.
func EnrollPoll(api, deviceCode string) (*Enrollment, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var r account.EnrollResult
	if err := apiCall(ctx, api, http.MethodPost, "/api/enroll/poll", map[string]string{"device_code": deviceCode}, &r, nil); err != nil {
		return nil, err
	}
	return &Enrollment{State: r.State, Account: r.Account, AccountEmail: r.AccountEmail, Device: r.Device,
		Cert: r.Cert, CA: r.CA, SignalingURL: r.SignalingURL}, nil
}

// LeaveAccount quita este teléfono de su cuenta (firmado con su llave).
func LeaveAccount(api, accountID, device, privPEM string) error {
	signer, err := ssh.ParsePrivateKey([]byte(privPEM))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return apiCall(ctx, api, http.MethodPost, "/api/devices/remove", map[string]string{"name": device}, nil,
		func(r *http.Request, body []byte) error {
			return account.SignRequest(r, signaling.DeviceID(accountID, device), signer, body)
		})
}

// CertNeedsRenewal dice si conviene pedir un certificado nuevo (al actual le queda
// poco, venció o es de los antiguos sin vencimiento).
func CertNeedsRenewal(cert string) bool {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(cert))
	c, ok := k.(*ssh.Certificate)
	if err != nil || !ok || c.ValidBefore == ssh.CertTimeInfinity {
		return true
	}
	return time.Until(time.Unix(int64(c.ValidBefore), 0)) < account.CertTTL/2
}

// RenewCert pide un certificado nuevo para este teléfono, firmando con su llave. Un
// teléfono quitado de la cuenta no puede: el servidor responde que no está autorizado.
func RenewCert(api, accountID, device, privPEM string) (string, error) {
	signer, err := ssh.ParsePrivateKey([]byte(privPEM))
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var out struct{ Cert string }
	err = apiCall(ctx, api, http.MethodPost, "/api/devices/cert", nil, &out,
		func(r *http.Request, body []byte) error {
			return account.SignRequest(r, signaling.DeviceID(accountID, device), signer, body)
		})
	return out.Cert, err
}

// StartSignalAccount conecta a la señalización como equipo de una cuenta: sin token,
// firmando el reto del servidor con la llave del teléfono.
func StartSignalAccount(url, accountID, device, privPEM string, l SignalListener) (*SignalClient, error) {
	signer, err := ssh.ParsePrivateKey([]byte(privPEM))
	if err != nil {
		return nil, fmt.Errorf("llave del teléfono inválida: %w", err)
	}
	c := &SignalClient{l: l}
	c.d = rendezvous.NewDialer(rendezvous.DialerConfig{
		Signaling: signaling.ClientConfig{
			URL: url, Device: signaling.DeviceID(accountID, device), Signer: signer,
			OnState: l.OnSignalState,
		},
	})
	return c, nil
}

// LoginAndEnroll inscribe este teléfono iniciando sesión aquí mismo: entra con correo
// y contraseña, pide la inscripción, la aprueba con esa sesión y la cierra. La
// contraseña solo viaja al servidor (por HTTPS) y no se guarda en el teléfono: lo
// que queda es la llave del teléfono y su certificado.
func LoginAndEnroll(api, email, password, name, publicKey string) (*Enrollment, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Timeout: 20 * time.Second, Jar: jar}
	call := func(path string, in, out any) error {
		body, _ := json.Marshal(in)
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(api, "/")+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		r.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(r)
		if err != nil {
			return fmt.Errorf("no se pudo hablar con el servidor: %w", err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode != http.StatusOK {
			var e struct{ Error string }
			if json.Unmarshal(data, &e) == nil && e.Error != "" {
				return errors.New(e.Error)
			}
			return fmt.Errorf("el servidor respondió %d", resp.StatusCode)
		}
		if out != nil {
			return json.Unmarshal(data, out)
		}
		return nil
	}
	if err := call("/api/auth/login", map[string]string{"email": email, "password": password}, nil); err != nil {
		return nil, err
	}
	defer call("/api/auth/logout", nil, nil) // la sesión solo sirvió para aprobar este teléfono
	var codes account.EnrollCodes
	in := map[string]string{"name": name, "kind": signaling.KindPhone, "pubkey": publicKey}
	if err := call("/api/enroll/start", in, &codes); err != nil {
		return nil, err
	}
	if err := call("/api/enroll/approve", map[string]string{"code": codes.UserCode}, nil); err != nil {
		return nil, err
	}
	var r account.EnrollResult
	if err := call("/api/enroll/poll", map[string]string{"device_code": codes.DeviceCode}, &r); err != nil {
		return nil, err
	}
	if r.State != account.StateApproved {
		return nil, errors.New("el servidor no confirmó la inscripción: inténtalo de nuevo")
	}
	return &Enrollment{State: r.State, Account: r.Account, AccountEmail: r.AccountEmail, Device: r.Device,
		Cert: r.Cert, CA: r.CA, SignalingURL: r.SignalingURL}, nil
}
