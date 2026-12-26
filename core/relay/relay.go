// Package relay es el último escalón de la conexión: cuando ningún camino
// directo funciona (los dos lados con NAT simétrico, por ejemplo), los dos le
// escriben HACIA AFUERA a un servidor con IP pública, y ese servidor reenvía los
// paquetes de uno al otro. Ningún NAT bloquea eso.
//
// Paquete a paquete:
//
//  1. Cada lado pide por la señalización una credencial para su sesión:
//     vencimiento + HMAC(secreto, sesión|vencimiento). El secreto lo comparten
//     solo la señalización y el relay; los clientes nunca lo ven.
//  2. Cada lado manda desde el socket de su sesión:
//     "RDA1 BIND <sesión> <a|b> <vencimiento> <mac>"
//     El relay verifica el MAC y anota: esa IP:puerto es el lado a (o b) de la sesión.
//     Responde "RDA1 BOUND <sesión>".
//  3. Desde ahí, todo lo que llega de un lado se reenvía tal cual al otro:
//     los PING/PONG del punching y los paquetes QUIC.
//
// El relay no puede leer nada: dentro de QUIC va SSH, cifrado de punta a punta
// entre los dos equipos. Solo ve tamaños, tiempos y las dos direcciones.
package relay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmbustos1/remote-dev-access/core/logx"
)

const magic = "RDA1 "

// Lados de una sesión: quien llama (a) y el agente (b).
const (
	SideDialer   = "a"
	SideListener = "b"
)

// Token es la credencial de una sesión: solo quien conoce secret puede crearla.
func Token(secret []byte, session string, exp int64) string {
	h := hmac.New(sha256.New, secret)
	fmt.Fprintf(h, "%s|%d", session, exp)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// ValidSession: letras, números y guiones, hasta 40 caracteres. La sesión viaja
// en texto dentro del paquete BIND, separada por espacios.
func ValidSession(s string) bool {
	if s == "" || len(s) > 40 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// BindPacket es lo que un lado le manda al relay para registrarse.
func BindPacket(session, side string, exp int64, mac string) []byte {
	return []byte(fmt.Sprintf("%sBIND %s %s %d %s", magic, session, side, exp, mac))
}

// Conn es lo que el servidor necesita de un socket UDP (*net.UDPConn lo cumple;
// los tests usan la red simulada de core/natsim).
type Conn interface {
	ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error)
	WriteToUDPAddrPort(b []byte, addr netip.AddrPort) (int, error)
}

// Server reenvía paquetes entre los dos lados de cada sesión.
type Server struct {
	Secret      []byte
	MaxSessions int           // tope de sesiones simultáneas (0 = 500)
	SessionIdle time.Duration // se olvida una sesión sin tráfico (0 = 3 min)

	mu       sync.Mutex
	sessions map[string]*session
	addrs    map[netip.AddrPort]peer
	lastUse  time.Time // último paquete válido (o el arranque): ver IdleSince
	packets  uint64
	bytes    uint64
}

type session struct {
	addr [2]netip.AddrPort
	seen time.Time
}

type peer struct {
	session string
	side    int
}

func (s *Server) init() {
	if s.sessions == nil {
		s.sessions = map[string]*session{}
		s.addrs = map[netip.AddrPort]peer{}
		s.lastUse = time.Now()
	}
	if s.MaxSessions == 0 {
		s.MaxSessions = 500
	}
	if s.SessionIdle == 0 {
		s.SessionIdle = 3 * time.Minute
	}
}

// Serve atiende el socket hasta que se cierre.
func (s *Server) Serve(conn Conn) error {
	if len(s.Secret) < 16 {
		return errors.New("relay: el secreto debe tener al menos 16 bytes")
	}
	s.mu.Lock()
	s.init()
	s.mu.Unlock()

	buf := make([]byte, 2048)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		pkt := buf[:n]
		if strings.HasPrefix(string(pkt[:min(n, 10)]), magic+"BIND ") {
			if reply := s.bind(string(pkt[len(magic):]), from); reply != nil {
				conn.WriteToUDPAddrPort(reply, from)
			}
			continue
		}
		if to, ok := s.route(from, n); ok {
			conn.WriteToUDPAddrPort(pkt, to)
		}
	}
}

