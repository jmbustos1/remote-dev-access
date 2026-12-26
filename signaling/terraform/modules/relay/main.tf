# Relay bajo demanda: el último escalón de la conexión (core/relay). Una tarea de
# Fargate con IP pública propia (sin balanceador ni NAT Gateway, que son lo caro).
# La lanza la Lambda de señalización cuando alguien lo pide, y se apaga sola tras
# un rato sin sesiones. Mientras no se usa, cuesta 0.

variable "prefijo" { type = string }
variable "tabla" { type = string }
variable "tabla_arn" { type = string }
variable "rol_lambda_nombre" { type = string }
variable "dias_retencion_logs" { type = number }
variable "retener" { type = number }
variable "tag_imagen" { type = string }
variable "puerto" { type = number }
variable "minutos_sin_uso" { type = number }

data "aws_region" "actual" {}

# ─── Imagen ──────────────────────────────────────────────────────────────────
resource "aws_ecr_repository" "relay" {
  name                 = "${var.prefijo}-relay"
  image_tag_mutability = "MUTABLE"
  image_scanning_configuration { scan_on_push = true }
}

resource "aws_ecr_lifecycle_policy" "relay" {
  repository = aws_ecr_repository.relay.name
  policy = jsonencode({
    rules = [{
      rulePriority = 1
      description  = "Conservar solo las ultimas ${var.retener} imagenes"
      selection    = { tagStatus = "any", countType = "imageCountMoreThan", countNumber = var.retener }
      action       = { type = "expire" }
    }]
  })
}

# ─── Secreto compartido entre la señalización y el relay ─────────────────────
# Con él la Lambda firma las credenciales de cada sesión y el relay las verifica.
# Los clientes nunca lo ven. Queda en el estado de Terraform (local, fuera de git).
resource "random_password" "secreto" {
  length  = 48
  special = false
}

# ─── Red: la VPC por defecto, con IP pública en la tarea ─────────────────────
data "aws_vpc" "defecto" {
  default = true
}

data "aws_subnets" "publicas" {
  filter {
    name   = "vpc-id"
    values = [data.aws_vpc.defecto.id]
  }
  filter {
    name   = "default-for-az"
    values = ["true"]
  }
}

resource "aws_security_group" "relay" {
  name        = "${var.prefijo}-relay"
  description = "Relay de remote-dev-access: UDP entrante en un solo puerto"
  vpc_id      = data.aws_vpc.defecto.id

  ingress {
    description = "Paquetes de los dos lados de cada sesion"
    protocol    = "udp"
    from_port   = var.puerto
    to_port     = var.puerto
    cidr_blocks = ["0.0.0.0/0"]
  }
  egress {
    description = "Respuestas, STUN, DynamoDB y ECR"
    protocol    = "-1"
    from_port   = 0
    to_port     = 0
    cidr_blocks = ["0.0.0.0/0"]
  }
}

# ─── Roles ───────────────────────────────────────────────────────────────────
data "aws_iam_policy_document" "asumir_tarea" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ecs-tasks.amazonaws.com"]
    }
  }
}

# Rol con que ECS arranca la tarea: bajar la imagen y escribir logs.
resource "aws_iam_role" "arranque" {
  name               = "${var.prefijo}-relay-arranque"
  assume_role_policy = data.aws_iam_policy_document.asumir_tarea.json
}

resource "aws_iam_role_policy_attachment" "arranque" {
  role       = aws_iam_role.arranque.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"
}

# Rol del programa: solo puede escribir y borrar SU fila de anuncio en la tabla.
resource "aws_iam_role" "tarea" {
  name               = "${var.prefijo}-relay-tarea"
  assume_role_policy = data.aws_iam_policy_document.asumir_tarea.json
}

data "aws_iam_policy_document" "tarea" {
  statement {
    sid       = "Anunciarse"
    actions   = ["dynamodb:PutItem", "dynamodb:DeleteItem"]
    resources = [var.tabla_arn]
    condition {
      test     = "ForAllValues:StringEquals"
      variable = "dynamodb:LeadingKeys"
      values   = ["relay#endpoint"]
    }
  }
}

