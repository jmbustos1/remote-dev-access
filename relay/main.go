// rda-relay: el relay de último escalón (ver core/relay). Reenvía paquetes UDP
// entre los dos lados de una sesión cuando no hay camino directo.
//
//	RDA_RELAY_SECRET=… rda-relay -listen :47800
//
// En AWS corre como tarea de Fargate bajo demanda: se anuncia en la tabla de la
// señalización (fila "relay#endpoint", con un latido) y se apaga solo cuando
// lleva un rato sin sesiones, para no pagar por un servidor ocioso.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/jmbustos1/remote-dev-access/core/logx"
	"github.com/jmbustos1/remote-dev-access/core/netx"
	"github.com/jmbustos1/remote-dev-access/core/relay"
	"github.com/jmbustos1/remote-dev-access/core/stun"
)

var version = "dev"

// Fila de la tabla donde el relay dice dónde está (la lee la Lambda).
const endpointKey = "relay#endpoint"

func main() {
	listen := flag.String("listen", ":47800", "puerto UDP donde escucha")
	public := flag.String("public", os.Getenv("RDA_RELAY_ADDR"), "IP:puerto público a anunciar (vacío = preguntarle a STUN); env RDA_RELAY_ADDR")
	idleExit := flag.Duration("idle-exit", 10*time.Minute, "terminar tras este tiempo sin sesiones (0 = nunca)")
	table := flag.String("table", os.Getenv("RDA_TABLA"), "tabla DynamoDB donde anunciarse (vacío = no anunciarse); env RDA_TABLA")
	verbose := flag.Bool("v", false, "logs detallados")
	flag.Parse()
	logx.Setup(os.Stderr, *verbose)
	log := logx.For(logx.StageRelay)

	secret := os.Getenv("RDA_RELAY_SECRET")
	if len(secret) < 16 {
		fmt.Fprintln(os.Stderr, "falta RDA_RELAY_SECRET (al menos 16 caracteres)")
		os.Exit(2)
	}
	laddr, err := net.ResolveUDPAddr("udp4", *listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "-listen:", err)
		os.Exit(2)
	}
	conn, err := net.ListenUDP("udp4", laddr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "no se pudo abrir el puerto:", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// ¿Cómo nos ve internet? Se pregunta desde el MISMO socket que va a atender.
	addr := *public
	if addr == "" {
		for _, name := range stun.DefaultServers {
			srv, err := netx.ResolveUDP4(ctx, name)
			if err != nil {
				continue
			}
			if mapped, _, err := stun.Query(conn, srv, 2*time.Second, 2); err == nil {
				addr = mapped.String()
				break
			}
		}
		conn.SetReadDeadline(time.Time{})
	}
	log.Info("rda-relay iniciando", "version", version, "listen", conn.LocalAddr(), "publico", addr, "idle_exit", *idleExit)

	var db *dynamodb.Client
	if *table != "" && addr != "" {
		cfg, err := config.LoadDefaultConfig(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, "config AWS:", err)
			os.Exit(1)
		}
		db = dynamodb.NewFromConfig(cfg)
	}
	announce := func() {
		if db == nil {
			return
		}
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := db.PutItem(c, &dynamodb.PutItemInput{
			TableName: aws.String(*table),
			Item: map[string]types.AttributeValue{
				"pk":   &types.AttributeValueMemberS{Value: endpointKey},
				"addr": &types.AttributeValueMemberS{Value: addr},
				"seen": &types.AttributeValueMemberN{Value: strconv.FormatInt(time.Now().Unix(), 10)},
			},
		})
		if err != nil {
			log.Warn("no se pudo anunciar el relay", "err", err)
		}
	}
	retire := func() {
		if db == nil {
			return
		}
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		db.DeleteItem(c, &dynamodb.DeleteItemInput{
			TableName: aws.String(*table),
			Key:       map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: endpointKey}},
		})
	}

	srv := &relay.Server{Secret: []byte(secret)}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(conn) }()
	announce()

	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			retire()
			log.Info("rda-relay detenido")
			return
		case err := <-done:
			retire()
			log.Warn("el socket se cerró", "err", err)
			os.Exit(1)
		case <-tick.C:
			srv.Sweep()
			n, pk, by, idle := srv.Stats()
			log.Info("estado", "sesiones", n, "paquetes", pk, "bytes", by, "sin_trafico", idle.Round(time.Second))
			if *idleExit > 0 && n == 0 && idle > *idleExit {
				retire() // primero dejar de anunciarse: nadie más recibe esta dirección
				log.Info("sin sesiones: me apago", "tras", idle.Round(time.Second))
				return
			}
			announce()
		}
	}
}
