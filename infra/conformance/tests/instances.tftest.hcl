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
  mock_resource "aws_launch_template" {
    defaults = {
      id             = "lt-0123456789abcdef0"
      latest_version = 3
      arn            = "arn:aws:ec2:us-west-1:123456789012:launch-template/lt-0123456789abcdef0"
    }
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

run "instances_are_opt_in" {
  command = plan
  assert {
    condition     = length(aws_launch_template.probe) == 0 && length(local.instance_fixtures) == 0
    error_message = "A disabled probe must create no template or fixtures."
  }
}

run "require_pinned_launch" {
  command = plan
  variables {
    enable_instances = true
  }
  expect_failures = [output.deployment]
}

run "bounded_instances" {
  command = plan
  variables {
    enable_instances = true
    instance_az      = "us-west-1a"
    instance_ami     = "ami-0123456789abcdef0"
  }

  assert {
    condition = (
      local.instance_fixtures.TEMPLATE_ID == "lt-0123456789abcdef0" &&
      local.instance_fixtures.TEMPLATE_VERSION == "3" &&
      local.instance_fixtures.AMI_ID == var.instance_ami &&
      local.instance_fixtures.GROUP_ID == "sg-0123456789abcdef0" &&
      local.instance_fixtures.SUBNET_ID == "subnet-0123456789abcdef0" &&
      aws_launch_template.probe[0].instance_type == "t3.nano" &&
      aws_launch_template.probe[0].image_id == var.instance_ami &&
      aws_launch_template.probe[0].metadata_options[0].http_endpoint == "disabled" &&
      aws_launch_template.probe[0].credit_specification[0].cpu_credits == "standard" &&
      length(aws_launch_template.probe[0].iam_instance_profile) == 0 &&
      length(aws_launch_template.probe[0].network_interfaces) == 0 &&
      aws_launch_template.probe[0].user_data == null
    )
    error_message = "The probe must pin the template and network, disable IMDS and omit profiles and user data."
  }

  assert {
    condition = (
      one(aws_launch_template.probe[0].block_device_mappings).device_name == "/dev/xvda" &&
      one(aws_launch_template.probe[0].block_device_mappings).ebs[0].volume_type == "gp3" &&
      one(aws_launch_template.probe[0].block_device_mappings).ebs[0].volume_size == 8 &&
      tobool(one(aws_launch_template.probe[0].block_device_mappings).ebs[0].encrypted) &&
      tobool(one(aws_launch_template.probe[0].block_device_mappings).ebs[0].delete_on_termination) &&
      toset(aws_launch_template.probe[0].tag_specifications[*].resource_type) == toset(["instance", "volume"]) &&
      alltrue([for spec in aws_launch_template.probe[0].tag_specifications :
      spec.tags.BloodAwsTest == "true" && spec.tags.Namespace == var.namespace])
    )
    error_message = "Require one encrypted disposable root disk and namespace tags on the volume and instance."
  }

  assert {
    condition = one([
      for grant in local.instance_statements :
      toset(grant.Resource) == toset([
        "arn:aws:ec2:us-west-1:123456789012:launch-template/lt-0123456789abcdef0",
        "arn:aws:ec2:us-west-1:123456789012:subnet/subnet-0123456789abcdef0",
        "arn:aws:ec2:us-west-1:123456789012:security-group/sg-0123456789abcdef0",
        "arn:aws:ec2:us-west-1::image/ami-0123456789abcdef0",
      ]) if grant.Sid == "PinnedLaunchInputs"
      ]) && one([
      for grant in local.instance_statements :
      (grant.Condition.ArnEquals["ec2:Subnet"] == "arn:aws:ec2:us-west-1:123456789012:subnet/subnet-0123456789abcdef0" &&
      grant.Condition.Bool["ec2:AssociatePublicIpAddress"] == "false")
      if grant.Sid == "OnlyFixtureSubnet"
    ])
    error_message = "RunInstances must restrict the image, launch template, private ENI, subnet and group."
  }

  assert {
    condition = one([
      for grant in local.instance_statements :
      (grant.Condition.ArnEquals["ec2:LaunchTemplate"] == aws_launch_template.probe[0].arn &&
        grant.Condition.StringEquals["ec2:InstanceType"] == "t3.nano" &&
        grant.Condition.StringEquals["ec2:MetadataHttpEndpoint"] == "disabled" &&
      grant.Condition.StringEquals["aws:RequestTag/Namespace"] == var.namespace)
      if grant.Sid == "OnlyFixtureInstance"
      ]) && one([
      for grant in local.instance_statements :
      (grant.Action == "ec2:TerminateInstances" && grant.Resource == "arn:aws:ec2:us-west-1:123456789012:instance/*" &&
        grant.Condition.StringEquals["ec2:ResourceTag/BloodAwsTest"] == "true" &&
        grant.Condition.StringEquals["ec2:ResourceTag/Namespace"] == var.namespace &&
      grant.Condition.StringEquals["ec2:AvailabilityZone"] == var.instance_az)
      if grant.Sid == "TerminateOnlyFixture"
      ]) && one([
      for grant in local.instance_statements :
      grant.Condition.StringEquals["ec2:CreateAction"] == "RunInstances"
      if grant.Sid == "TagOnlyAtLaunch"
    ])
    error_message = "The runner may only launch and terminate tagged test instances, without retagging existing instances."
  }

  assert {
    condition = one([
      for grant in local.instance_statements :
      (grant.Condition.Bool["ec2:Encrypted"] == "true" &&
        grant.Condition.NumericEquals["ec2:VolumeSize"] == 8 &&
        grant.Condition.NumericEquals["ec2:VolumeIops"] == 3000 &&
      grant.Condition.NumericEquals["ec2:VolumeThroughput"] == 125)
      if grant.Sid == "OnlyFixtureDisk"
      ]) && one([
      for grant in local.instance_statements :
      (grant.Effect == "Deny" && grant.Condition.StringNotEquals["kms:ViaService"] == "ec2.us-west-1.amazonaws.com")
      if grant.Sid == "NoDirectKms"
      ]) && one([
      for grant in local.instance_statements :
      (grant.Condition.StringEquals["kms:ViaService"] == "ec2.us-west-1.amazonaws.com" &&
      grant.Condition["ForAnyValue:StringEquals"]["kms:ResourceAliases"] == "alias/aws/ebs")
      if grant.Sid == "OnlyManagedEbsKey"
      ]) && one([
      for grant in local.instance_statements :
      (grant.Effect == "Deny" && grant.Condition.BoolIfExists["kms:GrantIsForAWSResource"] == "false")
      if grant.Sid == "NoUserGrants"
    ])
    error_message = "Enforce disk limits in IAM and confine KMS permissions to AWS-managed EBS encryption."
  }
}
