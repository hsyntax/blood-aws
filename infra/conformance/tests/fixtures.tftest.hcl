# terraform test -filter=tests/fixtures.tftest.hcl
# All identity values are synthetic. Never load the deployment tfvars here.
mock_provider "aws" {
  override_during = plan
  mock_resource "aws_iam_policy" {
    defaults = { arn = "arn:aws:iam::123456789012:policy/BloodAws-0123456789ab-storage" }
  }
  mock_data "aws_caller_identity" {
    defaults = { user_id = "AROAEXAMPLE:tester" }
  }
  mock_data "aws_iam_role" {
    defaults = {
      unique_id = "AROAEXAMPLE"
      path      = "/aws-reserved/sso.amazonaws.com/"
      arn       = "arn:aws:iam::123456789012:role/aws-reserved/sso.amazonaws.com/AWSReservedSSO_AdministratorAccess_0123456789abcdef"
    }
  }
}

mock_provider "archive" {}

variables {
  account_id     = "123456789012"
  source_role    = "AWSReservedSSO_AdministratorAccess_0123456789abcdef"
  source_user_id = "AROAEXAMPLE:tester"
  namespace      = "0123456789ab"
}

run "fixtures_are_opt_in" {
  command = plan
  assert {
    condition     = length(aws_iam_role.runner) == 0
    error_message = "The default plan must not create probe roles."
  }
}

run "storage" {
  command = plan
  variables {
    enable_storage = true
  }

  assert {
    condition = (
      length(aws_iam_role.runner) == 1 &&
      aws_iam_role.runner["storage"].permissions_boundary == aws_iam_policy.runner["storage"].arn &&
      aws_iam_role_policy_attachment.runner["storage"].policy_arn == aws_iam_policy.runner["storage"].arn
    )
    error_message = "The storage role must use its own policy as grant and boundary."
  }

  assert {
    condition = alltrue([
      for statement in jsondecode(aws_iam_policy.runner["storage"].policy).Statement :
      contains([
        "arn:aws:s3:::blood-aws-it-0123456789ab????????????????????",
        "arn:aws:s3:::blood-aws-it-0123456789ab????????????????????/0123456789ab????????????????????",
        "arn:aws:dynamodb:us-west-1:123456789012:table/blood-aws-it-0123456789ab????????????????????",
      ], statement.Resource)
      if statement.Effect == "Allow" && statement.Sid != "CheckIdentity"
    ])
    error_message = "Storage grants must stay within the reserved bucket, object key and table patterns."
  }

  assert {
    condition = one([
      for statement in jsondecode(aws_iam_policy.runner["storage"].policy).Statement :
      (statement.Condition.Null["dynamodb:LeadingKeys"] == "false" &&
        statement.Condition["ForAllValues:StringLike"]["dynamodb:LeadingKeys"] == ["0123456789ab????????????????????"] &&
        toset(statement.Action) == toset([
          "dynamodb:PutItem", "dynamodb:GetItem", "dynamodb:DeleteItem", "dynamodb:UpdateItem",
          "dynamodb:BatchGetItem", "dynamodb:BatchWriteItem", "dynamodb:Query"
        ])
      ) if statement.Sid == "ProbeItem"
    ])
    error_message = "All item actions require a present, namespaced partition key for every record."
  }

  assert {
    condition = one([
      for statement in jsondecode(aws_iam_policy.runner["storage"].policy).Statement :
      (statement.Effect == "Deny" && statement.Resource == "*" &&
        toset(statement.NotAction) == toset([
          "sts:GetCallerIdentity", "s3:CreateBucket", "s3:TagResource", "s3:GetBucketTagging", "s3:ListBucket",
          "s3:DeleteBucket", "s3:ListBucketVersions", "s3:ListBucketMultipartUploads", "s3:GetObject", "s3:PutObject",
          "s3:DeleteObject", "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts", "dynamodb:CreateTable",
          "dynamodb:TagResource", "dynamodb:ListTagsOfResource", "dynamodb:DeleteTable", "dynamodb:Scan",
          "dynamodb:DescribeTable", "dynamodb:Query", "dynamodb:BatchGetItem", "dynamodb:BatchWriteItem",
          "dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:DeleteItem", "dynamodb:UpdateItem",
        ])
      ) if statement.Sid == "OnlyStorageProbeActions"
    ])
    error_message = "Only the fixed storage action list and caller identity check should escape the deny."
  }
}

