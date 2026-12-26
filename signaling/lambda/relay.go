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
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/jmbustos1/remote-dev-access/core/logx"
)

// fargateRelay implementa signaling.RelayProvider con una tarea de Fargate bajo
// demanda. No pregunta por la tarea ni por su IP: el propio relay se anuncia en
// la tabla (fila "relay#endpoint": addr + seen, con un latido cada 30 s).
//
//	relay vivo (latido reciente)  → se devuelve su dirección
//	sin relay                     → se lanza la tarea (una sola: fila "relay#launch"
//	                                 como candado) y se responde "arrancando"
type fargateRelay struct {
	db      *dynamodb.Client
	table   string
	ecs     *ecs.Client
	cluster string
	taskDef string
	subnets []string
	sg      string
}

const (
	relayEndpointKey = "relay#endpoint"
	relayLaunchKey   = "relay#launch"
	relayFresh       = 75 * time.Second  // latido cada 30 s: con 2 perdidos se da por muerto
	relayLaunchLock  = 120 * time.Second // no lanzar otra tarea mientras la primera arranca
)

func (r *fargateRelay) Endpoint(ctx context.Context) (string, error) {
	out, err := r.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(r.table),
		Key:            map[string]types.AttributeValue{"pk": s(relayEndpointKey)},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return "", err
	}
	now := time.Now().Unix()
	if out.Item != nil {
		seen := num(out.Item, "seen")
		if addr := str(out.Item, "addr"); addr != "" && now-seen < int64(relayFresh.Seconds()) {
			return addr, nil
		}
	}

	// No hay relay vivo. El candado evita lanzar dos tareas si llegan dos pedidos juntos.
	_, err = r.db.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(r.table),
		Item: map[string]types.AttributeValue{
			"pk":     s(relayLaunchKey),
			"until":  &types.AttributeValueMemberN{Value: strconv.FormatInt(now+int64(relayLaunchLock.Seconds()), 10)},
			"expira": &types.AttributeValueMemberN{Value: strconv.FormatInt(now+3600, 10)}, // TTL de la tabla
		},
		ConditionExpression:       aws.String("attribute_not_exists(pk) OR #u < :now"),
		ExpressionAttributeNames:  map[string]string{"#u": "until"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":now": &types.AttributeValueMemberN{Value: strconv.FormatInt(now, 10)}},
	})
	var busy *types.ConditionalCheckFailedException
	if errors.As(err, &busy) {
		return "", nil // otra invocación ya la lanzó: sigue arrancando
	}
	if err != nil {
		return "", err
	}
	res, err := r.ecs.RunTask(ctx, &ecs.RunTaskInput{
		// Las etiquetas de la definición pasan a la tarea: sin esto, el gasto del relay no
		// lleva la etiqueta que mira la alerta de presupuesto.
		PropagateTags:  ecstypes.PropagateTagsTaskDefinition,
		Cluster:        aws.String(r.cluster),
		TaskDefinition: aws.String(r.taskDef),
		LaunchType:     ecstypes.LaunchTypeFargate,
		Count:          aws.Int32(1),
		NetworkConfiguration: &ecstypes.NetworkConfiguration{
			AwsvpcConfiguration: &ecstypes.AwsVpcConfiguration{
				Subnets:        r.subnets,
				SecurityGroups: []string{r.sg},
				AssignPublicIp: ecstypes.AssignPublicIpEnabled, // IP pública propia: sin balanceador
			},
		},
	})
	if err != nil {
		return "", err
	}
	if len(res.Failures) > 0 {
		return "", errors.New("RunTask: " + aws.ToString(res.Failures[0].Reason))
	}
	logx.For(logx.StageRelay).Info("relay lanzado en Fargate", "tareas", len(res.Tasks))
	return "", nil
}

// newFargateRelay arma el proveedor desde el entorno, o nil si no está configurado.
func newFargateRelay(db *dynamodb.Client, table string, cfg aws.Config, env func(string) string) *fargateRelay {
	cluster, task, subnets, sg := env("RDA_RELAY_CLUSTER"), env("RDA_RELAY_TASK"), env("RDA_RELAY_SUBNETS"), env("RDA_RELAY_SG")
	if cluster == "" || task == "" || subnets == "" || sg == "" {
		return nil
	}
	return &fargateRelay{db: db, table: table, ecs: ecs.NewFromConfig(cfg), cluster: cluster, taskDef: task, subnets: strings.Split(subnets, ","), sg: sg}
}
