package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/jmbustos1/remote-dev-access/core/account"
	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// dynamoStore implementa signaling.Store y account.Store con UNA tabla (clave "pk"):
//
//	dev#<id>            kind, name, account, pubkey o token_hash, revoked, created,
//	                    last_seen, conn (si su agente está conectado)
//	conn#<id>           device, account, addr, pending, nonce, expira
//	eph#<addr>          conn, expira: conexión de un cliente (rda ssh)
//	acct#<id>           email, name, pass_hash, verified, created
//	email#<correo>      account
//	tok#<tipo>#<hash>   value, expira: sesiones y enlaces de un solo uso
//	enroll#<hash>       inscripción pendiente o resuelta, expira
//	code#<código>       hash de la inscripción, expira
//	rate#<clave>#<n>    cuenta de intentos en una ventana, expira
//	relay#…             ver relay.go
//
// <id> es "<cuenta>/<nombre>", o el nombre solo para los dispositivos heredados (los
// que se registraron a mano con token: scripts/register-pc.sh).
//
// "expira" es el TTL de la tabla: DynamoDB borra esos ítems solo, pero con horas de
// retraso, así que el vencimiento se comprueba siempre al leer.
type dynamoStore struct {
	db    *dynamodb.Client
	table string
}

// connTTL: API Gateway corta a las 2 h; un margen por si se pierde un $disconnect.
const connTTL = 3 * time.Hour

func s(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }
func n(v int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(v, 10)}
}
func b(v bool) types.AttributeValue { return &types.AttributeValueMemberBOOL{Value: v} }
func key(pk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": s(pk)}
}

type item = map[string]types.AttributeValue

func str(it item, k string) string {
	if v, ok := it[k].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func num(it item, k string) int64 {
	if v, ok := it[k].(*types.AttributeValueMemberN); ok {
		x, _ := strconv.ParseInt(v.Value, 10, 64)
		return x
	}
	return 0
}

func boolean(it item, k string) bool {
	v, ok := it[k].(*types.AttributeValueMemberBOOL)
	return ok && v.Value
}

func isCond(err error) bool {
	var cond *types.ConditionalCheckFailedException
	return errors.As(err, &cond)
}

// get lee un ítem; notFound es el error a devolver si no está.
func (d *dynamoStore) get(ctx context.Context, pk string, notFound error) (item, error) {
	out, err := d.db.GetItem(ctx, &dynamodb.GetItemInput{TableName: &d.table, Key: key(pk), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return nil, err
	}
	if out.Item == nil {
		return nil, notFound
	}
	return out.Item, nil
}

func (d *dynamoStore) put(ctx context.Context, it item, ifNew bool) error {
	in := &dynamodb.PutItemInput{TableName: &d.table, Item: it}
	if ifNew {
		in.ConditionExpression = aws.String("attribute_not_exists(pk)")
	}
	_, err := d.db.PutItem(ctx, in)
	return err
}

func (d *dynamoStore) del(ctx context.Context, pk string) error {
	_, err := d.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: &d.table, Key: key(pk)})
	return err
}

