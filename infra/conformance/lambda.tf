# Single-purpose fixtures for the 31 standard Lambda probes. The execution
# role is separate from the role used by the test client.
locals {
  lambda_count = var.enable_lambda ? 1 : 0
  echo_name    = "blood-aws-it-${var.namespace}-echo"
  echo_alias   = "probe"
}

data "archive_file" "echo" {
  count       = local.lambda_count
  type        = "zip"
  output_path = "${path.root}/.terraform/${local.echo_name}.zip"
  source {
    filename = "handler.py"
    content  = "def echo(event, context):\n    return event\n"
  }
  source {
    filename = "python/blood_fixture.py"
    content  = "FIXTURE = True\n"
  }
}

resource "aws_sqs_queue" "echo" {
  count                   = local.lambda_count
  name                    = local.echo_name
  sqs_managed_sse_enabled = true
  tags                    = local.tags
}

resource "aws_iam_role" "echo" {
  count = local.lambda_count
  name  = local.echo_name
  tags  = local.tags
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "lambda.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy" "echo" {
  count = local.lambda_count
  name  = "ReadFixtureQueue"
  role  = aws_iam_role.echo[0].id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:GetQueueAttributes"]
      Resource = aws_sqs_queue.echo[0].arn
    }]
  })
}

resource "aws_signer_signing_profile" "echo" {
  count       = local.lambda_count
  name_prefix = "BloodAws${var.namespace}"
  platform_id = "AWSLambda-SHA384-ECDSA"
  tags        = local.tags
}

resource "aws_lambda_code_signing_config" "echo" {
  count = local.lambda_count
  allowed_publishers {
    signing_profile_version_arns = [aws_signer_signing_profile.echo[0].version_arn]
  }
  # Test the configuration reads with a local, unsigned fixture archive.
  policies {
    untrusted_artifact_on_deployment = "Warn"
  }
  tags = local.tags
}

resource "aws_lambda_function" "echo" {
  count                          = local.lambda_count
  function_name                  = local.echo_name
  role                           = aws_iam_role.echo[0].arn
  filename                       = data.archive_file.echo[0].output_path
  source_code_hash               = data.archive_file.echo[0].output_base64sha256
  handler                        = "handler.echo"
  runtime                        = "python3.13"
  memory_size                    = 128
  timeout                        = 3
  publish                        = true
  reserved_concurrent_executions = 1
  code_signing_config_arn        = aws_lambda_code_signing_config.echo[0].arn
  tags                           = local.tags
  depends_on                     = [aws_iam_role_policy.echo]
}

resource "aws_lambda_alias" "echo" {
  count            = local.lambda_count
  name             = local.echo_alias
  function_name    = aws_lambda_function.echo[0].function_name
  function_version = aws_lambda_function.echo[0].version
}

resource "aws_lambda_provisioned_concurrency_config" "echo" {
  count                             = local.lambda_count
  function_name                     = aws_lambda_function.echo[0].function_name
  qualifier                         = aws_lambda_alias.echo[0].name
  provisioned_concurrent_executions = 1
}

resource "aws_lambda_function_url" "echo" {
  count              = local.lambda_count
  function_name      = aws_lambda_function.echo[0].function_name
  authorization_type = "AWS_IAM"
}

resource "aws_lambda_function_event_invoke_config" "echo" {
  count                  = local.lambda_count
  function_name          = aws_lambda_function.echo[0].function_name
  maximum_retry_attempts = 0
}

resource "aws_lambda_event_source_mapping" "echo" {
  count            = local.lambda_count
  function_name    = aws_lambda_function.echo[0].function_name
  event_source_arn = aws_sqs_queue.echo[0].arn
  enabled          = false
  tags             = local.tags
}

# Exercise policy reads without enabling a trigger. No such rule is created.
resource "aws_lambda_permission" "echo" {
  count          = local.lambda_count
  function_name  = aws_lambda_function.echo[0].function_name
  statement_id   = "OnlyFixtureRule"
  action         = "lambda:InvokeFunction"
  principal      = "events.amazonaws.com"
  source_account = var.account_id
  source_arn     = "arn:aws:events:${local.region}:${var.account_id}:rule/${local.echo_name}"
}

resource "aws_lambda_layer_version" "echo" {
  count               = local.lambda_count
  layer_name          = local.echo_name
  filename            = data.archive_file.echo[0].output_path
  source_code_hash    = data.archive_file.echo[0].output_base64sha256
  compatible_runtimes = ["python3.13"]
}

resource "aws_lambda_layer_version_permission" "echo" {
  count          = local.lambda_count
  statement_id   = "OnlyFixtureAccount"
  action         = "lambda:GetLayerVersion"
  principal      = var.account_id
  layer_name     = aws_lambda_layer_version.echo[0].layer_name
  version_number = aws_lambda_layer_version.echo[0].version
}

