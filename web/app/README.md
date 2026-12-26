# Panel y app de escritorio de NetSpider

Next.js (app router) con exportación estática, mismo stack que `web/landing/`. Un solo proyecto
con dos superficies que comparten el sistema de diseño:

- **Panel de cuenta**: `/login`, `/register`, `/forgot`, `/reset?token=…`, `/verify?token=…`,
  `/activate?code=…` (aprobar un equipo), `/` (equipos de la cuenta) y `/phone?ticket=…` (adonde
  lleva el QR para agregar un celular; no pide sesión).
- **Ventana de la app de escritorio**: `/desktop#t=<token>`, que el agente sirve en `127.0.0.1`.

El contrato con el backend está en [`docs/api-cuentas.md`](../../docs/api-cuentas.md).

```bash
pnpm install
pnpm dev             # http://localhost:3100 (espera la API en el mismo origen)
pnpm dev:mock        # lo mismo, con datos de prueba y sin backend
pnpm build           # genera out/ (HTML estático; cada ruta es carpeta/index.html)
pnpm typecheck
```

`out/` no necesita servidor de Node: se sirve tal cual desde el mismo origen que `/api` y va
embebido en el binario Go para `/desktop`. No hay route handlers ni middleware; los parámetros de
la URL se leen en el navegador.

## Dónde está cada cosa

- `lib/api.ts`: todas las llamadas, con tipos. `/api/*` usa la cookie de sesión; `/local/*` manda
  el token de `location.hash` en la cabecera `X-NS-Local` (vive solo en memoria).
- `components/qr.tsx` y `components/phone-enroll.tsx`: el QR (SVG, negro sobre blanco, con
  `qrcode-generator`) y su ciclo: rota 5 s antes de vencer, pregunta cada 2 s y confirma con código.
- `lib/mock.ts`: el backend de mentira. `lib/i18n.ts`: todos los textos, en inglés y español.
- `app/globals.css`: paleta de la landing + estilo Bauhaus (círculo = estado, cuadrado =
  computador, triángulo = celular; bloques planos, esquinas rectas, sin brillos).
- `components/`: marco con barra lateral, pantallas sin sesión, diálogo de "agregar equipo", piezas.
- `?lang=es` fuerza el idioma (por defecto inglés; el botón EN/ES lo recuerda).

## Modo de prueba (sin backend)

Se activa con `NEXT_PUBLIC_MOCK=1` al compilar o al correr `dev`, o agregando `?mock=1` a cualquier
URL (queda activo en esa pestaña; `?mock=0` lo apaga). Aparece la etiqueta "MOCK DATA" abajo a la
derecha. Los datos viven en memoria: recargar la página los reinicia.

| Parámetro | Qué muestra |
|---|---|
| `auth=out` | Sin sesión: `/` y `/activate` mandan a `/login?next=…` y vuelven al entrar |
| `devices=empty` | Cuenta sin equipos (estado vacío) |
| `dialog=add-phone` | Abre "Agregar equipo" en la pestaña Celular, con el QR (también funciona sin mock) |
| `qr=wait` / `qr=fast` | Nadie escanea el QR / nadie escanea y el QR rota cada 15 s. Sin el parámetro, un celular (`pixel-9`, código `P4X-9TD`) lo "escanea" solo a los 6 s |
| `dialog=add` | Abre el diálogo "Agregar equipo" (también funciona sin mock) |
| `desktop=on` | App de escritorio inscrita, acceso encendido, con sesiones (por defecto) |
| `desktop=idle` / `connecting` / `off` | Inscrita sin sesiones / conectando a la señalización / acceso apagado |
| `desktop=new` | Sin inscribir: flujo completo; la aprobación llega sola a los 7 s |
| `desktop=pending` / `approved` / `denied` / `expired` | Sin inscribir, con el pedido en ese estado |
| `fail=1` | Todos los pedidos responden 500 (estados de error) |
| `slow=1` | Latencia de 1,6 s (estados de carga) |
| `still=1` | Sin latencia ni animaciones (capturas) |

Datos que disparan cada respuesta:

- Inicio de sesión: cualquier correo y contraseña entra. `unverified@example.com` responde 403
  (correo sin verificar), la contraseña `wrong` responde 401 y `limit@example.com` responde 429.
- Registro: `taken@example.com` responde 409.
- `/verify` y `/reset`: el token `expired` responde 400; cualquier otro sirve.
- Códigos de equipo: `K7M-42Q` (computador pendiente), `P4X-9TD` (celular pendiente), `EXP-000`
  (vencido); cualquier otro no existe.

Ejemplos: `/?mock=1`, `/?mock=1&dialog=add`, `/activate/?mock=1&code=K7M-42Q`,
`/login/?mock=1&auth=out`, `/desktop/?mock=1&desktop=new`.
