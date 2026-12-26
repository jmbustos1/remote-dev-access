package sshserver

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// rda usa su propio servidor de tmux y su propia configuración, aparte de los del
// usuario. Si compartiera el servidor por defecto:
//   - leería el ~/.tmux.conf del usuario (otro prefijo, plugins o hooks pueden
//     romper la terminal del celular);
//   - `tmux kill-server` del usuario cortaría las sesiones remotas, y sus sesiones
//     y las de rda saldrían mezcladas en `tmux ls`;
//   - tmux-continuum del usuario podría restaurar o pisar sesiones de rda.

//go:embed tmux.conf
var tmuxConf []byte

var (
	// TmuxBin es el ejecutable de tmux (los tests lo cambian por echo).
	TmuxBin = "tmux"
	// TmuxSocket es el servidor de tmux de rda (`tmux -L <TmuxSocket>`).
	TmuxSocket = "rda"
	// TmuxProcName es el nombre con que se presentan los procesos de tmux de rda
	// (argv[0]). No empieza con "tmux": tmux-continuum cuenta los procesos que
	// empiezan así para decidir si hay "otro servidor" y, si lo hay, desactiva su
	// autoguardado. Con otro nombre, el servidor de rda no afecta al del usuario.
	TmuxProcName = "rda-tmux"
	// TmuxConf es la configuración que se pasa con -f ("" = ninguna; la fija SetupTmux).
	TmuxConf = ""
)

// TmuxCommand engancha (o crea) la sesión name en el servidor de tmux de rda.
func TmuxCommand(name string) []string {
	argv := []string{TmuxBin, "-L", TmuxSocket}
	if TmuxConf != "" {
		argv = append(argv, "-f", TmuxConf)
	}
	return append(argv, "new-session", "-A", "-s", name)
}

// tmuxCmd prepara un comando de tmux de rda: nombre de proceso propio y sin las
// variables de un tmux exterior.
func tmuxCmd(args ...string) *exec.Cmd {
	cmd := exec.Command(TmuxBin, args...)
	cmd.Args[0] = TmuxProcName
	cmd.Env = cleanEnv(os.Environ())
	return cmd
}

// cleanEnv quita TMUX y TMUX_PANE: si el agente se lanzó desde dentro de un tmux,
// sus hijos los heredarían y tmux se negaría a crear la sesión ("sessions should
// be nested with care") o la crearía en el servidor equivocado.
func cleanEnv(env []string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") {
			continue
		}
		// La identidad con que corre el agente no se hereda a las terminales remotas: un
		// `rda` lanzado ahí la usaría y le quitaría la conexión al propio agente.
		if strings.HasPrefix(kv, "RDA_TOKEN=") || strings.HasPrefix(kv, "RDA_URL=") ||
			strings.HasPrefix(kv, "RDA_DEVICE=") || strings.HasPrefix(kv, "RDA_PORT=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// Versión mínima: la de Ubuntu 20.04 (3.0a), que es la que trae WSL en la Legion.
// Desde 3.1 window-size es "latest" por defecto (con celular y PC en la misma
// sesión, manda el último que escribió); en 3.0 es "largest".
const tmuxMinMajor, tmuxMinMinor = 3, 0

var tmuxVersionRe = regexp.MustCompile(`(\d+)\.(\d+)`)

// checkTmuxVersion acepta "tmux 3.2a", "tmux 3.0", "tmux next-3.4" o "tmux master".
func checkTmuxVersion(out string) error {
	m := tmuxVersionRe.FindStringSubmatch(out)
	if m == nil {
		return nil // master u otra compilación sin número: se acepta
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < tmuxMinMajor || major == tmuxMinMajor && minor < tmuxMinMinor {
		return fmt.Errorf("tmux %d.%d es muy antiguo: rda necesita %d.%d o superior", major, minor, tmuxMinMajor, tmuxMinMinor)
	}
	return nil
}

// SetupTmux deja listo el tmux de rda: comprueba que tmux exista y su versión,
// escribe la configuración en dir/tmux.conf y, si el servidor de rda ya estaba
// corriendo, se la aplica (tmux solo lee -f al arrancar el servidor). Devuelve la
// versión de tmux.
func SetupTmux(dir string) (string, error) {
	out, err := tmuxCmd("-V").Output()
	if err != nil {
		return "", fmt.Errorf("no se encontró tmux (%v): instálalo con `sudo apt install tmux` o `brew install tmux`", err)
	}
	version := strings.TrimSpace(string(out))
	if err := checkTmuxVersion(version); err != nil {
		return version, err
	}

	path := filepath.Join(dir, "tmux.conf")
	if old, err := os.ReadFile(path); err != nil || !bytes.Equal(old, tmuxConf) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return version, err
		}
		if err := os.WriteFile(path, tmuxConf, 0o600); err != nil {
			return version, fmt.Errorf("escribiendo la configuración de tmux: %w", err)
		}
	}
	TmuxConf = path

	// ¿El servidor de rda ya corre (de una ejecución anterior del agente)? Entonces
	// no volverá a leer -f: se le aplica la configuración actual.
	if tmuxCmd("-L", TmuxSocket, "list-sessions").Run() == nil {
		if out, err := tmuxCmd("-L", TmuxSocket, "source-file", path).CombinedOutput(); err != nil {
			return version, fmt.Errorf("aplicando la configuración al tmux de rda: %v: %s", err, bytes.TrimSpace(out))
		}
		// Ese servidor guarda el entorno con que arrancó: si lo lanzó un agente antiguo,
		// todavía tiene el token y se lo pasaría a cada terminal nueva.
		for _, k := range []string{"RDA_TOKEN", "RDA_URL", "RDA_DEVICE", "RDA_PORT"} {
			tmuxCmd("-L", TmuxSocket, "set-environment", "-g", "-u", k).Run()
		}
	}
	return version, nil
}
