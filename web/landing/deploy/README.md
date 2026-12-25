# Despliegue de la landing

Mismo molde que mi-portafolio y aetern.dev: S3 privado + CloudFront + certificado + un registro
en la zona `aetern.dev`. La lista de espera es una Lambda con URL pública que guarda cada
inscripción como un JSON en un bucket privado (sin la IP).

```bash
cd terraform
cp backend.hcl.example backend.hcl        # y pon el nombre real del bucket de estado
terraform init -backend-config=backend.hcl
terraform apply                           # una vez, o cuando cambie la infraestructura
cd .. && ./deploy.sh                      # compila y sube el sitio (cada vez que cambie)
```

Leer los inscritos:
```bash
aws s3 cp --recursive "s3://$(terraform -chdir=terraform output -raw waitlist_bucket)/submissions/" ./inscritos/
```

Borrar todo: vaciar el bucket de la lista de espera a mano (está protegido a propósito) y `terraform destroy`.
