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
	"time"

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
	port := flag.Uint("port", envUint(env("RDA_PORT")), "puerto UDP fijo, para un reenvío de puerto manual en el router (0 = al azar); env RDA_PORT")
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
	//  1. -token escrito en la línea de comandos (heredado, a propósito);
	//  2. la cuenta en la que está inscrito (`rda login`): sin token, con su llave;
	//  3. el token del entorno o de agent.env (heredado).
	// La cuenta va antes que un token del entorno: si no, un PC inscrito levantado con
	// la receta vieja (`set -a; . agent.env`) entraría como heredado sin avisar y quedaría
	// invisible para los demás equipos de la cuenta.
	tokenFlag := false
	flag.Visit(func(f *flag.Flag) { tokenFlag = tokenFlag || f.Name == "token" })
	var sigCfg signaling.ClientConfig
	var acct *device.Config
	var acctSigner cryptossh.Signer
	hostKey, err := sshserver.LoadOrCreateHostKey(*hostKeyPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "llave del PC:", err)
		os.Exit(1)
	}
	legacy := func(u, d, t string) {
		if u == "" || d == "" {
			fmt.Fprintln(os.Stderr, "con un token faltan la URL y el nombre (-url y -device, o RDA_URL y RDA_DEVICE)")
			os.Exit(2)
		}
		*name = d
		sigCfg = signaling.ClientConfig{URL: u, Device: d, Token: t}
	}
	c, loadErr := device.Load(cfgDir)
	switch {
	case tokenFlag:
		legacy(*url, *name, *token)
	case loadErr == nil:
		acct = c
		signer, _, _, err := device.Key(cfgDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "llave del equipo:", err)
			os.Exit(1)
		}
		hostKey, acctSigner, *name = signer, signer, c.Device
		sigCfg = c.Signaling(signer, "")
		if env("RDA_TOKEN") != "" {
			fmt.Fprintln(os.Stderr, "aviso: este PC está inscrito en una cuenta; se ignora el token del entorno o de agent.env (para usarlo igual: -token)")
		}
	case !errors.Is(loadErr, os.ErrNotExist):
		fmt.Fprintln(os.Stderr, "error:", loadErr)
		os.Exit(1)
	case env("RDA_TOKEN") != "":
		legacy(env("RDA_URL"), env("RDA_DEVICE"), env("RDA_TOKEN"))
	default:
		fmt.Fprintln(os.Stderr, "este PC no está inscrito: corre `rda login` (o, heredado, pasa -url, -device y -token)")
		os.Exit(2)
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
	// Equipos que la cuenta ya no acepta: llegan como aviso por la señalización (y se
	// cortan sus sesiones abiertas) y se vuelven a pedir en cada conexión, por si se
	// perdió alguno.
	revoked := device.LoadRevocations(cfgDir)
	var l *rendezvous.Listener
	var srv *sshserver.Server
	// enforce corta lo que esté abierto con una llave revocada. syncRevoked trae la lista
	// de la cuenta (la que manda) y la aplica: al conectar, tras cada aviso y cada 10 min,
	// para que una revocación que este PC no alcanzó a oír igual surta efecto.
	enforce := func() {
		if srv == nil {
			return
		}
		if n := srv.CloseRevoked(); n > 0 {
			logx.For(logx.StageSSH).Warn("terminales cerradas: su equipo fue quitado de la cuenta", "conexiones", n)
		}
	}
	syncRevoked := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := revoked.Sync(ctx, &device.Client{API: acct.API}, acct, acctSigner); err != nil {
			if errors.Is(err, device.ErrGone) {
				logx.For(logx.StageSignaling).Error("la cuenta ya no reconoce a este PC: nadie puede entrar y lo abierto se cierra. Para volver, `rda login` y reinicia el agente")
			} else {
				logx.For(logx.StageSignaling).Warn("no se pudo actualizar la lista de equipos revocados", "err", err)
			}
		}
		enforce()
	}
	if acct != nil {
		sigCfg.OnMessage = func(in signaling.Incoming) {
			who, ok := revoked.Notice(in)
			if !ok {
				return
			}
			// Primero se cierra la terminal por SSH (el otro lado se entera al instante) y un
			// momento después el canal entero: cortar el canal primero dejaría al otro lado
			// esperando hasta notar el silencio.
			enforce()
			if who != "" && l != nil {
				time.AfterFunc(time.Second, func() { l.CloseFrom(who) })
			}
			go syncRevoked()
		}
		sigCfg.OnState = func(state string) {
			if state == "connected" {
				go syncRevoked()
			}
		}
		go func() {
			for range time.Tick(10 * time.Minute) {
				syncRevoked()
			}
		}()
	}
	srv = sshserver.New(sshserver.Config{HostKey: hostKey, AuthorizedKeysFile: *authKeys, Revoked: revoked.Has, Trust: func() (cryptossh.PublicKey, string) {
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
	l = rendezvous.Listen(rendezvous.ListenerConfig{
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
			if err := tunnel.Serve(ctx, s, func(st tunnel.Stream) { srv.Handle(st) }); err != nil && !tunnel.IsClosed(err) {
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

// envUint convierte el valor de una variable (del entorno o de agent.env) en un puerto
// (0 si está vacío o no es válido).
func envUint(value string) uint {
	n, _ := strconv.ParseUint(strings.TrimSpace(value), 10, 16)
	return uint(n)
}