// scan recorre los ítems cuyo pk empieza con prefix. Son pocos (equipos y conexiones
// de un producto chico); si crece, esto pasa a un índice por cuenta.
func (d *dynamoStore) scan(ctx context.Context, prefix string) ([]item, error) {
	var out []item
	p := dynamodb.NewScanPaginator(d.db, &dynamodb.ScanInput{
		TableName:      &d.table,
		ConsistentRead: aws.Bool(true), // que no se escape una fila recién escrita

		FilterExpression:          aws.String("begins_with(pk, :p)"),
		ExpressionAttributeValues: item{":p": s(prefix)},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
	}
	return out, nil
}

// ── Dispositivos ─────────────────────────────────────────────────────────────

func deviceOf(it item) signaling.Device {
	id := strings.TrimPrefix(str(it, "pk"), "dev#")
	acct, name := signaling.SplitID(id)
	return signaling.Device{
		Name: name, Account: acct, Kind: str(it, "kind"), TokenHash: str(it, "token_hash"),
		PubKey: str(it, "pubkey"), Revoked: boolean(it, "revoked"),
		Created: num(it, "created"), LastSeen: num(it, "last_seen"),
	}
}

func (d *dynamoStore) Device(ctx context.Context, id string) (signaling.Device, error) {
	it, err := d.get(ctx, "dev#"+id, signaling.ErrNotFound)
	if err != nil {
		return signaling.Device{}, err
	}
	return deviceOf(it), nil
}

func (d *dynamoStore) accountItems(ctx context.Context, acct string) ([]item, error) {
	all, err := d.scan(ctx, "dev#"+signaling.DeviceID(acct, ""))
	if err != nil {
		return nil, err
	}
	var out []item
	for _, it := range all {
		if deviceOf(it).Account == acct { // con cuenta "": descarta los "<cuenta>/…"
			out = append(out, it)
		}
	}
	return out, nil
}

func (d *dynamoStore) Devices(ctx context.Context, acct string) ([]signaling.DeviceStatus, error) {
	items, err := d.accountItems(ctx, acct)
	if err != nil {
		return nil, err
	}
	var devs []signaling.DeviceStatus
	for _, it := range items {
		dev := deviceOf(it)
		if dev.Revoked {
			continue
		}
		devs = append(devs, signaling.DeviceStatus{Name: dev.Name, Kind: dev.Kind, Online: str(it, "conn") != "", Key: dev.PubKey})
	}
	return devs, nil
}

func (d *dynamoStore) AccountDevices(ctx context.Context, acct string) ([]signaling.Device, map[string]bool, error) {
	items, err := d.accountItems(ctx, acct)
	if err != nil {
		return nil, nil, err
	}
	var devs []signaling.Device
	online := map[string]bool{}
	for _, it := range items {
		dev := deviceOf(it)
		devs = append(devs, dev)
		online[dev.Name] = str(it, "conn") != ""
	}
	return devs, online, nil
}

// PutDevice crea o actualiza un dispositivo sin tocar su conexión en curso.
func (d *dynamoStore) PutDevice(ctx context.Context, dev signaling.Device, ifNew bool) error {
	in := &dynamodb.UpdateItemInput{
		TableName: &d.table, Key: key("dev#" + dev.ID()),
		// REMOVE removed, expira: restos de una versión anterior que marcaba los equipos quitados.
		UpdateExpression:         aws.String("SET kind = :k, pubkey = :p, account = :a, #n = :n, revoked = :r, created = if_not_exists(created, :c) REMOVE removed, expira"),
		ExpressionAttributeNames: map[string]string{"#n": "name"},
		ExpressionAttributeValues: item{
			":k": s(dev.Kind), ":p": s(dev.PubKey), ":a": s(dev.Account), ":n": s(dev.Name), ":r": b(dev.Revoked), ":c": n(dev.Created),
		},
	}
	if ifNew {
		in.ConditionExpression = aws.String("attribute_not_exists(pk)")
	}
	_, err := d.db.UpdateItem(ctx, in)
	if isCond(err) {
		return signaling.ErrExists
	}
	return err
}

// Llaves revocadas: una fila por cuenta y huella ("rev#<cuenta>#<huella>"), con
// vencimiento. Aparte de los dispositivos: no dependen de su nombre ni de que sigan listados.
func (d *dynamoStore) RevokeKey(ctx context.Context, acct, fingerprint string, exp int64) error {
	return d.put(ctx, item{"pk": s("rev#" + acct + "#" + fingerprint), "vence": n(exp), "expira": n(exp)}, false)
}

func (d *dynamoStore) UnrevokeKey(ctx context.Context, acct, fingerprint string) error {
	return d.del(ctx, "rev#"+acct+"#"+fingerprint)
}

func (d *dynamoStore) KeyRevoked(ctx context.Context, acct, fingerprint string) (bool, error) {
	it, err := d.get(ctx, "rev#"+acct+"#"+fingerprint, account.ErrNotFound)
	if errors.Is(err, account.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return time.Now().Unix() <= num(it, "vence"), nil
}

func (d *dynamoStore) RevokedKeys(ctx context.Context, acct string) ([]string, error) {
	prefix := "rev#" + acct + "#"
	items, err := d.scan(ctx, prefix)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, it := range items {
		if time.Now().Unix() <= num(it, "vence") { // el TTL de la tabla borra con retraso
			out = append(out, strings.TrimPrefix(str(it, "pk"), prefix))
		}
	}
	return out, nil
}

// DeleteDevice borra el registro primero (así no puede reconectarse) y después sus conexiones.
func (d *dynamoStore) DeleteDevice(ctx context.Context, id string) error {
	if err := d.del(ctx, "dev#"+id); err != nil {
		return err
	}
	return d.DropConnections(ctx, id)
}

// DropConnections olvida las conexiones de un dispositivo: su agente y sus clientes.
// Sus próximos mensajes se rechazan (no hay conn#) y deja de ser alcanzable.
func (d *dynamoStore) DropConnections(ctx context.Context, id string) error {
	conns, err := d.scan(ctx, "conn#")
	if err != nil {
		return err
	}
	for _, it := range conns {
		if str(it, "device") != id {
			continue
		}
		if err := d.del(ctx, str(it, "pk")); err != nil {
			return err
		}
		if addr := str(it, "addr"); strings.Contains(addr, "~") {
			d.del(ctx, "eph#"+addr)
		}
	}
	_, err = d.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &d.table, Key: key("dev#" + id),
		UpdateExpression: aws.String("REMOVE conn"), ConditionExpression: aws.String("attribute_exists(pk)"),
	})
	if isCond(err) {
		return nil
	}
	return err
}

