# Settings that are not secret. The server reads them at each deployment, so a
# change here needs "terraform apply" and then a deployment, not a new server.
#
# The secrets live next to them under /seatkz/secret/. Terraform does not create
# or read those, so they are never in its state: see infra/put-secrets.sh.
resource "aws_ssm_parameter" "config" {
  for_each = {
    DOMAIN                = var.domain
    TELEGRAM_BOT_USERNAME = var.telegram_bot_username
    BACKUP_BUCKET         = aws_s3_bucket.backups.bucket
    IMAGE_REGISTRY        = local.image_registry
  }

  name  = "/seatkz/config/${each.key}"
  type  = "String"
  value = each.value
}
