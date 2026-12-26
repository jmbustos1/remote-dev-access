package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/jmbustos1/remote-dev-access/core/punch"
	"github.com/jmbustos1/remote-dev-access/core/rendezvous"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// SignalListener lo implementa Kotlin para seguir la señalización.
type SignalListener interface {
	// OnSignalState: "connecting", "connected" o "disconnected: <motivo>".
	OnSignalState(state string)
	// OnDevices: JSON [{"name":"pc-casa","kind":"pc","online":true}, ...]
	OnDevices(devicesJSON string)
}

// SignalClient es la conexión de la app con la señalización (se reconecta sola).
type SignalClient struct {
	d *rendezvous.Dialer
	l SignalListener

	mu     sync.Mutex
	cancel context.CancelFunc // del intento de conexión en curso
}

// StartSignal conecta con la señalización en segundo plano.
func StartSignal(url, device, token string, l SignalListener) *SignalClient {
	c := &SignalClient{l: l}
	c.d = rendezvous.NewDialer(rendezvous.DialerConfig{
		Signaling: signaling.ClientConfig{
			URL: url, Device: device, Token: token,
			OnState: l.OnSignalState,
		},
	})
	return c
}

// RefreshDevices pide la lista de dispositivos; la respuesta llega por OnDevices.
func (c *SignalClient) RefreshDevices() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		devs, err := c.d.Devices(ctx)
		if err != nil {
			return // el estado de la conexión ya se informa por OnSignalState
		}
		if devs == nil {
			devs = []signaling.DeviceStatus{}
		}
		b, _ := json.Marshal(devs)
		c.l.OnDevices(string(b))
	}()
}

// Connect arma la sesión con pc vía señalización + hole punching. Bloquea hasta
// conectar o fallar: llamarlo fuera del hilo de UI. Un Connect nuevo, o Cancel, detiene
// al que esté en curso: si siguiera, su segunda oferta haría que el PC cerrara la sesión
// que se abrió después.
//
// Si la sesión se cierra sola más tarde (el equipo salió de la cuenta, p. ej.), l recibe
// un evento "closed". No lo recibe cuando la cierra la app con Close.
func (c *SignalClient) Connect(pc string, l PunchListener) (*PunchSession, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	c.mu.Lock()
	if c.cancel != nil {
		c.cancel()
	}
	c.cancel = cancel
	c.mu.Unlock()
	s, err := c.d.Connect(ctx, pc, func(e punch.Event) {
		addr := ""
		if e.Addr.IsValid() {
			addr = e.Addr.String()
		}
		l.OnPunchEvent(e.Kind.String(), addr, e.RTT.Milliseconds(), e.Text)
	})
	if err != nil {
		if ctx.Err() == context.Canceled {
			return nil, errors.New("conexión cancelada")
		}
		return nil, err
	}
	if ctx.Err() == context.Canceled { // cancelado justo al conectar
		s.Close()
		return nil, errors.New("conexión cancelada")
	}
	p := &PunchSession{s: s}
	go func() {
		<-s.Done()
		if !p.closedByApp.Load() {
			l.OnPunchEvent("closed", "", 0, "la sesión se cerró: el equipo ya no está en la cuenta o se cortó el canal")
		}
	}()
	return p, nil
}

// Cancel detiene el intento de conexión en curso, si hay uno.
func (c *SignalClient) Cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
}

// Close desconecta de la señalización (no cierra sesiones ya establecidas).
func (c *SignalClient) Close() { c.d.Close() }