// ── Conexiones ───────────────────────────────────────────────────────────────

func (d *dynamoStore) PutConn(ctx context.Context, connID string, c signaling.Conn) error {
	it := item{
		"pk": s("conn#" + connID), "device": s(c.Device), "account": s(c.Account), "addr": s(c.Addr),
		"pending": b(c.Pending), "expira": n(time.Now().Add(connTTL).Unix()),
	}
	if len(c.Nonce) > 0 {
		it["nonce"] = &types.AttributeValueMemberB{Value: c.Nonce}
	}
	return d.put(ctx, it, false)
}

func (d *dynamoStore) Conn(ctx context.Context, connID string) (signaling.Conn, error) {
	it, err := d.get(ctx, "conn#"+connID, signaling.ErrNotFound)
	if err != nil {
		return signaling.Conn{}, err
	}
	c := signaling.Conn{Device: str(it, "device"), Account: str(it, "account"), Addr: str(it, "addr"), Pending: boolean(it, "pending")}
	if c.Device == "" {
		// Una fila sin dispositivo no es una conexión autenticada (no debería existir).
		return signaling.Conn{}, signaling.ErrNotFound
	}
	if c.Addr == "" { // conexión creada por una versión anterior de la Lambda
		c.Addr = c.Device
	}
	if v, ok := it["nonce"].(*types.AttributeValueMemberB); ok {
		c.Nonce = v.Value
	}
	return c, nil
}

func (d *dynamoStore) Activate(ctx context.Context, connID string) error {
	c, err := d.Conn(ctx, connID)
	if err != nil {
		return err
	}
	// Con condición: si otra invocación borró la fila entre la lectura y esta escritura
	// (p. ej. una prueba inválida en paralelo), UpdateItem la recrearía vacía, sin cuenta.
	if _, err := d.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &d.table, Key: key("conn#" + connID),
		UpdateExpression:          aws.String("SET pending = :f REMOVE nonce"),
		ConditionExpression:       aws.String("attribute_exists(pk) AND attribute_exists(device)"),
		ExpressionAttributeValues: item{":f": b(false)},
	}); err != nil {
		if isCond(err) {
			return signaling.ErrNotFound
		}
		return err
	}
	if strings.Contains(c.Addr, "~") { // cliente: convive con el agente del mismo equipo
		return d.put(ctx, item{"pk": s("eph#" + c.Addr), "conn": s(connID), "expira": n(time.Now().Add(connTTL).Unix())}, false)
	}
	// Agente: una conexión por dispositivo; la nueva reemplaza a la anterior.
	out, err := d.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &d.table, Key: key("dev#" + c.Addr),
		UpdateExpression:          aws.String("SET conn = :c, last_seen = :t"),
		ConditionExpression:       aws.String("attribute_exists(pk)"),
		ExpressionAttributeValues: item{":c": s(connID), ":t": n(time.Now().Unix())},
		ReturnValues:              types.ReturnValueUpdatedOld,
	})
	if err != nil {
		return err
	}
	// La conexión que tenía antes ese equipo se olvida: su dueño (otro agente con la misma
	// identidad, o el mismo antes de reconectar) recibe el corte en su próximo mensaje y
	// vuelve a conectarse. Si no, seguía recibiendo "pong" sin que nadie pudiera alcanzarlo.
	if old := str(out.Attributes, "conn"); old != "" && old != connID {
		d.del(ctx, "conn#"+old)
	}
	return nil
}

