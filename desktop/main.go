// netspider es la app de escritorio: el agente con un interruptor. Abre una ventana
// (la interfaz de web/app, servida solo para esta máquina) desde la que se agrega
// este equipo a la cuenta, se enciende o apaga el acceso remoto y se ve quién está
// conectado. No pide token ni archivos: la llave del equipo nace aquí.
//
// La ventana es el navegador en modo aplicación; empaquetarla como app nativa
// (Wails) queda para después: necesita bibliotecas del sistema. API: docs/api-cuentas.md.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/jmbustos1/remote-dev-access/core/account"
	"github.com/jmbustos1/remote-dev-access/core/agentd"
	"github.com/jmbustos1/remote-dev-access/core/device"
	"github.com/jmbustos1/remote-dev-access/core/logx"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

var version = "dev"

// dist es la interfaz compilada (web/app/out), que `make app` copia aquí.
//
//go:embed all:dist
var dist embed.FS

type app struct {
	dir   string
	api   string
	token string
	agent *agentd.Agent

	mu     sync.Mutex
	enroll string         // idle, pending, approved, denied, expired
	codes  map[string]any // lo que se muestra mientras se espera la aprobación
	cancel context.CancelFunc
	peers  []peer
}

type peer struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Online bool   `json:"online"`
}

// prefs recuerda si el acceso remoto quedó encendido.
type prefs struct {
	Access bool `json:"access"`
}

func (a *app) prefsPath() string { return filepath.Join(a.dir, "app.json") }

func (a *app) loadPrefs() prefs {
	p := prefs{Access: true}
	if data, err := os.ReadFile(a.prefsPath()); err == nil {
		json.Unmarshal(data, &p)
	}
	return p
}

func (a *app) savePrefs(p prefs) {
	data, _ := json.Marshal(p)
	os.WriteFile(a.prefsPath(), data, 0o600)
}

func main() {
	apiFlag := flag.String("api", envOr("RDA_API", device.DefaultAPI), "origen del panel; env RDA_API")
	port := flag.Int("port", 0, "puerto local de la interfaz (0 = uno libre)")
	noWindow := flag.Bool("no-window", false, "no abrir la ventana: solo imprimir su dirección")
	verbose := flag.Bool("v", false, "logs detallados")
	showVersion := flag.Bool("version", false, "imprime la versión y sale")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	logx.Setup(os.Stderr, *verbose)

	tok := make([]byte, 16)
	rand.Read(tok)
	a := &app{dir: device.Dir(), api: *apiFlag, token: hex.EncodeToString(tok), enroll: "idle"}
	a.agent = agentd.New(a.dir)
	if cfg, err := device.Load(a.dir); err == nil {
		a.api = cfg.API
		if a.loadPrefs().Access {
			if err := a.agent.Start(); err != nil {
				fmt.Fprintln(os.Stderr, "acceso remoto:", err)
			}
		}
	}
	go a.watchPeers()

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	host := ln.Addr().String()
	url := "http://" + host + "/desktop/#t=" + a.token
	go http.Serve(ln, a.routes(host))
	fmt.Printf("NetSpider %s\n  (Ctrl+C para salir: apaga el acceso remoto a este equipo)\n", version)
	if *noWindow {
		// Solo aquí se muestra la dirección con su clave: quien la tenga maneja la app.
		fmt.Printf("  ventana: %s\n", url)
	} else if err := openWindow(a.dir, url); err != nil {
		fmt.Fprintln(os.Stderr, "no se pudo abrir la ventana:", err, "\n  (corre con -no-window para ver su dirección)")
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	a.agent.Stop()
}

func (a *app) routes(host string) http.Handler {
	mux := http.NewServeMux()
	ui, _ := fs.Sub(dist, "dist")
	if _, err := fs.Stat(ui, "index.html"); err == nil {
		mux.Handle("/", http.FileServer(http.FS(ui)))
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			io.WriteString(w, "Este binario se compiló sin la interfaz. Compílalo con: make app\n")
		})
	}

	local := func(method, path string, fn func(body []byte) (any, error)) {
		mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			fail := func(status int, msg string) {
				w.WriteHeader(status)
				json.NewEncoder(w).Encode(map[string]string{"error": msg})
			}
			// Solo esta ventana: el token viaja en la URL con que se abrió, y el Host
			// debe ser el nuestro (una página externa no puede llegar aquí con otro nombre).
			if r.Host != host || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-NS-Local")), []byte(a.token)) != 1 {
				fail(http.StatusForbidden, "no permitido")
				return
			}
			body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
			out, err := fn(body)
			if err != nil {
				fail(http.StatusBadRequest, err.Error())
				return
			}
			json.NewEncoder(w).Encode(out)
		})
	}
	local("GET", "/local/status", func([]byte) (any, error) { return a.status(), nil })
	local("POST", "/local/access", func(body []byte) (any, error) {
		var in struct{ On bool }
		if err := json.Unmarshal(body, &in); err != nil {
			return nil, errors.New("JSON inválido")
		}
		if in.On {
			if err := a.agent.Start(); err != nil {
				return nil, err
			}
		} else {
			a.agent.Stop()
		}
		a.savePrefs(prefs{Access: in.On})
		return map[string]bool{"access": a.agent.Running()}, nil
	})
	local("POST", "/local/enroll/start", func(body []byte) (any, error) {
		var in struct{ Name string }
		json.Unmarshal(body, &in)
		return a.startEnroll(in.Name)
	})
	local("GET", "/local/enroll/status", func([]byte) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		out := map[string]any{"state": a.enroll}
		if a.enroll == "pending" { // si la ventana se recarga, vuelve a mostrar el código
			for k, v := range a.codes {
				out[k] = v
			}
		}
		return out, nil
	})
	local("POST", "/local/logout", func([]byte) (any, error) { return map[string]bool{"ok": true}, a.logout() })
	return mux
}

