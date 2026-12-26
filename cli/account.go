package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/account"
	"github.com/jmbustos1/remote-dev-access/core/device"
	"github.com/jmbustos1/remote-dev-access/core/logx"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// enrolled es la identidad de este equipo dentro de una cuenta (nil si no está inscrito).
type enrolled struct {
	cfg    *device.Config
	signer ssh.Signer
	pem    string
}

func loadEnrolled() (*enrolled, error) {
	cfg, err := device.Load(rdaDir())
	if err != nil {
		return nil, err
	}
	signer, pem, _, err := device.Key(rdaDir())
	if err != nil {
		return nil, err
	}
	return &enrolled{cfg, signer, pem}, nil
}

func mustEnrolled() *enrolled {
	e, err := loadEnrolled()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(os.Stderr, "este equipo no está inscrito en una cuenta: corre `rda login`")
		} else {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		os.Exit(1)
	}
	return e
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}

// rda login: inscribe este equipo en una cuenta. La llave se crea aquí y no sale;
// el dueño aprueba en el navegador (o con el código, desde otro equipo).
func cmdLogin(args []string) int {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	api := fs.String("api", envOr("RDA_API", device.DefaultAPI), "origen del panel; env RDA_API")
	host, _ := os.Hostname()
	name := fs.String("name", account.CleanDeviceName(host), "nombre de este equipo en la cuenta")
	kind := fs.String("kind", signaling.KindPC, "pc o phone")
	noBrowser := fs.Bool("no-browser", false, "no abrir el navegador (equipo sin pantalla): aprueba con el código desde otro lado")
	force := fs.Bool("force", false, "inscribir de nuevo aunque ya lo esté")
	fs.Parse(args)

	dir := rdaDir()
	if old, err := device.Load(dir); err == nil && !*force {
		fmt.Printf("este equipo ya está inscrito como %q en la cuenta de %s (usa -force para repetirlo)\n", old.Device, old.AccountEmail)
		return 0
	}
	_, _, pub, err := device.Key(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "llave del equipo:", err)
		return 1
	}
	c := &device.Client{API: *api}
	ctx, cancel := context.WithTimeout(context.Background(), account.EnrollTTL+time.Minute)
	defer cancel()
	codes, err := c.Start(ctx, *name, *kind, pub)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	fmt.Printf("\n  Código:  %s\n\n", codes.UserCode)
	if *noBrowser {
		fmt.Printf("Apruébalo desde donde tengas sesión:\n  %s\no en otro equipo de tu cuenta:\n  rda approve %s\n", codes.VerifyURL, codes.UserCode)
	} else {
		fmt.Printf("Se abrió el navegador para que lo apruebes. Si no se abrió:\n  %s\n", codes.VerifyURLComplete)
		openBrowser(codes.VerifyURLComplete)
	}
	fmt.Println("\nComprueba que la página de aprobación muestre este mismo código.\nEsperando…")
	cfg, err := c.Wait(ctx, codes)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	if err := cfg.Save(dir); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	fmt.Printf("✓ %q quedó inscrito en la cuenta de %s.\n  Para recibir conexiones en este equipo: rda-agent\n", cfg.Device, cfg.AccountEmail)
	return 0
}

// rda approve <código>: aprueba otro equipo desde este (que ya es de la cuenta).
func cmdApprove(args []string) int {
	fs := flag.NewFlagSet("approve", flag.ExitOnError)
	yes := fs.Bool("y", false, "no preguntar")
	fs.Parse(args)
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "uso: rda approve [-y] <código>")
		return 2
	}
	e := mustEnrolled()
	code := account.NormalizeUserCode(fs.Arg(0))
	if code == "" {
		fmt.Fprintln(os.Stderr, "el código tiene 6 caracteres, como K7M-42Q")
		return 2
	}
	c := &device.Client{API: e.cfg.API}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var p account.Pending
	if err := c.Signed(ctx, e.cfg, e.signer, http.MethodGet, "/api/enroll/lookup?code="+code, nil, &p); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	fmt.Printf("\n  Equipo:  %s (%s)\n  Código:  %s\n\n", p.Name, p.Kind, code)
	if !*yes {
		fmt.Printf("¿Es el código que muestra ese equipo? Agregarlo a la cuenta de %s [s/N]: ", e.cfg.AccountEmail)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "s" && a != "si" && a != "sí" && a != "y" {
			fmt.Println("no se aprobó")
			return 1
		}
	}
	var out struct{ Device string }
	if err := c.Signed(ctx, e.cfg, e.signer, http.MethodPost, "/api/enroll/approve", map[string]string{"code": code}, &out); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	if out.Device != "" && out.Device != p.Name {
		fmt.Printf("✓ agregado como %q (ya había un equipo llamado %q)\n", out.Device, p.Name)
	} else {
		fmt.Printf("✓ %s agregado\n", p.Name)
	}
	return 0
}

