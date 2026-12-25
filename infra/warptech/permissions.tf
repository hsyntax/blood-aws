locals {
  # Keep only the actions used by tests/live.py and tests/integration.py.
  smoke        = ["lambda:ListFunctions", "ec2:DescribeInstances"]
  bucket_setup = ["s3:CreateBucket", "s3:TagResource"]
  bucket_use   = ["s3:GetBucketTagging", "s3:ListBucket", "s3:DeleteBucket"]
  object_use   = ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"]
  table_setup  = ["dynamodb:CreateTable", "dynamodb:TagResource"]
  table_use    = ["dynamodb:DescribeTable", "dynamodb:ListTagsOfResource", "dynamodb:DeleteTable", "dynamodb:Scan"]
  item_use     = ["dynamodb:PutItem", "dynamodb:GetItem", "dynamodb:DeleteItem"]

  run_tag = {
    StringLike                  = { "aws:RequestTag/BloodAwsRun" = "????????????????????????????????" }
    "ForAllValues:StringEquals" = { "aws:TagKeys" = ["BloodAwsRun"] }
  }
  own_bucket = { StringEquals = { "s3:ResourceAccount" = var.account_id } }
}

# Use the same allowlist as the grant and its ceiling. Explicit denies also
# cover actions that might otherwise be granted by a resource policy.
resource "aws_iam_policy" "probes" {
  name        = "${local.role_name}Permissions"
  description = "Restricted live and disposable SDK probes in ${local.region}"
  tags        = local.tags

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid       = "OnlyProbeActions"
        Effect    = "Deny"
        NotAction = concat(local.smoke, local.bucket_setup, local.bucket_use, local.object_use, local.table_setup, local.table_use, local.item_use, ["sts:GetCallerIdentity"])
        Resource  = "*"
      },
      {
        Sid       = "OnlyTestRegion"
        Effect    = "Deny"
        Action    = "*"
        Resource  = "*"
        Condition = { StringNotEquals = { "aws:RequestedRegion" = local.region } }
      },
      {
        Sid       = "OnlyRegionalBuckets"
        Effect    = "Deny"
        Action    = "s3:CreateBucket"
        Resource  = "*"
        Condition = { StringNotEquals = { "s3:LocationConstraint" = local.region } }
      },
      {
        Sid         = "OnlyTestStorage"
        Effect      = "Deny"
        Action      = ["s3:*", "dynamodb:*"]
        NotResource = [local.bucket, "${local.bucket}/*", local.table]
      },
      {
        Sid      = "RegionalInventory"
        Effect   = "Allow"
        Action   = concat(local.smoke, ["sts:GetCallerIdentity"])
        Resource = "*"
      },
      {
        Sid       = "TaggedBucket"
        Effect    = "Allow"
        Action    = local.bucket_setup
        Resource  = local.bucket
        Condition = local.run_tag
      },
      {
        Sid       = "OwnedBucket"
        Effect    = "Allow"
        Action    = local.bucket_use
        Resource  = local.bucket
        Condition = local.own_bucket
      },
      {
        Sid       = "ProbeObject"
        Effect    = "Allow"
        Action    = local.object_use
        Resource  = "${local.bucket}/${var.namespace}????????????????????"
        Condition = local.own_bucket
      },
      {
        Sid       = "TaggedTable"
        Effect    = "Allow"
        Action    = local.table_setup
        Resource  = local.table
        Condition = local.run_tag
      },
      {
        Sid      = "ProbeTable"
        Effect   = "Allow"
        Action   = local.table_use
        Resource = local.table
      },
      {
        Sid      = "ProbeItem"
        Effect   = "Allow"
        Action   = local.item_use
        Resource = local.table
        Condition = {
          "ForAllValues:StringLike" = { "dynamodb:LeadingKeys" = ["${var.namespace}????????????????????"] }
          Null                      = { "dynamodb:LeadingKeys" = "false" }
        }
      }
    ]
  })
}
