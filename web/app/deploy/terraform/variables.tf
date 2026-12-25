variable "aws_region" {
  description = "Región AWS. CloudFront y su certificado ACM viven en us-east-1"
  type        = string
  default     = "us-east-1"
}

variable "aws_profile" {
  description = "Perfil de AWS CLI a usar. No uses root"
  type        = string
  default     = "default"
}

variable "project_name" {
  description = "Prefijo para nombrar los recursos"
  type        = string
  default     = "netspider-app"
}

variable "zone_name" {
  description = "Zona existente en Route 53 donde se crea el subdominio"
  type        = string
  default     = "aetern.dev"
}

variable "domain_name" {
  description = "Dominio público del panel y de la API"
  type        = string
  default     = "app.netspider.aetern.dev"
}

# Lo siguiente sale de la señalización (deploy.sh lo lee de signaling/terraform).

variable "tabla" {
  description = "Tabla DynamoDB de la señalización (terraform output tabla)"
  type        = string
}

variable "imagen" {
  description = "Imagen de la Lambda de señalización, con etiqueta (<ecr_url>:latest)"
  type        = string
}

variable "signaling_url" {
  description = "URL wss:// de la señalización (terraform output url)"
  type        = string
}

variable "dominio_correo" {
  description = "Dominio ya verificado en SES"
  type        = string
  default     = "aetern.dev"
}

variable "correo_remitente" {
  description = "Dirección desde la que salen los correos de la cuenta"
  type        = string
  default     = "netspider@aetern.dev"
}
