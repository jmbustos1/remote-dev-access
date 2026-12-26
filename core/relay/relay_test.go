package relay

import (
	"net"
	"net/netip"
	"testing"
	"time"
)

var secret = []byte("un-secreto-de-prueba-largo")

func start(t *testing.T, idle ...time.Duration) (*Server, netip.AddrPort) {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	s := &Server{Secret: secret}
	if len(idle) > 0 {
		s.SessionIdle = idle[0]
	}
	go s.Serve(c)
	return s, c.LocalAddr().(*net.UDPAddr).AddrPort()
}

func client(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// recv devuelve el próximo paquete, o "" si no llega nada en un rato.
func recv(c *net.UDPConn) string {
	buf := make([]byte, 2048)
	c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	n, _, err := c.ReadFromUDPAddrPort(buf)
	if err != nil {
		return ""
	}
	return string(buf[:n])
}

func TestRelayForwardsBetweenBoundSides(t *testing.T) {
	srv, addr := start(t)
	exp := time.Now().Add(time.Minute).Unix()
	mac := Token(secret, "s1", exp)
	a, b := client(t), client(t)

	a.WriteToUDPAddrPort(BindPacket("s1", SideDialer, exp, mac), addr)
	if got := recv(a); got != "RDA1 BOUND s1" {
		t.Fatalf("respuesta al BIND de a: %q", got)
	}
	// Con un solo lado registrado, los paquetes no van a ninguna parte.
	a.WriteToUDPAddrPort([]byte("RDA1 PING x 1"), addr)
	b.WriteToUDPAddrPort(BindPacket("s1", SideListener, exp, mac), addr)
	if got := recv(b); got != "RDA1 BOUND s1" {
		t.Fatalf("respuesta al BIND de b: %q", got)
	}

	a.WriteToUDPAddrPort([]byte("RDA1 PING x 2"), addr)
	if got := recv(b); got != "RDA1 PING x 2" {
		t.Errorf("b recibió %q", got)
	}
	b.WriteToUDPAddrPort([]byte{0x40, 0x01, 0x02, 0xff}, addr) // datos binarios (QUIC)
	if got := recv(a); got != string([]byte{0x40, 0x01, 0x02, 0xff}) {
		t.Errorf("a recibió %q", got)
	}
	if n, pk, _, _ := srv.Stats(); n != 1 || pk != 2 {
		t.Errorf("stats: %d sesiones, %d paquetes", n, pk)
	}
}

func TestRelayRejectsBadCredentialsAndStrangers(t *testing.T) {
	_, addr := start(t)
	exp := time.Now().Add(time.Minute).Unix()
	mac := Token(secret, "s1", exp)
	a, b, x := client(t), client(t), client(t)

	for name, pkt := range map[string][]byte{
		"mac de otra sesión":   BindPacket("s2", SideDialer, exp, mac),
		"vencida":              BindPacket("s1", SideDialer, time.Now().Add(-time.Second).Unix(), Token(secret, "s1", time.Now().Add(-time.Second).Unix())),
		"vencimiento cambiado": BindPacket("s1", SideDialer, exp+3600, mac),
		"lado inválido":        BindPacket("s1", "c", exp, mac),
		"sesión rara":          BindPacket("s1;x", SideDialer, exp, mac),
	} {
		x.WriteToUDPAddrPort(pkt, addr)
		if got := recv(x); got != "" {
			t.Errorf("%s: el relay respondió %q", name, got)
		}
	}

	a.WriteToUDPAddrPort(BindPacket("s1", SideDialer, exp, mac), addr)
	b.WriteToUDPAddrPort(BindPacket("s1", SideListener, exp, mac), addr)
	recv(a)
	recv(b)
	// Un tercero sin registrar no puede meter paquetes en la sesión.
	x.WriteToUDPAddrPort([]byte("intruso"), addr)
	if got := recv(b); got != "" {
		t.Errorf("b recibió de un extraño: %q", got)
	}
}

func TestSweepForgetsIdleSessions(t *testing.T) {
	srv, addr := start(t, 50*time.Millisecond)
	exp := time.Now().Add(time.Minute).Unix()
	a := client(t)
	a.WriteToUDPAddrPort(BindPacket("s1", SideDialer, exp, Token(secret, "s1", exp)), addr)
	recv(a)
	time.Sleep(80 * time.Millisecond)
	srv.Sweep()
	if n, _, _, _ := srv.Stats(); n != 0 {
		t.Errorf("quedan %d sesiones", n)
	}
}

// Una dirección pertenece a una sola sesión: si un cliente reusa su IP:puerto en una
// sesión nueva, limpiar la vieja no puede dejar muda a la nueva.
func TestAddressReusedByNewSessionSurvivesOldCleanup(t *testing.T) {
	srv, addr := start(t, 150*time.Millisecond)
	exp := time.Now().Add(time.Minute).Unix()
	bind := func(c *net.UDPConn, id, side string) {
		c.WriteToUDPAddrPort(BindPacket(id, side, exp, Token(secret, id, exp)), addr)
		recv(c)
	}
	a, b, c := client(t), client(t), client(t)
	bind(a, "s1", SideDialer)
	bind(b, "s1", SideListener)
	time.Sleep(100 * time.Millisecond)
	bind(a, "s2", SideDialer) // el mismo socket, sesión nueva
	bind(c, "s2", SideListener)
	time.Sleep(100 * time.Millisecond) // s1 ya está ociosa; s2 no
	srv.Sweep()
	if n, _, _, _ := srv.Stats(); n != 1 {
		t.Fatalf("debía quedar solo s2: %d sesiones", n)
	}
	a.WriteToUDPAddrPort([]byte("hola"), addr)
	if got := recv(c); got != "hola" {
		t.Fatalf("la sesión nueva quedó muda tras limpiar la vieja: %q", got)
	}
	c.WriteToUDPAddrPort([]byte("chao"), addr)
	if got := recv(a); got != "chao" {
		t.Fatalf("la vuelta no llegó: %q", got)
	}
}
