# GitHub Actions proves who it is with a signed token and gets a role for one
# hour. No AWS key is stored in GitHub.
resource "aws_iam_openid_connect_provider" "github" {
  url            = "https://token.actions.githubusercontent.com"
  client_id_list = ["sts.amazonaws.com"]
}

resource "aws_iam_role" "deploy" {
  name = "seatkz-deploy"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRoleWithWebIdentity"
      Principal = { Federated = aws_iam_openid_connect_provider.github.arn }
      Condition = {
        StringEquals = {
          "token.actions.githubusercontent.com:aud" = "sts.amazonaws.com"
          # This repository's main branch and nothing else.
          "token.actions.githubusercontent.com:sub" = local.github_subject
        }
      }
    }]
  })

  lifecycle {
    precondition {
      condition     = (var.github_owner_id == null) == (var.github_repository_id == null)
      error_message = "Set both github_owner_id and github_repository_id, or neither."
    }
  }
}

# Run one document, on one server, and read the answer. Not "run any shell
# command": the document takes nothing but a commit id.
resource "aws_iam_role_policy" "deploy" {
  name = "seatkz-deploy"
  role = aws_iam_role.deploy.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = "ssm:SendCommand"
        Resource = [aws_ssm_document.deploy.arn, aws_instance.server.arn]
      },
      {
        # This action cannot be limited to a resource.
        Effect   = "Allow"
        Action   = "ssm:GetCommandInvocation"
        Resource = "*"
      },
    ]
  })
}

resource "aws_ssm_document" "deploy" {
  name            = "seatkz-deploy"
  document_type   = "Command"
  document_format = "JSON"

  content = jsonencode({
    schemaVersion = "2.2"
    description   = "Deploy one commit of SeatKZ"
    parameters = {
      version = {
        type        = "String"
        description = "Full commit id"
        # Nothing but a commit id can get into the script below.
        allowedPattern = "^[0-9a-f]{40}$"
      }
    }
    mainSteps = [{
      action = "aws:runShellScript"
      name   = "deploy"
      inputs = {
        timeoutSeconds = "900"
        runCommand = concat(
          ["version='{{ version }}'", "image='${local.image_registry}/seatkz-server'"],
          split("\n", file("${path.module}/ssm-deploy.sh")),
        )
      }
    }]
  })
}
