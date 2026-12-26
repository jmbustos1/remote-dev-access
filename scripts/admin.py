#!/usr/bin/env python3
"""Administración de NetSpider desde tu PC, con tus credenciales de AWS.

No hay una "API key de administrador": sería un secreto más que cuidar, y quien tiene
las credenciales de AWS ya puede hacer todo esto. Este script solo junta los comandos.

  scripts/admin.py errores [30m]            errores recientes de las dos Lambdas
  scripts/admin.py logs cuentas|senal [30m] logs completos de una
  scripts/admin.py cuentas                  cuentas: correo, verificada, equipos
  scripts/admin.py equipos <correo>         equipos de una cuenta
  scripts/admin.py desbloquear <correo>     borra los contadores de intentos de ese correo
  scripts/admin.py cerrar-sesiones <correo> cierra todas sus sesiones del panel
  scripts/admin.py revocar <correo> <equipo>  lo deja fuera; los demás equipos lo aplican al
                                            pedir su lista (al reconectar o en ≤10 min). Para
                                            cortar al instante, revocar desde el panel.
  scripts/admin.py borrar-cuenta <correo>   borra la cuenta, sus equipos y sus sesiones (pregunta antes)

Si a alguien no le llega el correo de verificación: que use "Olvidé mi contraseña" (ese
enlace también confirma el correo). No hay comando para verificar a mano a propósito: la
cuenta quedaría con la contraseña de quien la registró primero, que puede no ser su dueño.

La tabla sale de signaling/terraform (o de la variable RDA_TABLA).
"""
import json
import os
import subprocess
import sys
import time

RAIZ = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LOGS = {"cuentas": "/aws/lambda/netspider-app-cuentas", "senal": "/aws/lambda/remote-dev-access-signaling"}


