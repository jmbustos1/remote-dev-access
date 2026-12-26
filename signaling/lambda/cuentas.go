package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	sestypes "github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"golang.org/x/crypto/ssh"

	"github.com/jmbustos1/remote-dev-access/core/account"
	"github.com/jmbustos1/remote-dev-access/core/logx"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// Modo "cuentas" de esta misma imagen: la API HTTP de core/account detrás de una
// Function URL (y esta, detrás de CloudFront, en el mismo dominio que el panel).
// Correos por SES; los certificados los firma una llave que vive en KMS.

// kmsSigner firma con una llave asimétrica de KMS (ECC_NIST_P256). La privada no
// existe fuera de KMS: esta Lambda solo puede pedirle que firme.
type kmsSigner struct {
	client *kms.Client
	keyID  string
	pub    crypto.PublicKey
}

func newKMSSigner(ctx context.Context, cfg aws.Config, keyID string) (ssh.Signer, error) {
	client := kms.NewFromConfig(cfg)
	out, err := client.GetPublicKey(ctx, &kms.GetPublicKeyInput{KeyId: &keyID})
	if err != nil {
		return nil, fmt.Errorf("llave de la cuenta en KMS: %w", err)
	}
	pub, err := x509.ParsePKIXPublicKey(out.PublicKey)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromSigner(&kmsSigner{client: client, keyID: keyID, pub: pub})
}

func (k *kmsSigner) Public() crypto.PublicKey { return k.pub }

// Sign recibe el resumen SHA-256 ya calculado y devuelve la firma ECDSA en DER.
func (k *kmsSigner) Sign(_ io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	if opts.HashFunc() != crypto.SHA256 {
		return nil, errors.New("la llave de KMS firma solo SHA-256")
	}
	out, err := k.client.Sign(context.Background(), &kms.SignInput{
		KeyId: &k.keyID, Message: digest, MessageType: kmstypes.MessageTypeDigest,
		SigningAlgorithm: kmstypes.SigningAlgorithmSpecEcdsaSha256,
	})
	if err != nil {
		return nil, err
	}
	return out.Signature, nil
}

// sesMailer envía los correos de la cuenta.
type sesMailer struct {
	client *sesv2.Client
	from   string
}

func (m *sesMailer) Send(ctx context.Context, to, subject, html, text string) error {
	utf8 := aws.String("UTF-8")
	_, err := m.client.SendEmail(ctx, &sesv2.SendEmailInput{
		FromEmailAddress: &m.from,
		Destination:      &sestypes.Destination{ToAddresses: []string{to}},
		Content: &sestypes.EmailContent{Simple: &sestypes.Message{
			Subject: &sestypes.Content{Data: &subject, Charset: utf8},
			Body: &sestypes.Body{
				Html: &sestypes.Content{Data: &html, Charset: utf8},
				Text: &sestypes.Content{Data: &text, Charset: utf8},
			},
		}},
	})
	return err
}

// serveHTTP adapta un evento de Function URL a un http.Handler.
//
// originSecret: si no está vacío, solo se atienden pedidos que traen ese valor en el
// header X-NS-Origin. Lo agrega CloudFront; así nadie le habla a la Function URL
// saltándose CloudFront, y la IP del visitante (X-NS-Viewer-IP, que CloudFront
// sobrescribe siempre) es de fiar para limitar intentos.
func serveHTTP(h http.Handler, originSecret string) func(context.Context, events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
	return func(ctx context.Context, req events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
		viewerIP := req.RequestContext.HTTP.SourceIP
		if originSecret != "" {
			if subtle.ConstantTimeCompare([]byte(req.Headers["x-ns-origin"]), []byte(originSecret)) != 1 {
				return events.LambdaFunctionURLResponse{StatusCode: http.StatusForbidden, Body: `{"error":"no permitido"}`,
					Headers: map[string]string{"Content-Type": "application/json"}}, nil
			}
			if ip := req.Headers["x-ns-viewer-ip"]; ip != "" {
				viewerIP = ip
			}
		}
		body := []byte(req.Body)
		if req.IsBase64Encoded {
			var err error
			if body, err = base64.StdEncoding.DecodeString(req.Body); err != nil {
				return events.LambdaFunctionURLResponse{StatusCode: http.StatusBadRequest}, nil
			}
		}
		target := req.RawPath
		if req.RawQueryString != "" {
			target += "?" + req.RawQueryString
		}
		r, err := http.NewRequestWithContext(ctx, req.RequestContext.HTTP.Method, target, bytes.NewReader(body))
		if err != nil {
			return events.LambdaFunctionURLResponse{StatusCode: http.StatusBadRequest}, nil
		}
		for k, v := range req.Headers {
			r.Header.Set(k, v)
		}
		if len(req.Cookies) > 0 { // la Function URL entrega las cookies aparte
			r.Header.Set("Cookie", strings.Join(req.Cookies, "; "))
		}
		r.RemoteAddr = net.JoinHostPort(viewerIP, "0")

		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		res := w.Result()
		out := events.LambdaFunctionURLResponse{StatusCode: res.StatusCode, Headers: map[string]string{}, Body: w.Body.String()}
		for k, v := range res.Header {
			if k == "Set-Cookie" {
				out.Cookies = v
				continue
			}
			out.Headers[k] = strings.Join(v, ", ")
		}
		return out, nil
	}
}

// cuentas arma el servicio con lo que dejó Terraform en el entorno.
func cuentas(ctx context.Context, cfg aws.Config, store *dynamoStore, p *poster, env func(string) string) (http.Handler, error) {
	for _, k := range []string{"RDA_KMS_KEY", "RDA_BASE_URL", "RDA_SIGNALING_URL", "RDA_MAIL_FROM"} {
		if env(k) == "" {
			return nil, fmt.Errorf("falta %s", k)
		}
	}
	ca, err := newKMSSigner(ctx, cfg, env("RDA_KMS_KEY"))
	if err != nil {
		return nil, err
	}
	svc := &account.Service{
		Store: store, CA: ca,
		Mailer:       &sesMailer{client: sesv2.NewFromConfig(cfg), from: env("RDA_MAIL_FROM")},
		BaseURL:      strings.TrimRight(env("RDA_BASE_URL"), "/"),
		SignalingURL: env("RDA_SIGNALING_URL"),
	}
	// Al revocar o quitar un equipo se avisa a los demás de la cuenta por sus WebSocket
	// (la API de conexiones de la señalización: misma URL, con https en vez de wss).
	p.endpoint("https" + strings.TrimPrefix(env("RDA_SIGNALING_URL"), "wss"))
	hub := &signaling.Hub{Store: store, Poster: p}
	svc.OnRevoke = func(ctx context.Context, account, name, key string) {
		if err := hub.NotifyRevoked(ctx, account, name, key); err != nil {
			logx.For(logx.StageSignaling).Warn("no se pudo avisar la revocación", "equipo", name, "err", err)
		}
	}
	return svc.Handler(), nil
}
