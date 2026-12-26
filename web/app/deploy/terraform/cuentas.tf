# API de cuentas: la misma imagen de la Lambda de señalización, en modo "cuentas"
# (signaling/lambda/cuentas.go). Usa la tabla de la señalización, SES para los correos
# y una llave de KMS para firmar los certificados de los equipos.

# La llave de firma de las cuentas. La parte privada no sale de KMS: la Lambda solo
# puede pedirle que firme. Cuesta ~1 USD al mes.
resource "aws_kms_key" "cuentas" {
  description              = "${var.project_name}: firma los certificados SSH de los equipos"
  key_usage                = "SIGN_VERIFY"
  customer_master_key_spec = "ECC_NIST_P256"
  deletion_window_in_days  = 30
}

resource "aws_kms_alias" "cuentas" {
  name          = "alias/${var.project_name}-cuentas"
  target_key_id = aws_kms_key.cuentas.key_id
}

data "aws_dynamodb_table" "senalizacion" {
  name = var.tabla
}

data "aws_ses_domain_identity" "correo" {
  domain = var.dominio_correo
}

data "aws_iam_policy_document" "asumir" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "cuentas" {
  name               = "${var.project_name}-cuentas"
  assume_role_policy = data.aws_iam_policy_document.asumir.json
}

# De la URL de la señalización (wss://<api>.execute-api.<región>.amazonaws.com/<etapa>) sale
# la API a la que esta Lambda le pide avisar a los equipos conectados (revocaciones).
locals {
  senal = regex("^wss://(?P<api>[a-z0-9]+)\\.execute-api\\.(?P<region>[a-z0-9-]+)\\.amazonaws\\.com/(?P<etapa>[^/]+)", var.signaling_url)
}

data "aws_iam_policy_document" "cuentas" {
  statement {
    sid       = "Tabla"
    actions   = ["dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:DeleteItem", "dynamodb:Scan"]
    resources = [data.aws_dynamodb_table.senalizacion.arn]
  }
  statement {
    sid       = "AvisarAEquipos"
    actions   = ["execute-api:ManageConnections"]
    resources = ["arn:aws:execute-api:${local.senal.region}:${data.aws_caller_identity.current.account_id}:${local.senal.api}/${local.senal.etapa}/POST/@connections/*"]
  }
  statement {
    sid       = "Firmar"
    actions   = ["kms:Sign", "kms:GetPublicKey"]
    resources = [aws_kms_key.cuentas.arn]
  }
  statement {
    sid       = "Correo"
    actions   = ["ses:SendEmail"]
    resources = ["*"]
    # Solo desde la dirección del producto.
    condition {
      test     = "StringEquals"
      variable = "ses:FromAddress"
      values   = [var.correo_remitente]
    }
  }
  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.cuentas.arn}:*"]
  }
}

resource "aws_iam_role_policy" "cuentas" {
  name   = "${var.project_name}-cuentas"
  role   = aws_iam_role.cuentas.id
  policy = data.aws_iam_policy_document.cuentas.json
}

resource "aws_cloudwatch_log_group" "cuentas" {
  name              = "/aws/lambda/${var.project_name}-cuentas"
  retention_in_days = 14
}

resource "aws_lambda_function" "cuentas" {
  function_name = "${var.project_name}-cuentas"
  role          = aws_iam_role.cuentas.arn
  package_type  = "Image"
  image_uri     = var.imagen
  architectures = ["x86_64"]
  memory_size   = 256 # bcrypt es CPU: con menos memoria, iniciar sesión tarda segundos
  timeout       = 15

  environment {
    variables = {
      RDA_MODO          = "cuentas"
      RDA_TABLA         = var.tabla
      RDA_KMS_KEY       = aws_kms_key.cuentas.key_id
      RDA_BASE_URL      = "https://${var.domain_name}"
      RDA_SIGNALING_URL = var.signaling_url
      RDA_MAIL_FROM     = "NetSpider <${var.correo_remitente}>"
      RDA_ORIGIN_SECRET = random_password.origen.result
    }
  }

  depends_on = [aws_cloudwatch_log_group.cuentas, aws_iam_role_policy.cuentas]

  lifecycle {
    # La imagen la cambia `make deploy-signaling` (misma imagen que la señalización).
    ignore_changes = [image_uri]
  }
}

# Function URL: la entrada HTTP más simple y sin costo fijo. CloudFront la pone bajo
# /api/* del dominio del panel.
resource "aws_lambda_function_url" "cuentas" {
  function_name      = aws_lambda_function.cuentas.function_name
  authorization_type = "NONE"
}
