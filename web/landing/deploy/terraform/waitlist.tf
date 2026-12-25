# ─── Lista de espera: Lambda Function URL -> S3 ──────────────────────────────
# Mismo patrón que el formulario de aetern.dev, sin la parte de correo: la
# identidad SES del dominio aetern.dev la administra el Terraform de aetern.
# Los inscritos se leen con:  aws s3 cp --recursive s3://<waitlist_bucket>/submissions/ .

resource "aws_s3_bucket" "waitlist" {
  bucket        = "${var.project_name}-waitlist-${data.aws_caller_identity.current.account_id}"
  force_destroy = false # son datos de personas: no se borran con un destroy accidental
}

resource "aws_s3_bucket_public_access_block" "waitlist" {
  bucket                  = aws_s3_bucket.waitlist.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "waitlist" {
  bucket = aws_s3_bucket.waitlist.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

# Límite de envíos por IP: una fila por (ip, ventana), que se borra sola (TTL).
resource "aws_dynamodb_table" "waitlist_rate" {
  name         = "${var.project_name}-waitlist-ratelimit"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "pk"

  attribute {
    name = "pk"
    type = "S"
  }

  ttl {
    attribute_name = "expires_at"
    enabled        = true
  }
}

resource "aws_iam_role" "waitlist" {
  name = "${var.project_name}-waitlist-role"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Action    = "sts:AssumeRole"
      Effect    = "Allow"
      Principal = { Service = "lambda.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "waitlist_logs" {
  role       = aws_iam_role.waitlist.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

# Solo puede escribir inscritos en su bucket y contar envíos. Nada más.
resource "aws_iam_role_policy" "waitlist" {
  name = "${var.project_name}-waitlist-policy"
  role = aws_iam_role.waitlist.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = ["s3:PutObject"]
        Resource = ["${aws_s3_bucket.waitlist.arn}/*"]
      },
      {
        Effect   = "Allow"
        Action   = ["dynamodb:UpdateItem"]
        Resource = [aws_dynamodb_table.waitlist_rate.arn]
      },
    ]
  })
}

data "archive_file" "waitlist" {
  type        = "zip"
  source_file = "${path.module}/../waitlist/handler.py"
  output_path = "${path.module}/.build/waitlist.zip"
}

resource "aws_cloudwatch_log_group" "waitlist" {
  name              = "/aws/lambda/${var.project_name}-waitlist"
  retention_in_days = 30
}

resource "aws_lambda_function" "waitlist" {
  function_name    = "${var.project_name}-waitlist"
  role             = aws_iam_role.waitlist.arn
  handler          = "handler.handler"
  runtime          = "python3.12"
  filename         = data.archive_file.waitlist.output_path
  source_code_hash = data.archive_file.waitlist.output_base64sha256
  timeout          = 10
  memory_size      = 128

  # Tope de invocaciones simultáneas: acota el costo ante un abuso distribuido.
  reserved_concurrent_executions = 5

  environment {
    variables = {
      SUBMISSIONS_BUCKET = aws_s3_bucket.waitlist.id
      RATE_TABLE         = aws_dynamodb_table.waitlist_rate.name
      RATE_LIMIT         = "3"   # envíos por IP…
      RATE_WINDOW        = "600" # …cada 10 minutos
    }
  }

  depends_on = [aws_cloudwatch_log_group.waitlist]
}

# Endpoint público. Solo acepta peticiones desde el sitio.
resource "aws_lambda_function_url" "waitlist" {
  function_name      = aws_lambda_function.waitlist.function_name
  authorization_type = "NONE"

  cors {
    allow_origins = ["https://${var.domain_name}"]
    allow_methods = ["POST"]
    allow_headers = ["content-type"]
    max_age       = 3600
  }
}