// bind procesa "BIND <sesión> <lado> <vencimiento> <mac>". Devuelve la respuesta, o nil si se rechaza.
func (s *Server) bind(body string, from netip.AddrPort) []byte {
	log := logx.For(logx.StageRelay)
	f := strings.Fields(body)
	if len(f) != 5 || !ValidSession(f[1]) || (f[2] != SideDialer && f[2] != SideListener) {
		return nil
	}
	id, side := f[1], 0
	if f[2] == SideListener {
		side = 1
	}
	exp, err := strconv.ParseInt(f[3], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return nil // vencida: no se responde (no dar pistas a quien prueba)
	}
	if !hmac.Equal([]byte(Token(s.Secret, id, exp)), []byte(f[4])) {
		log.Warn("BIND con credencial inválida", "from", from)
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	ses := s.sessions[id]
	if ses == nil {
		if len(s.sessions) >= s.MaxSessions {
			log.Warn("relay lleno: sesión rechazada", "sesiones", len(s.sessions))
			return nil
		}
		ses = &session{}
		s.sessions[id] = ses
		log.Info("sesión nueva en el relay", "session", id, "sesiones", len(s.sessions))
	}
	me := peer{id, side}
	if old := ses.addr[side]; old != from || s.addrs[from] != me {
		// Primera vez, el NAT de ese lado cambió de puerto, o la dirección se la había
		// llevado otra sesión: vale lo que dice este BIND.
		if s.addrs[old] == me {
			delete(s.addrs, old)
		}
		// Si esa dirección era de otra sesión (la misma IP:puerto reusada), allá deja de
		// valer: una dirección pertenece a una sola sesión.
		if prev, ok := s.addrs[from]; ok && prev != me {
			if ps := s.sessions[prev.session]; ps != nil {
				ps.addr[prev.side] = netip.AddrPort{}
			}
		}
		ses.addr[side] = from
		s.addrs[from] = me
		log.Info("lado registrado", "session", id, "lado", f[2], "from", from, "completo", ses.addr[0].IsValid() && ses.addr[1].IsValid())
	}
	ses.seen = time.Now()
	s.lastUse = ses.seen
	return []byte(magic + "BOUND " + id)
}

// route dice a quién reenviar un paquete que llegó desde from.
func (s *Server) route(from netip.AddrPort, n int) (netip.AddrPort, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.addrs[from]
	if !ok {
		return netip.AddrPort{}, false // nadie registrado desde ahí: se descarta
	}
	ses := s.sessions[p.session]
	to := ses.addr[1-p.side]
	if !to.IsValid() {
		return netip.AddrPort{}, false // el otro lado todavía no llega
	}
	ses.seen = time.Now()
	s.lastUse = ses.seen
	s.packets++
	s.bytes += uint64(n)
	return to, true
}

// Sweep olvida las sesiones sin tráfico. Llamarlo cada tanto (lo hace Run).
func (s *Server) Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	for id, ses := range s.sessions {
		if time.Since(ses.seen) > s.SessionIdle {
			// Solo las direcciones que siguen siendo suyas: una sesión nueva pudo reusarlas.
			for side, a := range ses.addr {
				if s.addrs[a] == (peer{id, side}) {
					delete(s.addrs, a)
				}
			}
			delete(s.sessions, id)
			logx.For(logx.StageRelay).Info("sesión terminada en el relay", "session", id, "quedan", len(s.sessions))
		}
	}
}

// Stats: sesiones activas, paquetes y bytes reenviados, y hace cuánto no hay tráfico.
func (s *Server) Stats() (sessions int, packets, bytes uint64, idle time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	return len(s.sessions), s.packets, s.bytes, time.Since(s.lastUse)
}