def aws(*args, salida=True):
    r = subprocess.run(["aws", *args, "--output", "json"], capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit("aws " + " ".join(args[:2]) + ": " + r.stderr.strip())
    return json.loads(r.stdout) if salida and r.stdout.strip() else None


def tabla():
    if os.environ.get("RDA_TABLA"):
        return os.environ["RDA_TABLA"]
    r = subprocess.run(["terraform", "-chdir=" + os.path.join(RAIZ, "signaling", "terraform"), "output", "-raw", "tabla"],
                       capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit("no pude leer la tabla de signaling/terraform: define RDA_TABLA")
    return r.stdout.strip()


def plano(item):
    """{'pk': {'S': 'x'}, 'n': {'N': '3'}} → {'pk': 'x', 'n': 3}"""
    out = {}
    for k, v in item.items():
        (t, val), = v.items()
        out[k] = int(val) if t == "N" else val
    return out


def scan(prefijo):
    items, inicio = [], None
    while True:
        args = ["dynamodb", "scan", "--table-name", T, "--filter-expression", "begins_with(pk, :p)",
                "--expression-attribute-values", json.dumps({":p": {"S": prefijo}})]
        if inicio:
            args += ["--exclusive-start-key", json.dumps(inicio)]
        r = aws(*args)
        items += [plano(i) for i in r["Items"]]
        inicio = r.get("LastEvaluatedKey")
        if not inicio:
            return items


def get(pk):
    r = aws("dynamodb", "get-item", "--table-name", T, "--key", json.dumps({"pk": {"S": pk}}), "--consistent-read")
    return plano(r["Item"]) if r and "Item" in r else None


def borrar(pk):
    aws("dynamodb", "delete-item", "--table-name", T, "--key", json.dumps({"pk": {"S": pk}}), salida=False)


def update(pk, expr, valores):
    aws("dynamodb", "update-item", "--table-name", T, "--key", json.dumps({"pk": {"S": pk}}),
        "--update-expression", expr, "--condition-expression", "attribute_exists(pk)",
        "--expression-attribute-values", json.dumps(valores), salida=False)


def cuenta(correo):
    e = get("email#" + correo.strip().lower())
    if not e:
        sys.exit("no hay una cuenta con ese correo")
    return e["account"]


def equipos_de(cid):
    return scan("dev#" + cid + "/")


def de_cuenta(valor, cid):
    """¿Ese token es de la cuenta? Sesiones y enlaces de recuperación guardan
    "<cuenta>|<época>" (antes, solo "<cuenta>"); los de verificación, un JSON con "id"."""
    valor = str(valor)
    if valor.startswith("{"):
        try:
            return json.loads(valor).get("id") == cid
        except ValueError:
            return False
    return valor.split("|", 1)[0] == cid


def huella(pubkey):
    """Huella SHA256 de una llave pública en formato OpenSSH (la que usa el resto del sistema)."""
    import base64
    import hashlib
    blob = base64.b64decode(pubkey.split()[1])
    return "SHA256:" + base64.b64encode(hashlib.sha256(blob).digest()).decode().rstrip("=")


def fecha(unix):
    return time.strftime("%Y-%m-%d %H:%M", time.localtime(unix)) if unix else "—"


def logs(grupo, desde, filtro=None):
    args = ["aws", "logs", "tail", grupo, "--since", desde, "--format", "short"]
    if filtro:
        args += ["--filter-pattern", filtro]
    subprocess.run(args)


def main(argv):
    global T
    if not argv or argv[0] in ("-h", "--help"):
        sys.exit(__doc__)
    cmd, resto = argv[0], argv[1:]
    if cmd == "errores":
        desde = resto[0] if resto else "30m"
        for nombre, grupo in LOGS.items():
            print(f"── {nombre} ({grupo}), últimos {desde} ──")
            logs(grupo, desde, '?"level=ERROR" ?"level=WARN" ?"panic" ?"Task timed out" ?"errorMessage"')
        return
    if cmd == "logs":
        if not resto or resto[0] not in LOGS:
            sys.exit("uso: scripts/admin.py logs cuentas|senal [30m]")
        return logs(LOGS[resto[0]], resto[1] if len(resto) > 1 else "30m")

    T = tabla()
    if cmd == "cuentas":
        todas = scan("acct#")
        devs = scan("dev#")
        for a in sorted(todas, key=lambda a: a.get("created", 0)):
            cid = a["pk"][len("acct#"):]
            n = sum(1 for d in devs if d["pk"].startswith("dev#" + cid + "/"))
            print(f"{a.get('email', ''):38} {'verificada' if a.get('verified') else 'SIN VERIFICAR':14} {n} equipos   creada {fecha(a.get('created'))}   id {cid}")
        print(f"{len(todas)} cuentas")
    elif cmd == "equipos" and resto:
        cid = cuenta(resto[0])
        for d in equipos_de(cid):
            estado = "REVOCADO" if d.get("revoked") else ("en línea" if d.get("conn") else "desconectado")
            print(f"{d['pk'].split('/', 1)[1]:26} {d.get('kind', ''):6} {estado:13} agregado {fecha(d.get('created'))}   visto {fecha(d.get('last_seen'))}")
    elif cmd == "desbloquear" and resto:
        correo = resto[0].strip().lower()
        n = 0
        for tipo in ("login", "register", "forgot"):
            for it in scan(f"rate#{tipo}:{correo}#"):
                borrar(it["pk"])
                n += 1
        print(f"✓ {n} contadores borrados")
    elif cmd == "cerrar-sesiones" and resto:
        cid = cuenta(resto[0])
        ses = [s for s in scan("tok#session#") if de_cuenta(s.get("value", ""), cid)]
        for s in ses:
            borrar(s["pk"])
        print(f"✓ {len(ses)} sesiones cerradas")
    elif cmd == "revocar" and len(resto) == 2:
        cid = cuenta(resto[0])
        pk = f"dev#{cid}/{resto[1]}"
        dev = get(pk)
        if not dev:
            sys.exit("esa cuenta no tiene un equipo con ese nombre")
        # Igual que el servicio: primero la llave (lo que consultan los demás equipos),
        # después la marca del equipo y sus conexiones.
        vence = int(time.time()) + 72 * 3600  # vida de un certificado (48 h) + un día
        aws("dynamodb", "put-item", "--table-name", T, "--item", json.dumps({
            "pk": {"S": f"rev#{cid}#{huella(dev['pubkey'])}"}, "vence": {"N": str(vence)}, "expira": {"N": str(vence)}}), salida=False)
        aws("dynamodb", "update-item", "--table-name", T, "--key", json.dumps({"pk": {"S": pk}}),
            "--update-expression", "SET revoked = :t REMOVE conn", "--expression-attribute-values", json.dumps({":t": {"BOOL": True}}), salida=False)
        for c in scan("conn#"):
            if c.get("device") == f"{cid}/{resto[1]}":
                borrar(c["pk"])
        print("✓ revocado: no puede volver a conectarse. Los demás equipos cortan sus terminales al pedir "
              "la lista (al reconectar o en ≤10 min); para cortar al instante, revocar desde el panel.")
    elif cmd == "borrar-cuenta" and resto:
        correo = resto[0].strip().lower()
        cid = cuenta(correo)
        devs = equipos_de(cid)
        if input(f"Borrar la cuenta de {correo} y sus {len(devs)} equipos. Escribe el correo para confirmar: ").strip().lower() != correo:
            sys.exit("no se borró nada")
        for d in devs:
            borrar(d["pk"])
        for c in scan("conn#"):
            if c.get("account") == cid:
                borrar(c["pk"])
        for s in scan("tok#"):
            if de_cuenta(s.get("value", ""), cid):
                borrar(s["pk"])
        for r in scan(f"rev#{cid}#"):
            borrar(r["pk"])
        borrar("acct#" + cid)
        borrar("email#" + correo)
        print("✓ cuenta borrada")
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
