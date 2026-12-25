# Only the probe VPC's local route is present. Neither the runner nor its
# instance needs an Internet gateway, NAT, peering, endpoints or public DNS.
locals {
  network_count = var.enable_ingress || var.enable_instances ? 1 : 0
  network_tags  = merge(local.tags, { BloodAwsTest = "true" })
}

resource "aws_vpc" "probe" {
  count                = local.network_count
  cidr_block           = "10.254.254.0/28"
  enable_dns_support   = false
  enable_dns_hostnames = false
  tags                 = local.network_tags
}

# Adopting a default group removes its rules. Bind it exclusively to the
# VPC created above, including when the account has a default VPC.
resource "aws_default_security_group" "probe" {
  count   = local.network_count
  vpc_id  = aws_vpc.probe[0].id
  ingress = []
  egress  = []
  tags    = local.network_tags
}

resource "aws_subnet" "probe" {
  count                           = var.enable_instances ? 1 : 0
  vpc_id                          = aws_vpc.probe[0].id
  cidr_block                      = aws_vpc.probe[0].cidr_block
  availability_zone               = var.instance_az
  map_public_ip_on_launch         = false
  assign_ipv6_address_on_creation = false
  tags                            = local.network_tags
  depends_on                      = [aws_default_security_group.probe]
}

locals {
  test_vpc_id    = one(aws_vpc.probe[*].id)
  test_subnet_id = one(aws_subnet.probe[*].id)
  test_sg_id     = one(aws_default_security_group.probe[*].id)
  network_fixtures = local.network_count == 1 ? {
    VPC_ID = local.test_vpc_id
  } : {}

  ingress_vpc_arn   = one(aws_vpc.probe[*].arn)
  ingress_group_arn = "arn:aws:ec2:${local.region}:${var.account_id}:security-group/*"
  ingress_reads     = ["ec2:DescribeVpcs", "ec2:DescribeNetworkInterfaces", "ec2:DescribeSecurityGroups"]
  ingress_changes = [
    "ec2:AuthorizeSecurityGroupIngress", "ec2:UpdateSecurityGroupRuleDescriptionsIngress",
    "ec2:RevokeSecurityGroupIngress", "ec2:DeleteSecurityGroup",
  ]
  ingress_tag = "${var.namespace}????????????????????"
  ingress_request = {
    StringLike                  = { "aws:RequestTag/BloodAwsRun" = local.ingress_tag }
    "ForAllValues:StringEquals" = { "aws:TagKeys" = ["BloodAwsRun"] }
  }

  ingress_statements = [
    {
      Sid       = "OnlyIngressProbeActions"
      Effect    = "Deny"
      NotAction = concat(["sts:GetCallerIdentity", "ec2:CreateSecurityGroup", "ec2:CreateTags"], local.ingress_reads, local.ingress_changes)
      Resource  = "*"
    },
    {
      Sid      = "InspectVpcAndGroupAttachments"
      Effect   = "Allow"
      Action   = local.ingress_reads
      Resource = "*"
    },
    # CreateSecurityGroup authorizes the VPC and the prospective group
    # separately. RequestTag applies to the new group and ResourceTag to the VPC.
    {
      Sid      = "OnlyFixtureVpc"
      Effect   = "Allow"
      Action   = "ec2:CreateSecurityGroup"
      Resource = local.ingress_vpc_arn
      Condition = {
        StringEquals = {
          "aws:ResourceTag/Namespace"    = var.namespace
          "aws:ResourceTag/BloodAwsTest" = "true"
        }
      }
    },
    {
      Sid       = "CreateRunGroup"
      Effect    = "Allow"
      Action    = "ec2:CreateSecurityGroup"
      Resource  = local.ingress_group_arn
      Condition = local.ingress_request
    },
    {
      Sid      = "TagGroupAtCreationOnly"
      Effect   = "Allow"
      Action   = "ec2:CreateTags"
      Resource = local.ingress_group_arn
      Condition = merge(local.ingress_request, {
        StringEquals = { "ec2:CreateAction" = "CreateSecurityGroup" }
      })
    },
    {
      Sid      = "ManageTaggedGroupInFixtureVpc"
      Effect   = "Allow"
      Action   = local.ingress_changes
      Resource = local.ingress_group_arn
      Condition = {
        ArnEquals  = { "ec2:Vpc" = local.ingress_vpc_arn }
        StringLike = { "aws:ResourceTag/BloodAwsRun" = local.ingress_tag }
      }
    },
  ]
}