locals {
  lambda_fixtures = var.enable_lambda ? {
    LAMBDA_FUNCTION          = local.echo_name
    LAMBDA_ALIAS             = local.echo_alias
    LAMBDA_QUALIFIER         = local.echo_alias
    LAMBDA_RESOURCE_ARN      = aws_lambda_function.echo[0].arn
    LAMBDA_SIGNING_ARN       = aws_lambda_code_signing_config.echo[0].arn
    LAMBDA_MAPPING_UUID      = aws_lambda_event_source_mapping.echo[0].uuid
    LAMBDA_LAYER             = aws_lambda_layer_version.echo[0].layer_name
    LAMBDA_VERSION           = tostring(aws_lambda_layer_version.echo[0].version)
    LAMBDA_LAYER_VERSION_ARN = aws_lambda_layer_version.echo[0].arn
  } : {}

  # Only account and regional inventory APIs lack resource-level permissions.
  lambda_inventory_actions = [
    "lambda:GetAccountSettings", "lambda:ListCapacityProviders", "lambda:ListCodeSigningConfigs",
    "lambda:ListEventSourceMappings", "lambda:ListLayers",
  ]
  echo_arn       = one(aws_lambda_function.echo[*].arn)
  echo_alias_arn = one(aws_lambda_alias.echo[*].arn)
  lambda_grants = [
    {
      Sid      = "RegionalLambdaInventory"
      Action   = local.lambda_inventory_actions
      Resource = ["*"]
    },
    {
      Sid = "ReadEchoConfiguration"
      Action = [
        "lambda:GetFunction", "lambda:GetFunctionConfiguration",
        "lambda:GetAlias", "lambda:GetFunctionCodeSigningConfig", "lambda:GetFunctionConcurrency",
        "lambda:GetFunctionEventInvokeConfig", "lambda:GetFunctionRecursionConfig", "lambda:GetFunctionUrlConfig",
        "lambda:GetPolicy", "lambda:GetResourcePolicy", "lambda:GetRuntimeManagementConfig", "lambda:ListAliases",
        "lambda:ListFunctionEventInvokeConfigs", "lambda:ListFunctionUrlConfigs", "lambda:ListProvisionedConcurrencyConfigs",
        "lambda:ListTags", "lambda:ListVersionsByFunction",
      ]
      Resource = [local.echo_arn, local.echo_alias_arn]
    },
    {
      Sid      = "ReadEchoProvisionedConcurrency"
      Action   = ["lambda:GetProvisionedConcurrencyConfig"]
      Resource = [local.echo_alias_arn]
    },
    {
      # Lambda evaluates explicit denies against the resolved version as
      # well as the caller's target, even for an unqualified DryRun.
      Sid    = "InvokeEcho"
      Action = ["lambda:InvokeFunction"]
      Resource = var.enable_lambda ? [
        local.echo_arn, local.echo_alias_arn, "${local.echo_arn}:$LATEST", aws_lambda_function.echo[0].qualified_arn
      ] : []
    },
    {
      Sid      = "ReadEchoLayer"
      Action   = ["lambda:ListLayerVersions"]
      Resource = [one(aws_lambda_layer_version.echo[*].layer_arn)]
    },
    {
      Sid      = "ReadEchoLayerVersion"
      Action   = ["lambda:GetLayerVersion", "lambda:GetLayerVersionPolicy"]
      Resource = [one(aws_lambda_layer_version.echo[*].arn)]
    },
    {
      Sid      = "ReadEchoMapping"
      Action   = ["lambda:GetEventSourceMapping"]
      Resource = [one(aws_lambda_event_source_mapping.echo[*].arn)]
    },
    {
      Sid      = "ReadEchoSigningConfig"
      Action   = ["lambda:GetCodeSigningConfig", "lambda:ListFunctionsByCodeSigningConfig"]
      Resource = [one(aws_lambda_code_signing_config.echo[*].arn)]
    },
  ]
  lambda_statements = concat([
    {
      Sid       = "OnlyLambdaProbeActions"
      Effect    = "Deny"
      NotAction = concat(["sts:GetCallerIdentity"], flatten(local.lambda_grants[*].Action))
      Resource  = "*"
    },
    {
      Sid         = "OnlyFixtureResources"
      Effect      = "Deny"
      Action      = flatten(slice(local.lambda_grants, 1, length(local.lambda_grants))[*].Action)
      NotResource = distinct(flatten(slice(local.lambda_grants, 1, length(local.lambda_grants))[*].Resource))
    }
  ], [for grant in local.lambda_grants : merge(grant, { Effect = "Allow" })])
}
