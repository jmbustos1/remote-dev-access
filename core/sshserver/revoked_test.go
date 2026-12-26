package sshserver_test

import (
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/sshclient"
	"github.com/jmbustos1/remote-dev-access/core/sshserver"
)

// Una terminal ya abierta se corta cuando la lista de revocados pasa a incluir su llave
// (aunque este PC nunca haya recibido el aviso: basta con que la lista cambie), y esa
// llave no vuelve a entrar. Vale también para una llave suelta de authorized_keys.
func TestCloseRevokedCutsOpenSessionAndBlocksKey(t *testing.T) {
	dir := t.TempDir()
	hostKey, err := sshserver.LoadOrCreateHostKey(filepath.Join(dir, "host"))
	if err != nil {
		t.Fatal(err)
	}
	priv, pub, err := sshclient.GenerateKey("test")
	if err != nil {
		t.Fatal(err)
	}
	k, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(pub))
	fp := ssh.FingerprintSHA256(k)
	auth := filepath.Join(dir, "authorized_keys")
	os.WriteFile(auth, []byte(pub+"\n"), 0o600)

	var revoked atomic.Bool
	srv := sshserver.New(sshserver.Config{HostKey: hostKey, AuthorizedKeysFile: auth, Command: []string{"sleep", "30"},
		Revoked: func(key string) bool { return revoked.Load() && key == fp }})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.Handle(c)
		}
	}()
	dial := func() (*sshclient.Terminal, error) {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return sshclient.Open(c, sshclient.Options{PrivateKeyPEM: priv, Stdout: &syncBuf{}, Cols: 80, Rows: 24})
	}

	term, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { term.Wait(); close(done) }()
	if n := srv.CloseRevoked(); n != 0 {
		t.Fatalf("cortó %d conexiones sin que hubiera nada revocado", n)
	}
	select {
	case <-done:
		t.Fatal("la terminal terminó sola")
	case <-time.After(200 * time.Millisecond):
	}

	revoked.Store(true) // la lista de la cuenta ahora incluye esta llave
	if n := srv.CloseRevoked(); n != 1 {
		t.Fatalf("debía cortar 1 conexión, cortó %d", n)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("la terminal siguió abierta tras revocar su llave")
	}
	if _, err := dial(); err == nil {
		t.Fatal("una llave revocada volvió a entrar por authorized_keys")
	}
}
