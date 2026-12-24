output "server_ip" {
  description = "Point the domain's A record here."
  value       = aws_eip.server.public_ip
}

output "instance_id" {
  value = aws_instance.server.id
}

output "region" {
  value = var.region
}

output "deploy_role_arn" {
  value = aws_iam_role.deploy.arn
}

output "backup_bucket" {
  value = aws_s3_bucket.backups.bucket
}

output "github_subject" {
  description = "The only token the deploy role accepts."
  value       = local.github_subject
}
