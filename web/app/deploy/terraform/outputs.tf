output "site_url" {
  value = "https://${var.domain_name}"
}

output "site_bucket" {
  value = aws_s3_bucket.site.id
}

output "distribution_id" {
  value = aws_cloudfront_distribution.site.id
}

output "funcion_cuentas" {
  value = aws_lambda_function.cuentas.function_name
}

output "llave_kms" {
  description = "Llave que firma los certificados de los equipos"
  value       = aws_kms_alias.cuentas.name
}
