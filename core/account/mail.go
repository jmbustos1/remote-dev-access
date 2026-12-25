package account

import (
	"html"
	"strings"
)

func greeting(name string) string {
	if name = strings.TrimSpace(name); name == "" {
		return "Hola"
	}
	return "Hola " + name
}

func layout(title, hello, body, button, url, footer string) string {
	e := html.EscapeString
	return `<!doctype html><html lang="es"><body style="margin:0;background:#050506;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#f5f5f7">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:40px 16px">
<table role="presentation" width="480" cellpadding="0" cellspacing="0" style="max-width:480px;background:#0b0b0e;border:1px solid #26262c">
<tr><td style="height:6px;background:#e0202f;font-size:0">&nbsp;</td></tr>
<tr><td style="padding:32px">
<p style="margin:0 0 24px;font-size:13px;letter-spacing:.14em;text-transform:uppercase;color:#a3a3ad">NetSpider</p>
<h1 style="margin:0 0 16px;font-size:22px;line-height:1.25;color:#f5f5f7">` + e(title) + `</h1>
<p style="margin:0 0 8px;font-size:15px;line-height:1.6;color:#f5f5f7">` + e(hello) + `,</p>
<p style="margin:0 0 28px;font-size:15px;line-height:1.6;color:#c9c9d1">` + e(body) + `</p>
<p style="margin:0 0 28px"><a href="` + e(url) + `" style="display:inline-block;background:#e0202f;color:#ffffff;text-decoration:none;font-weight:600;font-size:15px;padding:13px 22px">` + e(button) + `</a></p>
<p style="margin:0 0 8px;font-size:13px;line-height:1.6;color:#a3a3ad">Si el botón no funciona, copia este enlace en tu navegador:</p>
<p style="margin:0 0 24px;font-size:13px;line-height:1.5;word-break:break-all"><a href="` + e(url) + `" style="color:#6aa6e8">` + e(url) + `</a></p>
<p style="margin:0;font-size:13px;line-height:1.6;color:#a3a3ad">` + e(footer) + `</p>
</td></tr></table></td></tr></table></body></html>`
}

func verifyEmail(name, url string) (htmlBody, text string) {
	body := "Confirma que este correo es tuyo para terminar de crear tu cuenta."
	foot := "El enlace vale por 24 horas. Si no creaste una cuenta, ignora este correo."
	return layout("Confirma tu correo", greeting(name), body, "Confirmar correo", url, foot),
		greeting(name) + ",\n\n" + body + "\n\n" + url + "\n\n" + foot + "\n"
}

func resetEmail(name, url string) (htmlBody, text string) {
	body := "Recibimos un pedido para cambiar la contraseña de tu cuenta."
	foot := "El enlace vale por 30 minutos y se puede usar una sola vez. Si no lo pediste, ignora este correo: tu contraseña no cambia."
	return layout("Recupera tu contraseña", greeting(name), body, "Elegir una contraseña nueva", url, foot),
		greeting(name) + ",\n\n" + body + "\n\n" + url + "\n\n" + foot + "\n"
}
