// rda-agent corre en cada PC: queda conectado a la señalización y atiende las
// offers de los celulares abriendo una sesión de hole punching. Sobre cada sesión
// monta el canal QUIC con un servidor SSH embebido que entrega tmux (fase 4).
// Los mensajes RDA1 MSG siguen respondiéndose con eco (diagnóstico).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	cryptossh "golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/device"
	"github.com/jmbustos1/remote-dev-access/core/logx"
	"github.com/jmbustos1/remote-dev-access/core/punch"
	"github.com/jmbustos1/remote-dev-access/core/rendezvous"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
	"github.com/jmbustos1/remote-dev-access/core/sshserver"
	"github.com/jmbustos1/remote-dev-access/core/tunnel"
)

var version = "dev"

func main() {
	cfgDir := device.Dir()
	// Heredado: si no vienen por flags ni por el entorno, se leen de agent.env (así
	// basta con correr `rda-agent`, sin `set -a; . agent.env`).
	fileEnv := readEnvFile(filepath.Join(cfgDir, "agent.env"))
	env := func(k string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return fileEnv[k]
	}

	url := flag.String("url", os.Getenv("RDA_URL"), "heredado: URL de la señalización (wss://…); env RDA_URL")
	name := flag.String("device", os.Getenv("RDA_DEVICE"), "heredado: nombre de este PC; env RDA_DEVICE")
	token := flag.String("token", os.Getenv("RDA_TOKEN"), "heredado: token de este PC; env RDA_TOKEN")
	useUPnP := flag.Bool("upnp", true, "pedirle al router un puerto reenviado (UPnP)")
	port := flag.Uint("port", envUint("RDA_PORT"), "puerto UDP fijo, para un reenvío de puerto manual en el router (0 = al azar); env RDA_PORT")
	hostKeyPath := flag.String("host-key", filepath.Join(cfgDir, "host_ed25519"), "llave SSH de este PC (se genera si no existe)")
	authKeys := flag.String("authorized-keys", filepath.Join(cfgDir, "authorized_keys"), "llaves públicas autorizadas")
	authorize := flag.String("authorize", "", "agrega esta llave pública (\"ssh-ed25519 AAAA… nombre\") a -authorized-keys y sale")
	tmuxSocket := flag.String("tmux-socket", "rda", "servidor de tmux de rda (tmux -L <nombre>), aparte del tmux del usuario")
	tmuxSession := flag.String("tmux", "rda", "sesión de tmux para clientes que no eligen una (el celular); rda ssh usa la de su nombre")
	showVersion := flag.Bool("version", false, "imprime la versión y sale")
	verbose := flag.Bool("v", false, "logs detallados (nivel debug)")
	logFile := flag.String("log", "", "además de la terminal, agrega los logs a este archivo (permisos 600; útil para revisarlos por el túnel)")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}
	if *authorize != "" {
		fp, added, err := sshserver.Authorize(*authKeys, strings.TrimSpace(*authorize))
		switch {
		case err != nil:
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		case added:
			fmt.Printf("llave %s autorizada en %s\n", fp, *authKeys)
		default:
			fmt.Printf("la llave %s ya estaba autorizada\n", fp)
		}
		return
	}
	var logOut io.Writer = os.Stderr
	if *logFile != "" {
		f, err := os.OpenFile(*logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			fmt.Fprintln(os.Stderr, "-log:", err)
			os.Exit(1)
		}
		defer f.Close()
		logOut = io.MultiWriter(os.Stderr, f)
	}
	logx.Setup(logOut, *verbose)
	if *port > 65535 {
		fmt.Fprintln(os.Stderr, "-port debe estar entre 1 y 65535")
		os.Exit(2)
	}
	// Con qué identidad se conecta este PC, en orden:
	//  1. token por flags o entorno (heredado, explícito);
	//  2. la cuenta en la que está inscrito (`rda login`): sin token, con su llave;
	//  3. el token de agent.env (heredado).
	var sigCfg signaling.ClientConfig
	var acct *device.Config
	hostKey, err := sshserver.LoadOrCreateHostKey(*hostKeyPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "llave del PC:", err)
		os.Exit(1)
	}
	switch {
	case *token != "":
		if *url == "" || *name == "" {
			fmt.Fprintln(os.Stderr, "con -token faltan -url y -device (o RDA_URL y RDA_DEVICE)")
			os.Exit(2)
		}
		sigCfg = signaling.ClientConfig{URL: *url, Device: *name, Token: *token}
	default:
		c, err := device.Load(cfgDir)
		switch {
		case err == nil:
			acct = c
			signer, _, _, err := device.Key(cfgDir)
			if err != nil {
				fmt.Fprintln(os.Stderr, "llave del equipo:", err)
				os.Exit(1)
			}
			hostKey, *name = signer, c.Device
			sigCfg = c.Signaling(signer, "")
		case !errors.Is(err, os.ErrNotExist):
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		case env("RDA_TOKEN") != "" && env("RDA_URL") != "" && env("RDA_DEVICE") != "":
			*name = env("RDA_DEVICE")
			sigCfg = signaling.ClientConfig{URL: env("RDA_URL"), Device: *name, Token: env("RDA_TOKEN")}
		default:
			fmt.Fprintln(os.Stderr, "este PC no está inscrito: corre `rda login` (o, heredado, pasa -url, -device y -token)")
			os.Exit(2)
		}
	}
	log := logx.For(logx.StageSignaling)
	if acct != nil {
		log.Info("rda-agent iniciando", "version", version, "device", *name, "cuenta", acct.AccountEmail, "port", *port)
	} else {
		log.Info("rda-agent iniciando", "version", version, "device", *name, "port", *port)
		if _, err := os.Stat(*authKeys); err != nil {
			log.Warn("todavía no hay llaves autorizadas: copia la llave pública desde Ajustes de la app y córrela con -authorize", "file", *authKeys)
		}
	}
	if !sshserver.ValidSession(*tmuxSession) {
		fmt.Fprintln(os.Stderr, "-tmux: solo letras, números, '-' y '_'")
		os.Exit(2)
	}
	sshserver.DefaultSession = *tmuxSession
	if !sshserver.ValidSession(*tmuxSocket) {
		fmt.Fprintln(os.Stderr, "-tmux-socket: solo letras, números, '-' y '_'")
		os.Exit(2)
	}
	sshserver.TmuxSocket = *tmuxSocket
	tmuxVersion, err := sshserver.SetupTmux(cfgDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tmux:", err)
		os.Exit(1)
	}
	log.Info("tmux de rda listo", "version", tmuxVersion, "servidor", "tmux -L "+*tmuxSocket, "config", sshserver.TmuxConf)
	ssh := sshserver.New(sshserver.Config{HostKey: hostKey, AuthorizedKeysFile: *authKeys, Trust: func() (cryptossh.PublicKey, string) {
		if acct == nil {
			return nil, ""
		}
		ca, err := acct.CAKey()
		if err != nil {
			return nil, ""
		}
		return ca, acct.Account
	}})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := rendezvous.Listen(rendezvous.ListenerConfig{
		Signaling: sigCfg,
		UPnP:      *useUPnP,
		Port:      uint16(*port),
		OnEvent: func(from string, s *punch.Session, e punch.Event) {
			switch e.Kind {
			case punch.EvConnected:
				log.Info("sesión conectada", "from", from, "peer", e.Addr, "rtt", e.RTT)
			case punch.EvMessage:
				if s != nil {
					s.Send("eco desde " + *name + ": " + e.Text)
				}
			}
		},
		OnSession: func(from string, s *punch.Session) {
			// Termina cuando la sesión se cierra (reconexión o Close del agente).
			if err := tunnel.Serve(ctx, s, func(st tunnel.Stream) { ssh.Handle(st) }); err != nil && !tunnel.IsClosed(err) {
				logx.For(logx.StageTunnel).Info("canal QUIC terminado", "from", from, "motivo", err)
			}
		},
	})
	defer l.Close()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	log.Info("rda-agent detenido")
}

// readEnvFile lee un archivo de líneas CLAVE=valor (agent.env). Vacío si no existe.
func readEnvFile(path string) map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		if k, v, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(k, "#") {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out
}

// envUint lee un entero sin signo de la variable de entorno (0 si no está o no es válido).
func envUint(name string) uint {
	n, _ := strconv.ParseUint(os.Getenv(name), 10, 16)
	return uint(n)
}