resource "aws_iam_role_policy" "tarea" {
  name   = "${var.prefijo}-relay-permisos"
  role   = aws_iam_role.tarea.id
  policy = data.aws_iam_policy_document.tarea.json
}

# ─── Tarea ───────────────────────────────────────────────────────────────────
resource "aws_cloudwatch_log_group" "relay" {
  name              = "/ecs/${var.prefijo}-relay"
  retention_in_days = var.dias_retencion_logs
}

resource "aws_ecs_cluster" "relay" {
  name = "${var.prefijo}-relay"
}

resource "aws_ecs_task_definition" "relay" {
  family                   = "${var.prefijo}-relay"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 256 # lo mínimo de Fargate: reenviar paquetes casi no usa CPU
  memory                   = 512
  execution_role_arn       = aws_iam_role.arranque.arn
  task_role_arn            = aws_iam_role.tarea.arn

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "X86_64"
  }

  container_definitions = jsonencode([{
    name      = "relay"
    image     = "${aws_ecr_repository.relay.repository_url}:${var.tag_imagen}"
    essential = true
    command   = ["-listen", ":${var.puerto}", "-idle-exit", "${var.minutos_sin_uso}m"]
    portMappings = [{
      containerPort = var.puerto
      protocol      = "udp"
    }]
    environment = [
      { name = "RDA_TABLA", value = var.tabla },
      { name = "RDA_RELAY_SECRET", value = random_password.secreto.result },
    ]
    logConfiguration = {
      logDriver = "awslogs"
      options = {
        "awslogs-group"         = aws_cloudwatch_log_group.relay.name
        "awslogs-region"        = data.aws_region.actual.region
        "awslogs-stream-prefix" = "relay"
      }
    }
  }])
}

# ─── Permiso para que la Lambda lance la tarea (y nada más de ECS) ───────────
data "aws_iam_policy_document" "lanzar" {
  statement {
    sid       = "LanzarRelay"
    actions   = ["ecs:RunTask"]
    resources = [aws_ecs_task_definition.relay.arn_without_revision, "${aws_ecs_task_definition.relay.arn_without_revision}:*"]
    condition {
      test     = "ArnEquals"
      variable = "ecs:cluster"
      values   = [aws_ecs_cluster.relay.arn]
    }
  }
  # Para que la tarea herede las etiquetas de su definición (PropagateTags): así su gasto
  # entra en la alerta de presupuesto.
  statement {
    sid       = "EtiquetarAlLanzar"
    actions   = ["ecs:TagResource"]
    resources = ["arn:aws:ecs:*:*:task/${aws_ecs_cluster.relay.name}/*"]
    condition {
      test     = "StringEquals"
      variable = "ecs:CreateAction"
      values   = ["RunTask"]
    }
  }
  statement {
    sid       = "PasarRoles"
    actions   = ["iam:PassRole"]
    resources = [aws_iam_role.arranque.arn, aws_iam_role.tarea.arn]
    condition {
      test     = "StringEquals"
      variable = "iam:PassedToService"
      values   = ["ecs-tasks.amazonaws.com"]
    }
  }
}

resource "aws_iam_role_policy" "lanzar" {
  name   = "${var.prefijo}-lanzar-relay"
  role   = var.rol_lambda_nombre
  policy = data.aws_iam_policy_document.lanzar.json
}

# ─── Lo que la Lambda necesita saber ─────────────────────────────────────────
output "entorno_lambda" {
  description = "Variables de entorno para la Lambda de señalización"
  sensitive   = true
  value = {
    RDA_RELAY_CLUSTER = aws_ecs_cluster.relay.name
    RDA_RELAY_TASK    = aws_ecs_task_definition.relay.family
    RDA_RELAY_SUBNETS = join(",", data.aws_subnets.publicas.ids)
    RDA_RELAY_SG      = aws_security_group.relay.id
    RDA_RELAY_SECRET  = random_password.secreto.result
  }
}

output "ecr_url" { value = aws_ecr_repository.relay.repository_url }
output "cluster" { value = aws_ecs_cluster.relay.name }
output "log_group" { value = aws_cloudwatch_log_group.relay.name }
