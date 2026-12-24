data "aws_ec2_instance_type" "server" {
  instance_type = var.instance_type
}

# Canonical publishes the id of the newest Ubuntu 24.04 image here.
data "aws_ssm_parameter" "ubuntu" {
  name = "/aws/service/canonical/ubuntu/server/24.04/stable/current/${contains(data.aws_ec2_instance_type.server.supported_architectures, "arm64") ? "arm64" : "amd64"}/hvm/ebs-gp3/ami-id"
}

# Only the website's ports. There is no SSH: a shell comes through Systems Manager.
resource "aws_security_group" "server" {
  name        = "seatkz"
  description = "SeatKZ: HTTP and HTTPS in, anything out"
}

resource "aws_vpc_security_group_ingress_rule" "web" {
  for_each = { http = 80, https = 443 }

  security_group_id = aws_security_group.server.id
  description       = each.key
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "tcp"
  from_port         = each.value
  to_port           = each.value
}

resource "aws_vpc_security_group_egress_rule" "all" {
  security_group_id = aws_security_group.server.id
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "-1"
}

resource "aws_iam_role" "server" {
  name = "seatkz-server"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "ec2.amazonaws.com" }
    }]
  })
}

# What the Systems Manager agent needs, so that commands and shells work.
resource "aws_iam_role_policy_attachment" "ssm" {
  role       = aws_iam_role.server.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

resource "aws_iam_role_policy" "server" {
  name = "seatkz-server"
  role = aws_iam_role.server.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid      = "ReadSettingsAndSecrets"
        Effect   = "Allow"
        Action   = "ssm:GetParametersByPath"
        Resource = [local.parameter_arn, "${local.parameter_arn}/*"]
      },
      {
        # Reading a SecureString needs this. The key is AWS's own, whose number is
        # not known before the first secret is stored, so it is limited by use:
        # only through Parameter Store in this region.
        Sid       = "DecryptSecrets"
        Effect    = "Allow"
        Action    = "kms:Decrypt"
        Resource  = "arn:aws:kms:${var.region}:${data.aws_caller_identity.current.account_id}:key/*"
        Condition = { StringEquals = { "kms:ViaService" = "ssm.${var.region}.amazonaws.com" } }
      },
      {
        # No s3:DeleteObject: a broken or broken-into server cannot remove backups.
        Sid      = "WriteAndReadBackups"
        Effect   = "Allow"
        Action   = ["s3:PutObject", "s3:GetObject"]
        Resource = "${aws_s3_bucket.backups.arn}/*"
      },
      {
        Sid      = "ListBackups"
        Effect   = "Allow"
        Action   = "s3:ListBucket"
        Resource = aws_s3_bucket.backups.arn
      },
      {
        Sid       = "ReportBackups"
        Effect    = "Allow"
        Action    = "cloudwatch:PutMetricData"
        Resource  = "*"
        Condition = { StringEquals = { "cloudwatch:namespace" = "SeatKZ" } }
      },
    ]
  })
}

resource "aws_iam_instance_profile" "server" {
  name = "seatkz-server"
  role = aws_iam_role.server.name
}

resource "aws_instance" "server" {
  ami                    = data.aws_ssm_parameter.ubuntu.insecure_value
  instance_type          = var.instance_type
  vpc_security_group_ids = [aws_security_group.server.id]
  iam_instance_profile   = aws_iam_instance_profile.server.name

  user_data = join("\n", [
    "#!/bin/bash",
    "region='${var.region}'",
    file("${path.module}/cloud-init.sh"),
  ])

  # The database is on this server's disk. Terminating it needs this turned off
  # first, and even then the disk stays behind.
  disable_api_termination = true

  root_block_device {
    volume_type           = "gp3"
    volume_size           = var.disk_gb
    encrypted             = true
    delete_on_termination = false
    tags                  = { Name = "seatkz", Project = "seatkz" }
  }

  # A token can be fetched only from the server itself: one network hop. A
  # container is a second hop, so it cannot use the server's role.
  metadata_options {
    http_endpoint               = "enabled"
    http_tokens                 = "required"
    http_put_response_hop_limit = 1
  }

  tags = { Name = "seatkz" }

  lifecycle {
    # A newer Ubuntu image or a changed startup script must never replace the
    # server, which would start an empty one. Ubuntu updates itself in place.
    ignore_changes = [ami, user_data]
  }

  # Its first start needs the way out to the internet.
  depends_on = [aws_vpc_security_group_egress_rule.all]
}

# A fixed address, so the DNS record stays right across stops and starts.
resource "aws_eip" "server" {
  domain   = "vpc"
  instance = aws_instance.server.id
  tags     = { Name = "seatkz" }
}
