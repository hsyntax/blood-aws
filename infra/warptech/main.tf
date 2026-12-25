variable "account_id" {
  type = string
  validation {
    condition     = can(regex("^[0-9]{12}$", var.account_id))
    error_message = "Pin the Warp Tech account ID."
  }
}

variable "source_role" {
  type = string
  validation {
    condition     = can(regex("^AWSReservedSSO_AdministratorAccess_[a-f0-9]{16}$", var.source_role))
    error_message = "Expected the Warp Tech IAM Identity Center administrator role."
  }
}

variable "source_user_id" {
  type      = string
  sensitive = true
  validation {
    condition     = can(regex("^AROA[A-Z0-9]+:[A-Za-z0-9+=,.@_-]+$", var.source_user_id))
    error_message = "Expected a single IAM Identity Center role session identity."
  }
}

variable "namespace" {
  type = string
  validation {
    condition     = can(regex("^[0-9a-f]{12}$", var.namespace))
    error_message = "Expected a 12-digit random lowercase hex prefix."
  }
}

locals {
  region    = "us-west-1"
  role_name = "BloodAwsIntegrationTest"
  # The existing harness uses exactly 32 hex digits after blood-aws-it-.
  name   = "blood-aws-it-${var.namespace}????????????????????"
  bucket = "arn:aws:s3:::${local.name}"
  table  = "arn:aws:dynamodb:${local.region}:${var.account_id}:table/${local.name}"
  tags = {
    Project = "blood-aws"
    Purpose = "integration-test"
  }
}

provider "aws" {
  profile             = "warptech"
  region              = local.region
  allowed_account_ids = [var.account_id]
}

data "aws_caller_identity" "current" {}
data "aws_iam_role" "source" {
  name = var.source_role
}

resource "aws_iam_role" "test" {
  name                 = local.role_name
  description          = "Blood AWS SDK disposable integration probes"
  max_session_duration = 3600
  permissions_boundary = aws_iam_policy.probes.arn
  tags                 = local.tags

  lifecycle {
    precondition {
      condition = (data.aws_caller_identity.current.user_id == var.source_user_id &&
        startswith(var.source_user_id, "${data.aws_iam_role.source.unique_id}:") &&
      startswith(data.aws_iam_role.source.path, "/aws-reserved/sso.amazonaws.com/"))
      error_message = "The provisioning session must match the pinned Warp Tech SSO identity."
    }
  }

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { AWS = data.aws_iam_role.source.arn }
      Condition = {
        StringEquals = {
          "aws:userid"          = var.source_user_id
          "sts:RoleSessionName" = "blood-aws-test"
        }
      }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "probes" {
  role       = aws_iam_role.test.name
  policy_arn = aws_iam_policy.probes.arn
}

output "role_arn" {
  value = aws_iam_role.test.arn
}

output "region" {
  value = local.region
}

output "namespace" {
  value = var.namespace
}
