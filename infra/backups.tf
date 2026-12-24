resource "aws_s3_bucket" "backups" {
  # AWS adds random characters: bucket names are shared by everyone on AWS.
  bucket_prefix = "seatkz-backups-"
  # Not force_destroy: "terraform destroy" stops here until you empty it.
}

resource "aws_s3_bucket_public_access_block" "backups" {
  bucket                  = aws_s3_bucket.backups.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_lifecycle_configuration" "backups" {
  bucket = aws_s3_bucket.backups.id

  rule {
    id     = "keep-14-days"
    status = "Enabled"
    filter {}

    expiration {
      days = 14
    }
    abort_incomplete_multipart_upload {
      days_after_initiation = 1
    }
  }
}

resource "aws_sns_topic" "alerts" {
  name = "seatkz-alerts"
}

# AWS sends an email with a link; nothing arrives until it is clicked.
resource "aws_sns_topic_subscription" "email" {
  topic_arn = aws_sns_topic.alerts.arn
  protocol  = "email"
  endpoint  = var.alert_email
}

# The server reports each successful backup. Three hours without one, for any
# reason, sends an email, and another when backups work again.
resource "aws_cloudwatch_metric_alarm" "backup_missing" {
  alarm_name          = "seatkz-backup-missing"
  alarm_description   = "No SeatKZ database backup for 3 hours. See docs/DEPLOY.md."
  namespace           = "SeatKZ"
  metric_name         = "BackupSucceeded"
  statistic           = "Sum"
  period              = 3600
  evaluation_periods  = 3
  threshold           = 1
  comparison_operator = "LessThanThreshold"
  treat_missing_data  = "breaching"
  alarm_actions       = [aws_sns_topic.alerts.arn]
  ok_actions          = [aws_sns_topic.alerts.arn]
}
