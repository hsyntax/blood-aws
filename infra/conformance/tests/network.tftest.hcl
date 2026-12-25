# Plan-only. All IDs and IAM identities here are synthetic.
mock_provider "aws" {
  override_during = plan
  mock_resource "aws_iam_policy" {
    defaults = { arn = "arn:aws:iam::123456789012:policy/BloodAws-0123456789ab-ingress" }
  }
  mock_resource "aws_vpc" {
    defaults = {
      id  = "vpc-0123456789abcdef0"
      arn = "arn:aws:ec2:us-west-1:123456789012:vpc/vpc-0123456789abcdef0"
    }
  }
  mock_resource "aws_default_security_group" {
    defaults = { id = "sg-0123456789abcdef0" }
  }
  mock_resource "aws_subnet" {
    defaults = { id = "subnet-0123456789abcdef0" }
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

run "network_disabled" {
  command = plan
  assert {
    condition = (
      local.test_vpc_id == null && local.test_subnet_id == null &&
      local.test_sg_id == null && length(local.network_fixtures) == 0
    )
    error_message = "Network fixtures must be opt-in."
  }
}

run "ingress" {
  command = plan
  variables {
    enable_ingress = true
  }

  assert {
    condition = (
      keys(aws_iam_role.runner) == ["ingress"] && local.test_subnet_id == null &&
      aws_iam_role.runner["ingress"].permissions_boundary == aws_iam_policy.runner["ingress"].arn &&
      aws_iam_role_policy_attachment.runner["ingress"].policy_arn == aws_iam_policy.runner["ingress"].arn &&
      local.network_fixtures.VPC_ID == "vpc-0123456789abcdef0" &&
      aws_vpc.probe[0].tags.BloodAwsTest == "true" && aws_vpc.probe[0].tags.Namespace == var.namespace &&
      aws_default_security_group.probe[0].vpc_id == local.network_fixtures.VPC_ID &&
      length(aws_default_security_group.probe[0].ingress) == 0 &&
      length(aws_default_security_group.probe[0].egress) == 0
    )
    error_message = "Ingress needs only an isolated VPC with a deny-all default security group."
  }

  assert {
    condition = one([
      for grant in jsondecode(aws_iam_policy.runner["ingress"].policy).Statement :
      grant.Effect == "Deny" && grant.Resource == "*" && toset(grant.NotAction) == toset([
        "sts:GetCallerIdentity", "ec2:DescribeVpcs", "ec2:DescribeNetworkInterfaces", "ec2:DescribeSecurityGroups",
        "ec2:CreateSecurityGroup", "ec2:CreateTags", "ec2:DeleteSecurityGroup",
        "ec2:AuthorizeSecurityGroupIngress", "ec2:UpdateSecurityGroupRuleDescriptionsIngress",
        "ec2:RevokeSecurityGroupIngress",
      ]) if grant.Sid == "OnlyIngressProbeActions"
    ])
    error_message = "The ingress role must deny all actions outside the probe."
  }

  assert {
    condition = one([
      for grant in jsondecode(aws_iam_policy.runner["ingress"].policy).Statement :
      grant.Resource == "arn:aws:ec2:us-west-1:123456789012:vpc/vpc-0123456789abcdef0" &&
      grant.Condition.StringEquals["aws:ResourceTag/Namespace"] == var.namespace &&
      grant.Condition.StringEquals["aws:ResourceTag/BloodAwsTest"] == "true"
      if grant.Sid == "OnlyFixtureVpc"
      ]) && alltrue([
      for grant in jsondecode(aws_iam_policy.runner["ingress"].policy).Statement :
      grant.Resource == "arn:aws:ec2:us-west-1:123456789012:security-group/*" &&
      grant.Condition.StringLike["aws:RequestTag/BloodAwsRun"] == "0123456789ab????????????????????" &&
      grant.Condition["ForAllValues:StringEquals"]["aws:TagKeys"] == ["BloodAwsRun"]
      if contains(["CreateRunGroup", "TagGroupAtCreationOnly"], grant.Sid)
      ]) && one([
      for grant in jsondecode(aws_iam_policy.runner["ingress"].policy).Statement :
      grant.Condition.StringEquals["ec2:CreateAction"] == "CreateSecurityGroup"
      if try(grant.Action == "ec2:CreateTags", false)
    ])
    error_message = "Constrain creation to the fixture VPC and allow one run tag only at creation."
  }

  assert {
    condition = one([
      for grant in jsondecode(aws_iam_policy.runner["ingress"].policy).Statement :
      grant.Resource == "arn:aws:ec2:us-west-1:123456789012:security-group/*" &&
      grant.Condition.ArnEquals["ec2:Vpc"] == "arn:aws:ec2:us-west-1:123456789012:vpc/vpc-0123456789abcdef0" &&
      grant.Condition.StringLike["aws:ResourceTag/BloodAwsRun"] == "0123456789ab????????????????????" &&
      toset(grant.Action) == toset([
        "ec2:AuthorizeSecurityGroupIngress", "ec2:UpdateSecurityGroupRuleDescriptionsIngress",
        "ec2:RevokeSecurityGroupIngress", "ec2:DeleteSecurityGroup",
      ])
      if grant.Sid == "ManageTaggedGroupInFixtureVpc"
    ])
    error_message = "Group updates and deletion require the run tag and fixture VPC."
  }
}

run "private_subnet" {
  command = plan
  variables {
    enable_instances = true
    instance_az      = "us-west-1a"
    instance_ami     = "ami-0123456789abcdef0"
  }
  assert {
    condition = (
      keys(aws_iam_role.runner) == ["instances"] &&
      local.test_subnet_id == "subnet-0123456789abcdef0" && local.test_sg_id == "sg-0123456789abcdef0" &&
      aws_subnet.probe[0].vpc_id == local.test_vpc_id && aws_subnet.probe[0].availability_zone == var.instance_az &&
      aws_subnet.probe[0].tags.BloodAwsTest == "true" && aws_subnet.probe[0].tags.Namespace == var.namespace &&
      !aws_subnet.probe[0].map_public_ip_on_launch && !aws_subnet.probe[0].assign_ipv6_address_on_creation
    )
    error_message = "The instance subnet must be private, tagged, zone-pinned and independent of the ingress role."
  }
}
