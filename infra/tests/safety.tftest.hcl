# Checks what would be expensive to get wrong, without an AWS account:
#   terraform init -backend=false && terraform test
# The AWS provider is a mock, so nothing is created and no login is needed.

mock_provider "aws" {
  mock_data "aws_caller_identity" {
    defaults = { account_id = "123456789012" }
  }
  mock_data "aws_ec2_instance_type" {
    defaults = { supported_architectures = ["arm64"] }
  }
  mock_data "aws_ssm_parameter" {
    defaults = { insecure_value = "ami-11111111111111111" }
  }
  mock_resource "aws_instance" {
    defaults = { arn = "arn:aws:ec2:eu-central-1:123456789012:instance/i-00000000000000000" }
  }
  mock_resource "aws_ssm_document" {
    defaults = { arn = "arn:aws:ssm:eu-central-1:123456789012:document/seatkz-deploy" }
  }
  mock_resource "aws_iam_openid_connect_provider" {
    defaults = { arn = "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com" }
  }
  mock_resource "aws_s3_bucket" {
    defaults = { arn = "arn:aws:s3:::seatkz-backups-test", bucket = "seatkz-backups-test" }
  }
  mock_resource "aws_sns_topic" {
    defaults = { arn = "arn:aws:sns:eu-central-1:123456789012:seatkz-alerts" }
  }
}

variables {
  domain                = "seatkz.example.com"
  telegram_bot_username = "example_bot"
  alert_email           = "someone@example.com"
  github_repository     = "Example-Owner/SeatKZ"
  github_owner_id       = 111
  github_repository_id  = 222
}

run "a_new_server" {
  command = apply

  assert {
    condition     = output.github_subject == "repo:Example-Owner@111/SeatKZ@222:ref:refs/heads/main"
    error_message = "The deploy role must accept only this repository's main branch."
  }
  assert {
    condition     = aws_instance.server.disable_api_termination && !aws_instance.server.root_block_device[0].delete_on_termination
    error_message = "The server holds the database: it must be protected and its disk must be kept."
  }
  assert {
    condition     = aws_instance.server.metadata_options[0].http_put_response_hop_limit == 1 && aws_instance.server.metadata_options[0].http_tokens == "required"
    error_message = "Containers must not be able to use the server's role."
  }
  assert {
    condition     = strcontains(aws_ssm_document.deploy.content, "image='ghcr.io/example-owner/seatkz-server'")
    error_message = "The image name must be lower case."
  }
  assert {
    condition     = strcontains(aws_ssm_document.deploy.content, "\"allowedPattern\":\"^[0-9a-f]{40}$\"")
    error_message = "Only a commit id may reach the deploy script."
  }
}

# Canonical publishes a new image every few weeks. The server must stay.
run "a_newer_ubuntu_image" {
  command = plan

  override_data {
    target = data.aws_ssm_parameter.ubuntu
    values = { insecure_value = "ami-22222222222222222" }
  }

  assert {
    condition     = aws_instance.server.ami == "ami-11111111111111111"
    error_message = "A newer system image would replace the server and start an empty one."
  }
}

run "a_repository_from_before_july_2026" {
  command = plan

  variables {
    github_owner_id      = null
    github_repository_id = null
  }

  assert {
    condition     = output.github_subject == "repo:Example-Owner/SeatKZ:ref:refs/heads/main"
    error_message = "Without the numbers, the older form of the subject."
  }
}

run "one_number_without_the_other_is_refused" {
  command = plan

  variables {
    github_repository_id = null
  }

  expect_failures = [aws_iam_role.deploy]
}