func (d *dynamoStore) ClearConnection(ctx context.Context, connID string) (string, error) {
	c, err := d.Conn(ctx, connID)
	if err != nil {
		return "", err
	}
	if err := d.del(ctx, "conn#"+connID); err != nil {
		return "", err
	}
	// Solo si sigue siendo SU conexión: un reconectado rápido ya pudo escribir otra.
	cond := item{":c": s(connID)}
	if strings.Contains(c.Addr, "~") {
		_, err = d.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{
			TableName: &d.table, Key: key("eph#" + c.Addr),
			ConditionExpression: aws.String("conn = :c"), ExpressionAttributeValues: cond,
		})
	} else {
		_, err = d.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
			TableName: &d.table, Key: key("dev#" + c.Addr),
			UpdateExpression: aws.String("REMOVE conn"), ConditionExpression: aws.String("conn = :c"), ExpressionAttributeValues: cond,
		})
	}
	if isCond(err) {
		err = nil
	}
	return c.Addr, err
}

func (d *dynamoStore) AccountConns(ctx context.Context, acct string) ([]string, error) {
	items, err := d.scan(ctx, "conn#")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, it := range items {
		if str(it, "account") == acct && str(it, "device") != "" && !boolean(it, "pending") {
			out = append(out, strings.TrimPrefix(str(it, "pk"), "conn#"))
		}
	}
	return out, nil
}

func (d *dynamoStore) ConnectionOf(ctx context.Context, addr string) (string, error) {
	pk := "dev#" + addr
	if strings.Contains(addr, "~") {
		pk = "eph#" + addr
	}
	it, err := d.get(ctx, pk, signaling.ErrNotFound)
	if err != nil {
		return "", err
	}
	if c := str(it, "conn"); c != "" {
		return c, nil
	}
	return "", signaling.ErrNotFound
}

// ── Cuentas ──────────────────────────────────────────────────────────────────

func accountItem(a account.Account) item {
	return item{"pk": s("acct#" + a.ID), "email": s(a.Email), "name": s(a.Name), "pass_hash": s(a.PassHash),
		"verified": b(a.Verified), "created": n(a.Created), "epoch": n(a.Epoch)}
}

// CreateAccount escribe la cuenta y reserva su correo en una sola transacción.
func (d *dynamoStore) CreateAccount(ctx context.Context, a account.Account) error {
	ifNew := aws.String("attribute_not_exists(pk)")
	_, err := d.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: &types.Put{TableName: &d.table, Item: item{"pk": s("email#" + a.Email), "account": s(a.ID)}, ConditionExpression: ifNew}},
		{Put: &types.Put{TableName: &d.table, Item: accountItem(a), ConditionExpression: ifNew}},
	}})
	var canceled *types.TransactionCanceledException
	if errors.As(err, &canceled) {
		return account.ErrExists
	}
	return err
}

func (d *dynamoStore) Account(ctx context.Context, id string) (account.Account, error) {
	it, err := d.get(ctx, "acct#"+id, account.ErrNotFound)
	if err != nil {
		return account.Account{}, err
	}
	return account.Account{ID: id, Email: str(it, "email"), Name: str(it, "name"), PassHash: str(it, "pass_hash"),
		Verified: boolean(it, "verified"), Created: num(it, "created"), Epoch: num(it, "epoch")}, nil
}

