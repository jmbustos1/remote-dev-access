output "site_url" {
  value = "https://${var.domain_name}"
}

output "site_bucket" {
  value = aws_s3_bucket.site.id
}

output "distribution_id" {
  value = aws_cloudfront_distribution.site.id
}

output "cloudfront_domain" {
  value = aws_cloudfront_distribution.site.domain_name
}

output "waitlist_url" {
  description = "Endpoint de la lista de espera: va en NEXT_PUBLIC_WAITLIST_URL al compilar"
  value       = aws_lambda_function_url.waitlist.function_url
}

output "waitlist_bucket" {
  description = "Bucket privado con los inscritos (un JSON por persona)"
  value       = aws_s3_bucket.waitlist.id
}
