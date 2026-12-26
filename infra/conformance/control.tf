# Only the MAC probe uses this key. Secrets Manager uses aws/secretsmanager.
# Terraform destroy schedules deletion after the shortest KMS waiting period.
resource "aws_kms_key" "mac" {
  count                    = var.enable_control ? 1 : 0
  description              = "Blood AWS conformance test MACs"
  key_usage                = "GENERATE_VERIFY_MAC"
  customer_master_key_spec = "HMAC_256"
  deletion_window_in_days  = 7
  tags                     = local.tags
}

locals {
  control_mac_arn = one(aws_kms_key.mac[*].arn)
  # AWS appends a hyphen and six random characters to the secret name.
  control_secret_arn = "arn:aws:secretsmanager:${local.region}:${var.account_id}:secret:${local.name}-??????"
  control_secrets    = ["secretsmanager:CreateSecret", "secretsmanager:GetSecretValue", "secretsmanager:PutSecretValue", "secretsmanager:DescribeSecret", "secretsmanager:DeleteSecret"]
  control_mac        = ["kms:GenerateMac", "kms:VerifyMac"]
  control_data_key   = ["kms:GenerateDataKey", "kms:Decrypt"]
  ses_domain         = try(split("@", var.ses_source)[1], "")
  control_recipient  = "success@simulator.amazonses.com"

  control_fixtures = merge(
    var.enable_control ? { KMS_KEY_ARN = local.control_mac_arn } : {},
    var.ses_source != "" ? { SES_SOURCE = var.ses_source } : {},
  )

  control_statements = [
    {
      Sid    = "OnlyControlProbeActions"
      Effect = "Deny"
      NotAction = concat(
        ["sts:GetCallerIdentity"], local.control_secrets, local.control_mac, local.control_data_key,
      )
      Resource = "*"
    },
    {
      Sid         = "OnlyTestSecrets"
      Effect      = "Deny"
      Action      = "secretsmanager:*"
      NotResource = local.control_secret_arn
    },
    {
      Sid      = "CreateTestSecret"
      Effect   = "Allow"
      Action   = "secretsmanager:CreateSecret"
      Resource = local.control_secret_arn
      Condition = {
        StringLike = { "secretsmanager:Name" = local.name }
        Null       = { "secretsmanager:KmsKeyId" = "true" }
      }
    },
    {
      Sid      = "ReadUpdateAndRemoveTestSecret"
      Effect   = "Allow"
      Action   = ["secretsmanager:GetSecretValue", "secretsmanager:PutSecretValue", "secretsmanager:DescribeSecret", "secretsmanager:DeleteSecret"]
      Resource = local.control_secret_arn
    },
    # The explicit action ceiling above applies to forwarded requests as well.
    # Never grant the role direct data-key or decryption access.
    {
      Sid       = "DenyDirectDataKeyUse"
      Effect    = "Deny"
      Action    = local.control_data_key
      Resource  = "*"
      Condition = { StringNotEquals = { "kms:ViaService" = "secretsmanager.${local.region}.amazonaws.com" } }
    },
    {
      Sid      = "TestSecretEncryption"
      Effect   = "Allow"
      Action   = local.control_data_key
      Resource = "arn:aws:kms:${local.region}:${var.account_id}:key/*"
      Condition = {
        StringEquals               = { "kms:ViaService" = "secretsmanager.${local.region}.amazonaws.com" }
        "ForAnyValue:StringEquals" = { "kms:ResourceAliases" = "alias/aws/secretsmanager" }
        StringLike                 = { "kms:EncryptionContext:SecretARN" = local.control_secret_arn }
      }
    },
    {
      Sid         = "OnlyTestMacKey"
      Effect      = "Deny"
      Action      = local.control_mac
      NotResource = local.control_mac_arn
    },
    {
      Sid      = "TestMacKey"
      Effect   = "Allow"
      Action   = local.control_mac
      Resource = local.control_mac_arn
    },
  ]

  # A separate role lets us test an existing domain or individual email
  # identity without reprovisioning KMS. Pin the mailbox in either case.
  ses_statements = [
    {
      Sid       = "OnlySimulatorActions"
      Effect    = "Deny"
      NotAction = ["sts:GetCallerIdentity", "ses:SendEmail"]
      Resource  = "*"
    },
    {
      Sid       = "DenyOtherSenders"
      Effect    = "Deny"
      Action    = "ses:SendEmail"
      Resource  = "*"
      Condition = { StringNotEquals = { "ses:FromAddress" = var.ses_source } }
    },
    {
      Sid       = "DenyOtherRecipients"
      Effect    = "Deny"
      Action    = "ses:SendEmail"
      Resource  = "*"
      Condition = { "ForAnyValue:StringNotEquals" = { "ses:Recipients" = local.control_recipient } }
    },
    {
      Sid    = "SimulatorOnly"
      Effect = "Allow"
      Action = "ses:SendEmail"
      # SES also authorizes the default configuration set attached to the sender.
      Resource = concat([
        "arn:aws:ses:${local.region}:${var.account_id}:identity/${var.ses_source}",
        "arn:aws:ses:${local.region}:${var.account_id}:identity/${local.ses_domain}",
        ], var.ses_configuration_set == "" ? [] : [
        "arn:aws:ses:${local.region}:${var.account_id}:configuration-set/${var.ses_configuration_set}"
      ])
      Condition = {
        StringEquals                = { "ses:FromAddress" = var.ses_source }
        "ForAllValues:StringEquals" = { "ses:Recipients" = local.control_recipient }
        Null                        = { "ses:Recipients" = "false" }
      }
    },
  ]
}