func (d *dynamoStore) AccountByEmail(ctx context.Context, email string) (account.Account, error) {
	it, err := d.get(ctx, "email#"+email, account.ErrNotFound)
	if err != nil {
		return account.Account{}, err
	}
	return d.Account(ctx, str(it, "account"))
}

func (d *dynamoStore) UpdateAccount(ctx context.Context, a account.Account) error {
	_, err := d.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: &d.table, Item: accountItem(a),
		ConditionExpression: aws.String("attribute_exists(pk)")})
	if isCond(err) {
		return account.ErrNotFound
	}
	return err
}

func (d *dynamoStore) PutToken(ctx context.Context, kind, hash, value string, exp int64) error {
	return d.put(ctx, item{"pk": s("tok#" + kind + "#" + hash), "value": s(value), "expira": n(exp)}, false)
}

func (d *dynamoStore) Token(ctx context.Context, kind, hash string) (string, error) {
	it, err := d.get(ctx, "tok#"+kind+"#"+hash, account.ErrNotFound)
	if err != nil {
		return "", err
	}
	if time.Now().Unix() > num(it, "expira") {
		return "", account.ErrNotFound
	}
	return str(it, "value"), nil
}

func (d *dynamoStore) DeleteToken(ctx context.Context, kind, hash string) error {
	return d.del(ctx, "tok#"+kind+"#"+hash)
}

// Las inscripciones se guardan una hora más de lo que valen, para poder responder
// "vencida" en vez de "no existe".
func (d *dynamoStore) PutEnrollment(ctx context.Context, e account.Enrollment) error {
	ttl := n(e.Expires + 3600)
	if err := d.put(ctx, item{"pk": s("code#" + e.UserCode), "hash": s(e.CodeHash), "expira": ttl}, false); err != nil {
		return err
	}
	return d.put(ctx, item{
		"pk": s("enroll#" + e.CodeHash), "user_code": s(e.UserCode), "name": s(e.Name), "kind": s(e.Kind),
		"pubkey": s(e.PubKey), "state": s(e.State), "account": s(e.Account), "cert": s(e.Cert), "owner": s(e.Owner),
		"vence": n(e.Expires), "expira": ttl,
	}, false)
}

func (d *dynamoStore) Enrollment(ctx context.Context, codeHash string) (account.Enrollment, error) {
	it, err := d.get(ctx, "enroll#"+codeHash, account.ErrNotFound)
	if err != nil {
		return account.Enrollment{}, err
	}
	return account.Enrollment{CodeHash: codeHash, UserCode: str(it, "user_code"), Name: str(it, "name"), Kind: str(it, "kind"),
		PubKey: str(it, "pubkey"), State: str(it, "state"), Account: str(it, "account"), Cert: str(it, "cert"), Owner: str(it, "owner"), Expires: num(it, "vence")}, nil
}

func (d *dynamoStore) EnrollmentByUserCode(ctx context.Context, userCode string) (account.Enrollment, error) {
	it, err := d.get(ctx, "code#"+userCode, account.ErrNotFound)
	if err != nil {
		return account.Enrollment{}, err
	}
	return d.Enrollment(ctx, str(it, "hash"))
}

// Hit cuenta en ventanas fijas: un contador por clave y por tramo de tiempo.
func (d *dynamoStore) Hit(ctx context.Context, k string, window time.Duration) (int, error) {
	now := time.Now().Unix()
	w := int64(window.Seconds())
	out, err := d.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &d.table, Key: key("rate#" + k + "#" + strconv.FormatInt(now/w, 10)),
		UpdateExpression:          aws.String("ADD hits :one SET expira = :e"),
		ExpressionAttributeValues: item{":one": n(1), ":e": n(now + 2*w)},
		ReturnValues:              types.ReturnValueUpdatedNew,
	})
	if err != nil {
		return 0, err
	}
	return int(num(out.Attributes, "hits")), nil
}