// rda account: muestra la cuenta de este equipo y sus equipos.
func cmdAccount(args []string) int {
	fs := flag.NewFlagSet("account", flag.ExitOnError)
	fs.Parse(args)
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "uso: rda account")
		return 2
	}
	e := mustEnrolled()
	c := &device.Client{API: e.cfg.API}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out struct{ Devices []account.DeviceInfo }
	if err := c.Signed(ctx, e.cfg, e.signer, http.MethodGet, "/api/devices", nil, &out); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	fmt.Printf("Cuenta: %s   Este equipo: %s   Panel: %s\n\n", e.cfg.AccountEmail, e.cfg.Device, e.cfg.API)
	for _, d := range out.Devices {
		state := "desconectado"
		switch {
		case d.Revoked:
			state = "REVOCADO"
		case d.Online:
			state = "EN LÍNEA"
		}
		fmt.Printf("  %-22s %-6s %s\n", d.Name, d.Kind, state)
	}
	return 0
}

// rda revoke <equipo>: lo deja fuera de la cuenta (no puede volver a conectarse).
func cmdRevoke(args []string) int {
	fs := flag.NewFlagSet("revoke", flag.ExitOnError)
	fs.Parse(args)
	args = fs.Args()
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "uso: rda revoke <equipo>")
		return 2
	}
	e := mustEnrolled()
	c := &device.Client{API: e.cfg.API}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.Signed(ctx, e.cfg, e.signer, http.MethodPost, "/api/devices/revoke", map[string]string{"name": args[0]}, nil); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	fmt.Printf("✓ %s revocado\n", args[0])
	return 0
}

// rda logout: quita este equipo de la cuenta.
func cmdLogout(args []string) int {
	fs := flag.NewFlagSet("logout", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "uso: rda logout\nQuita ESTE equipo de su cuenta: deja de recibir conexiones y de ver los demás equipos.")
	}
	fs.Parse(args) // con -h muestra la ayuda y termina, sin tocar nada
	if fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	e, err := loadEnrolled()
	if err != nil {
		fmt.Println("este equipo no está inscrito")
		return 0
	}
	c := &device.Client{API: e.cfg.API}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.Signed(ctx, e.cfg, e.signer, http.MethodPost, "/api/devices/remove", map[string]string{"name": e.cfg.Device}, nil); err != nil {
		fmt.Fprintf(os.Stderr, "aviso: no se pudo quitar del panel (%v); quítalo ahí a mano\n", err)
	}
	if err := device.Forget(rdaDir()); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	fmt.Printf("✓ este equipo ya no es parte de la cuenta de %s\n", e.cfg.AccountEmail)
	return 0
}

// printMailer muestra los correos en la terminal (servidor local: no hay SES).
type printMailer struct{}

func (printMailer) Send(_ context.Context, to, subject, _, text string) error {
	fmt.Printf("\n──── correo para %s ────\nAsunto: %s\n\n%s────────────────────────\n\n", to, subject, text)
	return nil
}

// rda serve-local: señalización + cuentas + panel en un solo proceso, todo en
// memoria. Para desarrollo y pruebas: los correos se imprimen aquí.
func cmdServeLocal(args []string) int {
	fs := flag.NewFlagSet("serve-local", flag.ExitOnError)
	listen := fs.String("listen", "127.0.0.1:8790", "dirección donde escuchar")
	base := fs.String("base", "", "origen público (por defecto http://<listen>)")
	web := fs.String("web", "web/app/out", "carpeta con el panel compilado (pnpm build en web/app)")
	verbose := fs.Bool("v", false, "logs detallados")
	fs.Parse(args)
	logx.Setup(os.Stderr, *verbose)
	if *base == "" {
		*base = "http://" + *listen
	}
	_, caKey, _ := ed25519.GenerateKey(rand.Reader)
	ca, _ := ssh.NewSignerFromKey(caKey)
	devices := signaling.NewMemStore()
	svc := &account.Service{
		Store: account.NewMemStore(devices), Mailer: printMailer{}, CA: ca, BaseURL: *base,
		SignalingURL: "ws" + strings.TrimPrefix(*base, "http") + "/ws",
	}
	sig := signaling.NewServer(devices)
	svc.OnRevoke = func(ctx context.Context, account, name, key string) { sig.Hub().NotifyRevoked(ctx, account, name, key) }
	mux := http.NewServeMux()
	mux.Handle("/ws", sig)
	mux.Handle("/api/", svc.Handler())
	if _, err := os.Stat(filepath.Join(*web, "index.html")); err == nil {
		mux.Handle("/", http.FileServer(http.Dir(*web)))
	} else {
		fmt.Fprintf(os.Stderr, "aviso: no hay panel en %s (compílalo con: cd web/app && pnpm build)\n", *web)
	}
	fmt.Printf("servidor local en %s  (panel, /api y señalización en /ws; todo en memoria)\n", *base)
	fmt.Printf("para inscribir un equipo contra este servidor:  rda login -api %s\n", *base)
	if err := http.ListenAndServe(*listen, mux); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
