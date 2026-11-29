package sshserver

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanEnv(t *testing.T) {
	got := cleanEnv([]string{"HOME=/h", "TMUX=/tmp/tmux-1000/default,123,0", "TMUX_PANE=%3", "TMUXX=ok", "PATH=/bin"})
	want := []string{"HOME=/h", "TMUXX=ok", "PATH=/bin"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("cleanEnv = %v, quería %v", got, want)
	}
}

func TestCheckTmuxVersion(t *testing.T) {
	for v, ok := range map[string]bool{
		"tmux 3.2a": true, "tmux 3.0a": true, "tmux 3.4": true, "tmux next-3.5": true, "tmux master": true,
		"tmux 2.9a": false, "tmux 1.8": false,
	} {
		if err := checkTmuxVersion(v); (err == nil) != ok {
			t.Errorf("%q: %v (se esperaba válida=%v)", v, err, ok)
		}
	}
}

func TestTmuxCommandUsesOwnServerAndConfig(t *testing.T) {
	oldConf := TmuxConf
	defer func() { TmuxConf = oldConf }()
	TmuxConf = "/x/tmux.conf"
	got := strings.Join(TmuxCommand("rda")[1:], " ")
	if got != "-L rda -f /x/tmux.conf new-session -A -s rda" {
		t.Errorf("TmuxCommand = %q", got)
	}
}

// La configuración embebida tiene que cargar sin errores en un tmux real, y
// SetupTmux tiene que dejar el servidor con esas opciones. Usa un servidor de
// prueba aparte: no toca ni el tmux del usuario ni el de rda.
func TestSetupTmuxRealServer(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux no está instalado")
	}
	oldSock, oldConf := TmuxSocket, TmuxConf
	TmuxSocket = fmt.Sprintf("rdatest%d", os.Getpid())
	defer func() {
		tmuxCmd("-L", TmuxSocket, "kill-server").Run()
		TmuxSocket, TmuxConf = oldSock, oldConf
	}()

	dir := t.TempDir()
	if _, err := SetupTmux(dir); err != nil {
		t.Fatal(err)
	}
	if TmuxConf != filepath.Join(dir, "tmux.conf") {
		t.Fatalf("TmuxConf = %q", TmuxConf)
	}
	// Arrancar el servidor con la configuración, como lo hace el agente.
	argv := TmuxCommand("prueba")
	start := append(argv[1:len(argv)-4:len(argv)-4], "new-session", "-d", "-s", "prueba")
	if out, err := tmuxCmd(start...).CombinedOutput(); err != nil {
		t.Fatalf("arrancando tmux con la configuración: %v: %s", err, out)
	}
	for opt, want := range map[string]string{"prefix": "C-b", "mouse": "on", "history-limit": "10000", "base-index": "1", "focus-events": "on"} {
		out, err := tmuxCmd("-L", TmuxSocket, "show-options", "-gv", opt).CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != want {
			t.Errorf("opción %s = %q (%v), quería %q", opt, got, err, want)
		}
	}
	// Con el servidor ya corriendo, SetupTmux le vuelve a aplicar la configuración (source-file).
	if _, err := SetupTmux(dir); err != nil {
		t.Fatal(err)
	}
	// El proceso se presenta como rda-tmux, no como tmux (por tmux-continuum).
	out, _ := exec.Command("ps", "-u", fmt.Sprint(os.Getuid()), "-o", "command").Output()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, TmuxSocket) && strings.HasPrefix(line, "tmux") {
			t.Errorf("un proceso del servidor de rda empieza con \"tmux\": %q", line)
		}
	}
}
