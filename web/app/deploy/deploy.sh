#!/usr/bin/env bash
# Panel y API de cuentas.
#
#   ./deploy.sh infra [perfil]   crea o actualiza la infraestructura (terraform apply)
#   ./deploy.sh sitio [perfil]   compila el panel, lo sube a S3 e invalida CloudFront
#   ./deploy.sh codigo [perfil]  apunta la Lambda de cuentas a la imagen recién subida
#
# Antes: la señalización desplegada (signaling/terraform) y su imagen subida con
# `make deploy-signaling`: la API de cuentas es esa misma imagen en otro modo.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
APP="$(cd "$HERE/.." && pwd)"
ROOT="$(cd "$HERE/../../.." && pwd)"
TFDIR="$HERE/terraform"
SIG="$ROOT/signaling/terraform"
PROFILE="${2:-${AWS_PROFILE:-default}}"
export AWS_PROFILE="$PROFILE"

case "${1:-}" in
infra)
  terraform -chdir="$TFDIR" apply \
    -var "tabla=$(terraform -chdir="$SIG" output -raw tabla)" \
    -var "imagen=$(terraform -chdir="$SIG" output -raw ecr_url):latest" \
    -var "signaling_url=$(terraform -chdir="$SIG" output -raw url)"
  ;;
sitio)
  BUCKET="$(terraform -chdir="$TFDIR" output -raw site_bucket)"
  DIST="$(terraform -chdir="$TFDIR" output -raw distribution_id)"
  cd "$APP"
  pnpm install --frozen-lockfile
  pnpm build
  # Archivos con hash: cache inmutable. El resto: revalidar siempre.
  aws s3 sync out/_next/static "s3://$BUCKET/_next/static" --cache-control "public,max-age=31536000,immutable"
  aws s3 sync out/ "s3://$BUCKET/" --delete --exclude "_next/static/*" --cache-control "public,max-age=0,must-revalidate"
  aws s3 sync out/_next/static "s3://$BUCKET/_next/static" --delete --size-only --cache-control "public,max-age=31536000,immutable"
  aws cloudfront create-invalidation --distribution-id "$DIST" --paths '/*' >/dev/null
  echo "✓ Listo: $(terraform -chdir="$TFDIR" output -raw site_url)"
  ;;
codigo)
  FN="$(terraform -chdir="$TFDIR" output -raw funcion_cuentas)"
  aws lambda update-function-code --function-name "$FN" \
    --image-uri "$(terraform -chdir="$SIG" output -raw ecr_url):latest" --query 'LastUpdateStatus' --output text
  ;;
*)
  sed -n 2,9p "$0"; exit 2 ;;
esac
