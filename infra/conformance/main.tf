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

variable "enable_storage" {
  type    = bool
  default = false
}

variable "enable_control" {
  type    = bool
  default = false
}

variable "enable_ingress" {
  type    = bool
  default = false
}

variable "enable_instances" {
  type    = bool
  default = false
}

variable "instance_ami" {
  type    = string
  default = ""
  validation {
    condition     = var.instance_ami == "" || can(regex("^ami-[a-f0-9]{17}$", var.instance_ami))
    error_message = "Expected a pinned image ID."
  }
}

variable "instance_az" {
  type    = string
  default = ""
  validation {
    condition     = var.instance_az == "" || can(regex("^us-west-1[a-z]$", var.instance_az))
    error_message = "Expected a standard availability zone in us-west-1."
  }
}

variable "enable_lambda" {
  type    = bool
  default = false
}

variable "ses_configuration_set" {
  type    = string
  default = ""
  validation {
    condition     = var.ses_configuration_set == "" || can(regex("^[A-Za-z0-9_-]{1,64}$", var.ses_configuration_set))
    error_message = "Use the exact default SES configuration set name without wildcards."
  }
}

variable "ses_source" {
  type    = string
  default = ""
  validation {
    condition     = var.ses_source == "" || can(regex("^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+[.][A-Za-z]{2,}$", var.ses_source))
    error_message = "Use one mailbox on a verified identity without wildcards."
  }
}

locals {
  region = "us-west-1"
  name   = "blood-aws-it-${var.namespace}????????????????????"
  tags = {
    Project   = "blood-aws"
    Purpose   = "conformance"
    Namespace = var.namespace
  }
  enabled = toset([for group, enabled in {
    storage   = var.enable_storage
    control   = var.enable_control
    ses       = var.ses_source != ""
    lambda    = var.enable_lambda
    ingress   = var.enable_ingress
    instances = var.enable_instances
  } : group if enabled])
  statements = {
    storage   = local.storage_statements
    control   = local.control_statements
    ses       = local.ses_statements
    lambda    = local.lambda_statements
    ingress   = local.ingress_statements
    instances = local.instance_statements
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

# Ensure a mismatched SSO login blocks planning even for fixture resources.
output "deployment" {
  precondition {
    condition     = !var.enable_instances || (var.instance_ami != "" && var.instance_az != "")
    error_message = "Pin the image and availability zone before enabling instance probes."
  }
  precondition {
    condition = (data.aws_caller_identity.current.user_id == var.source_user_id &&
      startswith(var.source_user_id, "${data.aws_iam_role.source.unique_id}:") &&
    startswith(data.aws_iam_role.source.path, "/aws-reserved/sso.amazonaws.com/"))
    error_message = "Expected the pinned Warp Tech SSO identity."
  }
  value = {
    region     = local.region
    account_id = var.account_id
    namespace  = var.namespace
    roles      = { for key, role in aws_iam_role.runner : key => role.arn }
    fixtures   = merge(local.control_fixtures, local.lambda_fixtures, local.network_fixtures, local.instance_fixtures)
  }
  sensitive = true
}

resource "aws_iam_policy" "runner" {
  for_each = local.enabled
  name     = "BloodAws-${var.namespace}-${each.key}"
  tags     = local.tags
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = concat([
      {
        Sid       = "OnlyTestRegion"
        Effect    = "Deny"
        Action    = "*"
        Resource  = "*"
        Condition = { StringNotEquals = { "aws:RequestedRegion" = local.region } }
      },
      {
        Sid      = "CheckIdentity"
        Effect   = "Allow"
        Action   = "sts:GetCallerIdentity"
        Resource = "*"
      }
    ], local.statements[each.key])
  })
}

resource "aws_iam_role" "runner" {
  for_each             = local.enabled
  name                 = aws_iam_policy.runner[each.key].name
  permissions_boundary = aws_iam_policy.runner[each.key].arn
  tags                 = local.tags
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { AWS = data.aws_iam_role.source.arn }
      Condition = {
        StringEquals = {
          "aws:userid"          = var.source_user_id
          "sts:RoleSessionName" = "blood-aws-${each.key}"
        }
      }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "runner" {
  for_each   = local.enabled
  role       = aws_iam_role.runner[each.key].name
  policy_arn = aws_iam_policy.runner[each.key].arn
}
