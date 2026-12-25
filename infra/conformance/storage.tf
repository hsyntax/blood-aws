# One fresh bucket and table per run. Both object keys and DynamoDB
# partition keys retain the namespace, including the copy destination.
locals {
  storage_key    = "${var.namespace}????????????????????"
  storage_bucket = "arn:aws:s3:::${local.name}"
  storage_object = "${local.storage_bucket}/${local.storage_key}"
  storage_table  = "arn:aws:dynamodb:${local.region}:${var.account_id}:table/${local.name}"

  storage_create_bucket = ["s3:CreateBucket", "s3:TagResource"]
  storage_bucket_use = [
    "s3:GetBucketTagging", "s3:ListBucket", "s3:DeleteBucket",
    "s3:ListBucketVersions", "s3:ListBucketMultipartUploads",
  ]
  storage_object_use = [
    "s3:PutObject", "s3:GetObject", "s3:DeleteObject",
    "s3:ListMultipartUploadParts", "s3:AbortMultipartUpload",
  ]
  storage_create_table = ["dynamodb:CreateTable", "dynamodb:TagResource"]
  storage_table_use = [
    "dynamodb:DescribeTable", "dynamodb:ListTagsOfResource", "dynamodb:DeleteTable",
    # Scan does not support LeadingKeys. Limit it to disposable tables.
    "dynamodb:Scan",
  ]
  # TransactGetItems and TransactWriteItems use the underlying GetItem
  # and DeleteItem permissions. The probe has no standalone ConditionCheck.
  storage_item_use = [
    "dynamodb:PutItem", "dynamodb:GetItem", "dynamodb:DeleteItem", "dynamodb:UpdateItem",
    "dynamodb:BatchGetItem", "dynamodb:BatchWriteItem", "dynamodb:Query",
  ]

  storage_run_tag = {
    StringLike                  = { "aws:RequestTag/BloodAwsRun" = "????????????????????????????????" }
    "ForAllValues:StringEquals" = { "aws:TagKeys" = ["BloodAwsRun"] }
  }
  storage_owner = { StringEquals = { "s3:ResourceAccount" = var.account_id } }

  storage_statements = [
    {
      Sid    = "OnlyStorageProbeActions"
      Effect = "Deny"
      NotAction = concat(
        local.storage_create_bucket, local.storage_bucket_use, local.storage_object_use,
        local.storage_create_table, local.storage_table_use, local.storage_item_use,
        ["sts:GetCallerIdentity"],
      )
      Resource = "*"
    },
    {
      Sid         = "OnlyTestStorage"
      Effect      = "Deny"
      Action      = ["s3:*", "dynamodb:*"]
      NotResource = [local.storage_bucket, local.storage_object, local.storage_table]
    },
    {
      Sid       = "OnlyRegionalBuckets"
      Effect    = "Deny"
      Action    = "s3:CreateBucket"
      Resource  = "*"
      Condition = { StringNotEquals = { "s3:LocationConstraint" = local.region } }
    },
    {
      Sid       = "TaggedBucket"
      Effect    = "Allow"
      Action    = local.storage_create_bucket
      Resource  = local.storage_bucket
      Condition = local.storage_run_tag
    },
    {
      Sid       = "OwnedBucket"
      Effect    = "Allow"
      Action    = local.storage_bucket_use
      Resource  = local.storage_bucket
      Condition = local.storage_owner
    },
    {
      Sid       = "ProbeObject"
      Effect    = "Allow"
      Action    = local.storage_object_use
      Resource  = local.storage_object
      Condition = local.storage_owner
    },
    {
      Sid       = "TaggedTable"
      Effect    = "Allow"
      Action    = local.storage_create_table
      Resource  = local.storage_table
      Condition = local.storage_run_tag
    },
    {
      Sid      = "ProbeTable"
      Effect   = "Allow"
      Action   = local.storage_table_use
      Resource = local.storage_table
    },
    {
      Sid      = "ProbeItem"
      Effect   = "Allow"
      Action   = local.storage_item_use
      Resource = local.storage_table
      Condition = {
        "ForAllValues:StringLike" = { "dynamodb:LeadingKeys" = [local.storage_key] }
        Null                      = { "dynamodb:LeadingKeys" = "false" }
      }
    },
  ]
}
