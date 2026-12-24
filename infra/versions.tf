# What SeatKZ needs on AWS: one server, its roles, a bucket for backups, an alarm
# and a budget. The state file stays on your computer (it holds no secrets).
terraform {
  required_version = ">= 1.17"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.75"
    }
  }
}

provider "aws" {
  region = var.region

  default_tags {
    tags = { Project = "seatkz" }
  }
}

data "aws_caller_identity" "current" {}

locals {
  github_owner = split("/", var.github_repository)[0]
  github_name  = split("/", var.github_repository)[1]

  # Registry paths must be lower case.
  image_registry = "ghcr.io/${lower(local.github_owner)}"

  # What GitHub writes into the token of a job running on main. Repositories made
  # after 15 July 2026 have the owner's and the repository's numbers in it.
  github_subject = (var.github_owner_id == null || var.github_repository_id == null
    ? "repo:${var.github_repository}:ref:refs/heads/main"
    : "repo:${local.github_owner}@${var.github_owner_id}/${local.github_name}@${var.github_repository_id}:ref:refs/heads/main"
  )

  parameter_arn = "arn:aws:ssm:${var.region}:${data.aws_caller_identity.current.account_id}:parameter/seatkz"
}