run "control_without_mail" {
  command = plan
  variables {
    enable_control = true
  }
  assert {
    condition = (
      aws_kms_key.mac[0].key_usage == "GENERATE_VERIFY_MAC" &&
      aws_kms_key.mac[0].customer_master_key_spec == "HMAC_256" &&
      aws_kms_key.mac[0].deletion_window_in_days == 7 &&
      !contains(local.control_statements[0].NotAction, "ses:SendEmail") &&
      !contains(keys(local.control_fixtures), "SES_SOURCE")
    )
    error_message = "The MAC fixture must be disposable and SES must be off by default."
  }
}

run "control_simulator" {
  command = plan
  variables {
    ses_source = "fixture@example.com"
  }
  assert {
    condition = length(aws_kms_key.mac) == 0 && keys(aws_iam_role.runner) == ["ses"] && one([
      for grant in local.ses_statements :
      (grant.Condition.StringEquals["ses:FromAddress"] == var.ses_source &&
        grant.Condition["ForAllValues:StringEquals"]["ses:Recipients"] == "success@simulator.amazonses.com" &&
        grant.Condition.Null["ses:Recipients"] == "false" &&
        toset(grant.Resource) == toset([
          "arn:aws:ses:us-west-1:123456789012:identity/fixture@example.com",
          "arn:aws:ses:us-west-1:123456789012:identity/example.com",
      ]))
      if grant.Effect == "Allow"
    ])
    error_message = "SES is limited to the configured identity and the success simulator."
  }
}

run "ses_default_configuration_set" {
  command = plan
  variables {
    ses_source            = "fixture@example.com"
    ses_configuration_set = "fixture-default"
  }
  assert {
    condition = one([
      for grant in local.ses_statements :
      (grant.Action == "ses:SendEmail" &&
        grant.Condition.StringEquals["ses:FromAddress"] == var.ses_source &&
        grant.Condition["ForAllValues:StringEquals"]["ses:Recipients"] == "success@simulator.amazonses.com" &&
        toset(grant.Resource) == toset([
          "arn:aws:ses:us-west-1:123456789012:identity/fixture@example.com",
          "arn:aws:ses:us-west-1:123456789012:identity/example.com",
          "arn:aws:ses:us-west-1:123456789012:configuration-set/fixture-default",
      ]))
      if grant.Effect == "Allow"
    ])
    error_message = "Only the designated configuration set can be used for the simulator."
  }
}

run "reject_wildcard_configuration_set" {
  command = plan
  variables {
    ses_source            = "fixture@example.com"
    ses_configuration_set = "fixture-*"
  }
  expect_failures = [var.ses_configuration_set]
}

run "reject_wildcard" {
  command = plan
  variables {
    ses_source = "*@example.com"
  }
  expect_failures = [var.ses_source]
}

run "lambda" {
  command = plan
  variables {
    enable_lambda = true
  }
  assert {
    condition = (
      aws_lambda_function_url.echo[0].authorization_type == "AWS_IAM" &&
      !aws_lambda_event_source_mapping.echo[0].enabled &&
      aws_lambda_function.echo[0].reserved_concurrent_executions == 1 &&
      aws_lambda_provisioned_concurrency_config.echo[0].provisioned_concurrent_executions == 1 &&
      local.lambda_fixtures.LAMBDA_FUNCTION == "blood-aws-it-0123456789ab-echo" &&
      local.lambda_fixtures.LAMBDA_QUALIFIER == "probe"
    )
    error_message = "The echo fixture must remain private, bounded and disconnected from event traffic."
  }
}