func (a *app) status() map[string]any {
	out := map[string]any{
		"version": version, "enrolled": false, "device": "", "account_email": "",
		"access": a.agent.Running(), "signaling": a.agent.Signaling(),
		"sessions": a.agent.Sessions(), "peers": []peer{},
	}
	if cfg, err := device.Load(a.dir); err == nil {
		out["enrolled"], out["device"], out["account_email"] = true, cfg.Device, cfg.AccountEmail
		a.mu.Lock()
		if a.peers != nil {
			out["peers"] = a.peers
		}
		a.mu.Unlock()
	}
	return out
}

// startEnroll pide inscribir este equipo, abre el navegador para aprobarlo y espera
// el resultado en segundo plano.
func (a *app) startEnroll(name string) (any, error) {
	if _, err := device.Load(a.dir); err == nil {
		return nil, errors.New("este equipo ya está en una cuenta")
	}
	// Si el agente seguía encendido con una inscripción que ya no está (un `rda logout`
	// hecho por fuera), se apaga: no debe seguir atendiendo con la cuenta anterior.
	a.agent.Stop()
	if name == "" {
		name, _ = os.Hostname()
	}
	_, _, pub, err := device.Key(a.dir)
	if err != nil {
		return nil, err
	}
	c := &device.Client{API: a.api}
	ctx, cancel := context.WithTimeout(context.Background(), account.EnrollTTL+time.Minute)
	codes, err := c.Start(ctx, name, signaling.KindPC, pub)
	if err != nil {
		cancel()
		return nil, err
	}
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel() // un intento anterior queda sin efecto
	}
	shown := map[string]any{
		"user_code": codes.UserCode, "verify_url_complete": codes.VerifyURLComplete,
		"expires_in": codes.ExpiresIn,
	}
	a.enroll, a.cancel, a.codes = "pending", cancel, shown
	a.mu.Unlock()
	go func() {
		defer cancel()
		cfg, err := c.Wait(ctx, codes)
		state := "approved"
		switch {
		case ctx.Err() == context.Canceled:
			return
		case err != nil && err.Error() == "la inscripción fue rechazada":
			state = "denied"
		case err != nil:
			state = "expired"
		default:
			if err := cfg.Save(a.dir); err != nil {
				state = "expired"
			} else {
				// El acceso remoto NO se enciende solo: la ventana muestra a qué cuenta
				// entró este equipo y lo enciende la persona. Si otra cuenta aprobó el
				// pedido (alguien vio el código), eso se ve antes de que pueda entrar nadie.
				a.savePrefs(prefs{Access: false})
				a.refreshPeers()
			}
		}
		a.mu.Lock()
		a.enroll = state
		a.mu.Unlock()
	}()
	openBrowser(codes.VerifyURLComplete)
	return shown, nil
}

