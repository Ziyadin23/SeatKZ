variable "region" {
  description = "AWS region. eu-central-1 is Frankfurt."
  type        = string
  default     = "eu-central-1"
}

variable "instance_type" {
  description = "Size of the server. t4g.small has 2 GB of memory and an ARM processor."
  type        = string
  default     = "t4g.small"
}

variable "disk_gb" {
  description = "Size of the server's disk, which holds the database."
  type        = number
  default     = 20
}

variable "domain" {
  description = "The site's name, such as seatkz.example.com, without https://."
  type        = string

  validation {
    condition     = can(regex("^([a-z0-9]([a-z0-9-]*[a-z0-9])?\\.)+[a-z]{2,}$", var.domain))
    error_message = "domain must be a lower-case name such as seatkz.example.com, without https:// or a slash."
  }
}

variable "telegram_bot_username" {
  description = "The bot's @username without the @."
  type        = string

  validation {
    condition     = can(regex("^[A-Za-z0-9_]{5,32}$", var.telegram_bot_username))
    error_message = "telegram_bot_username is the part after the @, 5 to 32 letters, digits or underscores."
  }
}

variable "alert_email" {
  description = "Where the budget warning and the missing-backup alarm are sent."
  type        = string

  validation {
    condition     = can(regex("^[^@ ]+@[^@ ]+\\.[^@ ]+$", var.alert_email))
    error_message = "alert_email must be an email address."
  }
}

variable "monthly_budget_usd" {
  description = "An email goes out when the month's cost passes 80% of this, or is forecast to pass it."
  type        = number
  default     = 30
}

variable "github_repository" {
  description = "The repository that may deploy, as owner/name."
  type        = string
  default     = "Ziyadin23/SeatKZ"
}

variable "github_owner_id" {
  description = "The owner's number on GitHub (docs/DEPLOY.md shows how to get it). Leave unset only for a repository made before 15 July 2026."
  type        = number
  default     = null

  validation {
    condition     = var.github_owner_id == null ? true : var.github_owner_id > 0
    error_message = "github_owner_id is the number GitHub gives, not 0. docs/DEPLOY.md shows how to get it."
  }
}

variable "github_repository_id" {
  description = "The repository's number on GitHub. Set together with github_owner_id."
  type        = number
  default     = null

  validation {
    condition     = var.github_repository_id == null ? true : var.github_repository_id > 0
    error_message = "github_repository_id is the number GitHub gives, not 0. docs/DEPLOY.md shows how to get it."
  }
}
