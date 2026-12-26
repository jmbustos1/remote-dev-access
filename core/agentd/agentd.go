// Package agentd es el agente como pieza que se enciende y se apaga: lo usa la app de
// escritorio para su interruptor "Acceso remoto". Solo trabaja con equipos inscritos
// en una cuenta (ver core/device); el agente heredado, con token, es agent/main.go.
package agentd

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/device"
	"github.com/jmbustos1/remote-dev-access/core/logx"
	"github.com/jmbustos1/remote-dev-access/core/punch"
	"github.com/jmbustos1/remote-dev-access/core/rendezvous"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
	"github.com/jmbustos1/remote-dev-access/core/sshserver"
	"github.com/jmbustos1/remote-dev-access/core/tunnel"
)

// Estados de la señalización.
const (
	SignalingOff        = "off"
	SignalingConnecting = "connecting"
	SignalingConnected  = "connected"
)

// SessionInfo es alguien conectado a este equipo.
type SessionInfo struct {
	From    string    `json:"from"`
	Since   time.Time `json:"since"`
	Path    string    `json:"path"` // "direct" o "relay"
	RTTms   int64     `json:"rtt_ms"`
	session *punch.Session
}

// Agent atiende conexiones entrantes mientras está encendido.
type Agent struct {
	dir string

	mu        sync.Mutex
	listener  *rendezvous.Listener
	cancel    context.CancelFunc
	signaling string
	sessions  map[*punch.Session]*SessionInfo
}

func New(dir string) *Agent {
	return &Agent{dir: dir, signaling: SignalingOff, sessions: map[*punch.Session]*SessionInfo{}}
}

// Running dice si el acceso remoto está encendido.
func (a *Agent) Running() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.listener != nil
}

// Signaling es el estado de la conexión con la señalización.
func (a *Agent) Signaling() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.signaling
}

// Sessions lista quién está conectado ahora, del más antiguo al más nuevo.
func (a *Agent) Sessions() []SessionInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]SessionInfo, 0, len(a.sessions))
	for s, info := range a.sessions {
		i := *info
		i.Path = "direct"
		if s.Relayed() {
			i.Path = "relay"
		}
		out = append(out, i)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

// Start enciende el acceso remoto. Error si este equipo no está inscrito.
func (a *Agent) Start() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listener != nil {
		return nil
	}
	cfg, err := device.Load(a.dir)
	if err != nil {
		return errors.New("este equipo no está inscrito en una cuenta")
	}
	signer, _, _, err := device.Key(a.dir)
	if err != nil {
		return err
	}
	ca, err := cfg.CAKey()
	if err != nil {
		return errors.New("la inscripción de este equipo está dañada: vuelve a agregarlo")
	}
	if _, err := sshserver.SetupTmux(a.dir); err != nil {
		return err
	}
	revoked := device.LoadRevocations(a.dir)
	srv := sshserver.New(sshserver.Config{
		HostKey: signer,
		Revoked: revoked.Has,
		// Heredado: un archivo que no existe = ninguna llave suelta. Solo la cuenta.
		AuthorizedKeysFile: a.dir + "/authorized_keys",
		Trust:              func() (ssh.PublicKey, string) { return ca, cfg.Account },
	})
	ctx, cancel := context.WithCancel(context.Background())
	// enforce corta lo abierto con una llave revocada; syncRevoked trae la lista de la
	// cuenta (la que manda) y la aplica.
	enforce := func() {
		if n := srv.CloseRevoked(); n > 0 {
			logx.For(logx.StageSSH).Warn("terminales cerradas: su equipo fue quitado de la cuenta", "conexiones", n)
		}
	}
	syncRevoked := func() {
		sctx, scancel := context.WithTimeout(ctx, 20*time.Second)
		defer scancel()
		if err := revoked.Sync(sctx, &device.Client{API: cfg.API}, cfg, signer); errors.Is(err, device.ErrGone) {
			logx.For(logx.StageSignaling).Error("la cuenta ya no reconoce a este equipo: nadie puede entrar y lo abierto se cierra")
		}
		enforce() // también si falló: lo que ya se sabe revocado se corta igual
	}
	sig := cfg.Signaling(signer, "")
	sig.OnState = func(s string) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.cancel == nil { // ya se apagó
			return
		}
		switch {
		case s == "connected":
			a.signaling = SignalingConnected
			go syncRevoked()
		default:
			a.signaling = SignalingConnecting
		}
	}
	// Un aviso de la cuenta: cortar ya lo del equipo revocado y volver a pedir la lista.
	sig.OnMessage = func(in signaling.Incoming) {
		who, ok := revoked.Notice(in)
		if !ok {
			return
		}
		a.mu.Lock()
		l := a.listener
		a.mu.Unlock()
		// Primero la terminal por SSH (el otro lado se entera al instante); el canal, después.
		enforce()
		if who != "" && l != nil {
			time.AfterFunc(time.Second, func() { l.CloseFrom(who) })
		}
		go syncRevoked()
	}
	go func() { // por si se perdió un aviso: la lista de la cuenta, cada 10 min
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				syncRevoked()
			case <-ctx.Done():
				return
			}
		}
	}()
	a.cancel, a.signaling = cancel, SignalingConnecting
	a.listener = rendezvous.Listen(rendezvous.ListenerConfig{
		Signaling: sig,
		UPnP:      true,
		OnEvent: func(from string, s *punch.Session, e punch.Event) {
			if e.Kind != punch.EvConnected || s == nil {
				return
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			if info, ok := a.sessions[s]; ok {
				info.RTTms = e.RTT.Milliseconds()
				return
			}
			// "macbook~315f63" es una conexión de cliente del equipo macbook: se muestra el equipo.
			name, _, _ := strings.Cut(from, "~")
			a.sessions[s] = &SessionInfo{From: name, Since: time.Now(), RTTms: e.RTT.Milliseconds()}
			go func() {
				<-s.Done()
				a.mu.Lock()
				delete(a.sessions, s)
				a.mu.Unlock()
			}()
		},
		OnSession: func(from string, s *punch.Session) {
			if err := tunnel.Serve(ctx, s, func(st tunnel.Stream) { srv.Handle(st) }); err != nil && !tunnel.IsClosed(err) {
				logx.For(logx.StageTunnel).Info("canal QUIC terminado", "from", from, "motivo", err)
			}
		},
	})
	logx.For(logx.StageSignaling).Info("acceso remoto encendido", "device", cfg.Device, "cuenta", cfg.AccountEmail)
	return nil
}

// Stop apaga el acceso remoto y corta las sesiones abiertas.
func (a *Agent) Stop() {
	a.mu.Lock()
	l, cancel := a.listener, a.cancel
	a.listener, a.cancel, a.signaling = nil, nil, SignalingOff
	a.mu.Unlock()
	if l == nil {
		return
	}
	cancel()
	l.Close()
	logx.For(logx.StageSignaling).Info("acceso remoto apagado")
}