func (a *app) logout() error {
	cfg, err := device.Load(a.dir)
	if err != nil {
		return nil
	}
	a.agent.Stop()
	if signer, _, _, err := device.Key(a.dir); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		// Si el panel no responde, igual se olvida aquí: el dueño puede quitarlo allá.
		(&device.Client{API: cfg.API}).Signed(ctx, cfg, signer, http.MethodPost, "/api/devices/remove", map[string]string{"name": cfg.Device}, nil)
	}
	a.mu.Lock()
	a.enroll, a.peers = "idle", nil
	a.mu.Unlock()
	return device.Forget(a.dir)
}

func (a *app) refreshPeers() {
	cfg, err := device.Load(a.dir)
	if err != nil {
		return
	}
	signer, _, _, err := device.Key(a.dir)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out struct{ Devices []account.DeviceInfo }
	if err := (&device.Client{API: cfg.API}).Signed(ctx, cfg, signer, http.MethodGet, "/api/devices", nil, &out); err != nil {
		return
	}
	peers := []peer{}
	for _, d := range out.Devices {
		if d.Name != cfg.Device && !d.Revoked {
			peers = append(peers, peer{d.Name, d.Kind, d.Online})
		}
	}
	a.mu.Lock()
	a.peers = peers
	a.mu.Unlock()
}

func (a *app) watchPeers() {
	for {
		a.refreshPeers()
		time.Sleep(10 * time.Second)
	}
}

func openBrowser(url string) {
	switch runtime.GOOS {
	case "darwin":
		exec.Command("open", url).Start()
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	default:
		exec.Command("xdg-open", url).Start()
	}
}

// openWindow abre la interfaz como ventana propia (sin barra de direcciones) si hay un
// navegador que lo permita; si no, en una pestaña normal.
//
// La dirección lleva la clave de la API local, así que NO se pasa como argumento del
// navegador: los argumentos de un proceso los ve cualquier usuario del equipo (ps). Se
// escribe en una página que solo puede leer este usuario y que redirige; al navegador
// se le pasa la ruta de esa página, que se borra a los pocos segundos.
func openWindow(dir, url string) error {
	// En la carpeta personal, no en ~/.config: los navegadores instalados como snap o
	// flatpak (el Firefox de Ubuntu) no pueden leer carpetas ocultas. El archivo nace con
	// permisos 0600 y vive unos segundos.
	home, err := os.UserHomeDir()
	if err != nil {
		home = dir
	}
	f, err := os.CreateTemp(home, "NetSpider-abrir-*.html")
	if err != nil {
		return err
	}
	page := f.Name()
	link, _ := json.Marshal(url)
	fmt.Fprintf(f, "<!doctype html><meta charset=\"utf-8\"><title>NetSpider</title><script>location.replace(%s)</script>", link)
	if err := f.Close(); err != nil { // CreateTemp ya lo crea con permisos 0600
		return err
	}
	time.AfterFunc(20*time.Second, func() { os.Remove(page) })
	target := "file://" + filepath.ToSlash(page)

	args := []string{"--app=" + target, "--window-size=460,760"}
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	case "windows":
		candidates = []string{"msedge", "chrome"}
	default:
		candidates = []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "brave-browser"}
	}
	for _, c := range candidates {
		if path, err := exec.LookPath(c); err == nil {
			if exec.Command(path, args...).Start() == nil {
				return nil
			}
		}
	}
	openBrowser(target)
	return nil
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
