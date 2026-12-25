# The SDK supplies one network interface with the fixture subnet and group.
# Pin request count and the numeric template version in the launcher. IAM
# can constrain the launch template ARN, but cannot enforce either of those.
resource "aws_launch_template" "probe" {
  count         = var.enable_instances ? 1 : 0
  name          = "blood-aws-it-${var.namespace}-launch"
  image_id      = var.instance_ami
  instance_type = "t3.nano"
  tags          = local.tags

  instance_initiated_shutdown_behavior = "terminate"
  credit_specification {
    cpu_credits = "standard"
  }
  metadata_options {
    http_endpoint = "disabled"
    http_tokens   = "required"
  }
  block_device_mappings {
    device_name = "/dev/xvda"
    ebs {
      volume_type           = "gp3"
      volume_size           = 8
      iops                  = 3000
      throughput            = 125
      encrypted             = true
      delete_on_termination = true
    }
  }
  tag_specifications {
    resource_type = "instance"
    tags          = local.launch_tags
  }
  tag_specifications {
    resource_type = "volume"
    tags          = local.launch_tags
  }
}

locals {
  instance_fixtures = var.enable_instances ? {
    TEMPLATE_ID      = aws_launch_template.probe[0].id
    TEMPLATE_VERSION = tostring(aws_launch_template.probe[0].latest_version)
    SUBNET_ID        = local.test_subnet_id
    AMI_ID           = var.instance_ami
    GROUP_ID         = local.test_sg_id
  } : {}
  launch_tags         = { BloodAwsTest = "true", Namespace = var.namespace }
  launch_request      = { for key, value in local.launch_tags : "aws:RequestTag/${key}" => value }
  launch_template_arn = one(aws_launch_template.probe[*].arn)
  launch_prefix       = "arn:aws:ec2:${local.region}:${var.account_id}"
  launch_subnet_arn   = var.enable_instances ? "${local.launch_prefix}:subnet/${local.test_subnet_id}" : null
  launch_group_arn    = var.enable_instances ? "${local.launch_prefix}:security-group/${local.test_sg_id}" : null
  launch_instance_arn = "${local.launch_prefix}:instance/*"
  launch_volume_arn   = "${local.launch_prefix}:volume/*"

  instance_reads = [
    "ec2:DescribeInstances", "ec2:DescribeSubnets", "ec2:DescribeLaunchTemplateVersions",
    "ec2:DescribeNetworkInterfaces", "ec2:DescribeVolumes", "ec2:DescribeSecurityGroups",
    "ec2:DescribeVpcs", "ec2:DescribeRouteTables",
  ]
  ebs_actions = ["kms:CreateGrant", "kms:DescribeKey", "kms:GenerateDataKeyWithoutPlaintext", "kms:Decrypt"]
  ebs_service = "ec2.${local.region}.amazonaws.com"

  instance_statements = [
    {
      Sid       = "OnlyLifecycleActions"
      Effect    = "Deny"
      NotAction = concat(local.instance_reads, local.ebs_actions, ["sts:GetCallerIdentity", "ec2:RunInstances", "ec2:CreateTags", "ec2:TerminateInstances"])
      Resource  = "*"
    },
    {
      Sid      = "CheckLifecycle"
      Effect   = "Allow"
      Action   = local.instance_reads
      Resource = "*"
    },
    {
      Sid    = "PinnedLaunchInputs"
      Effect = "Allow"
      Action = "ec2:RunInstances"
      Resource = [
        local.launch_template_arn, local.launch_subnet_arn, local.launch_group_arn,
        "arn:aws:ec2:${local.region}::image/${var.instance_ami}",
      ]
    },
    {
      Sid      = "OnlyFixtureSubnet"
      Effect   = "Allow"
      Action   = "ec2:RunInstances"
      Resource = "${local.launch_prefix}:network-interface/*"
      Condition = {
        ArnEquals = { "ec2:Subnet" = local.launch_subnet_arn }
        Bool      = { "ec2:AssociatePublicIpAddress" = "false" }
      }
    },
    {
      Sid      = "OnlyFixtureInstance"
      Effect   = "Allow"
      Action   = "ec2:RunInstances"
      Resource = local.launch_instance_arn
      Condition = {
        ArnEquals = { "ec2:LaunchTemplate" = local.launch_template_arn }
        StringEquals = merge(local.launch_request, {
          "ec2:InstanceType"         = "t3.nano"
          "ec2:InstanceMarketType"   = "on-demand"
          "ec2:MetadataHttpEndpoint" = "disabled"
          "ec2:Tenancy"              = "default"
        })
      }
    },
    {
      Sid      = "OnlyFixtureDisk"
      Effect   = "Allow"
      Action   = "ec2:RunInstances"
      Resource = local.launch_volume_arn
      Condition = {
        StringEquals  = merge(local.launch_request, { "ec2:VolumeType" = "gp3" })
        NumericEquals = { "ec2:VolumeSize" = 8, "ec2:VolumeIops" = 3000, "ec2:VolumeThroughput" = 125 }
        Bool          = { "ec2:Encrypted" = "true" }
      }
    },
    {
      Sid      = "TagOnlyAtLaunch"
      Effect   = "Allow"
      Action   = "ec2:CreateTags"
      Resource = [local.launch_instance_arn, local.launch_volume_arn]
      Condition = {
        StringEquals                = merge(local.launch_request, { "ec2:CreateAction" = "RunInstances" })
        "ForAllValues:StringEquals" = { "aws:TagKeys" = keys(local.launch_tags) }
      }
    },
    {
      Sid      = "TerminateOnlyFixture"
      Effect   = "Allow"
      Action   = "ec2:TerminateInstances"
      Resource = local.launch_instance_arn
      Condition = {
        StringEquals = {
          "ec2:ResourceTag/BloodAwsTest" = "true"
          "ec2:ResourceTag/Namespace"    = var.namespace
          "ec2:InstanceType"             = "t3.nano"
          "ec2:AvailabilityZone"         = var.instance_az
        }
      }
    },
    # EBS encrypts the root volume through EC2. The role cannot call KMS
    # directly or create grants that aren't for an AWS resource.
    {
      Sid       = "NoDirectKms"
      Effect    = "Deny"
      Action    = local.ebs_actions
      Resource  = "*"
      Condition = { StringNotEquals = { "kms:ViaService" = local.ebs_service } }
    },
    {
      Sid      = "OnlyManagedEbsKey"
      Effect   = "Allow"
      Action   = local.ebs_actions
      Resource = "arn:aws:kms:${local.region}:${var.account_id}:key/*"
      Condition = {
        StringEquals               = { "kms:ViaService" = local.ebs_service }
        "ForAnyValue:StringEquals" = { "kms:ResourceAliases" = "alias/aws/ebs" }
      }
    },
    {
      Sid       = "NoUserGrants"
      Effect    = "Deny"
      Action    = "kms:CreateGrant"
      Resource  = "*"
      Condition = { BoolIfExists = { "kms:GrantIsForAWSResource" = "false" } }
    },
  ]
}
