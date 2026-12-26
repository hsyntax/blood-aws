package main

import (
	"context"
	"encoding/hex"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	et "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kt "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	st "github.com/aws/aws-sdk-go-v2/service/ses/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	pt "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

// Drive the official serializers and decoders through the same recording peer.
// All identifiers, secret strings, MAC bytes and email contents are synthetic.
func controlPlaneCases(ctx context.Context, instances *ec2.Client, mock *mockHTTPClient, creds aws.CredentialsProvider, signer fixedTimeSigner, record func(string, string, string, map[string]any)) error {
	reply := func(body string) { mock.resp = makeMockResp(200, nil, []byte(body)) }
	group := aws.String("sg-123")
	proto, port, cidr := aws.String("tcp"), aws.Int32(22), aws.String("192.0.2.1/32")
	rules := []et.IpPermission{{IpProtocol: proto, FromPort: port, ToPort: port, IpRanges: []et.IpRange{{CidrIp: cidr, Description: aws.String("boiler-123")}}}}
	reply(`<DescribeSecurityGroupsResponse><securityGroupInfo><item><groupId>sg-123</groupId><ipPermissions><item><ipProtocol>tcp</ipProtocol><fromPort>22</fromPort><toPort>22</toPort><ipRanges><item><cidrIp>192.0.2.1/32</cidrIp><description>boiler-123</description></item></ipRanges><ipv6Ranges><item><cidrIpv6>2001:db8::/64</cidrIpv6></item></ipv6Ranges><groups><item><groupId>sg-456</groupId></item></groups><prefixListIds><item><prefixListId>pl-1</prefixListId></item></prefixListIds></item></ipPermissions></item></securityGroupInfo></DescribeSecurityGroupsResponse>`)
	groups, err := instances.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{GroupIds: []string{*group}})
	if err != nil {
		return err
	}
	if len(groups.SecurityGroups) != 1 || len(groups.SecurityGroups[0].IpPermissions) != 1 {
		return fmt.Errorf("expected one ingress rule")
	}
	g := groups.SecurityGroups[0]
	p := g.IpPermissions[0]
	if len(p.IpRanges) != 1 || len(p.Ipv6Ranges) != 1 || len(p.UserIdGroupPairs) != 1 || len(p.PrefixListIds) != 1 {
		return fmt.Errorf("missing ingress source")
	}
	record("ec2", "DescribeSecurityGroups", "groups", map[string]any{"group": aws.ToString(g.GroupId), "cidr": aws.ToString(p.IpRanges[0].CidrIp), "description": aws.ToString(p.IpRanges[0].Description), "ipv6": aws.ToString(p.Ipv6Ranges[0].CidrIpv6), "pair": aws.ToString(p.UserIdGroupPairs[0].GroupId), "prefix": aws.ToString(p.PrefixListIds[0].PrefixListId)})
	ok := func(op string) { reply("<" + op + "Response><return>true</return></" + op + "Response>") }
	ok("AuthorizeSecurityGroupIngress")
	if _, err = instances.AuthorizeSecurityGroupIngress(ctx, &ec2.AuthorizeSecurityGroupIngressInput{GroupId: group, IpPermissions: rules}); err != nil {
		return err
	}
	record("ec2", "AuthorizeSecurityGroupIngress", "authorize", map[string]any{})
	ok("UpdateSecurityGroupRuleDescriptionsIngress")
	if _, err = instances.UpdateSecurityGroupRuleDescriptionsIngress(ctx, &ec2.UpdateSecurityGroupRuleDescriptionsIngressInput{GroupId: group, IpPermissions: rules}); err != nil {
		return err
	}
	record("ec2", "UpdateSecurityGroupRuleDescriptionsIngress", "renew", map[string]any{})
	ok("RevokeSecurityGroupIngress")
	if _, err = instances.RevokeSecurityGroupIngress(ctx, &ec2.RevokeSecurityGroupIngressInput{GroupId: group, IpProtocol: proto, FromPort: port, ToPort: port, CidrIp: cidr}); err != nil {
		return err
	}
	record("ec2", "RevokeSecurityGroupIngress", "revoke", map[string]any{})

	const region = "us-east-2"
	vault := secretsmanager.New(secretsmanager.Options{Region: region, Credentials: creds, HTTPClient: mock, HTTPSignerV4: signer, RetryMaxAttempts: 1, DisableClockSkewCorrection: true})
	const version = "12345678-1234-4321-8321-123456789012"
	const arn = "arn:aws:secretsmanager:us-east-2:123456789012:secret:boiler-abcdef"
	name := aws.String("boiler")
	reply(`{"ARN":"` + arn + `","Name":"boiler","VersionId":"` + version + `"}`)
	created, err := vault.CreateSecret(ctx, &secretsmanager.CreateSecretInput{Name: name, SecretString: aws.String("fake\nvalue"), ClientRequestToken: aws.String(version)})
	if err != nil {
		return err
	}
	record("secretsmanager", "CreateSecret", "create", map[string]any{"arn": aws.ToString(created.ARN), "name": aws.ToString(created.Name), "version": aws.ToString(created.VersionId)})
	reply(`{"ARN":"` + arn + `","SecretString":"fake\nvalue","VersionId":"` + version + `"}`)
	read, err := vault.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: name})
	if err != nil {
		return err
	}
	record("secretsmanager", "GetSecretValue", "read", map[string]any{"arn": aws.ToString(read.ARN), "value": aws.ToString(read.SecretString), "version": aws.ToString(read.VersionId)})
	const next = version + "-next"
	reply(`{"ARN":"` + arn + `","Name":"boiler","VersionId":"` + next + `","VersionStages":["AWSCURRENT","blue"]}`)
	put, err := vault.PutSecretValue(ctx, &secretsmanager.PutSecretValueInput{SecretId: name, ClientRequestToken: aws.String(next), SecretString: aws.String("next\nvalue"), VersionStages: []string{"AWSCURRENT", "blue"}})
	if err != nil {
		return err
	}
	record("secretsmanager", "PutSecretValue", "put-version", map[string]any{"arn": aws.ToString(put.ARN), "name": aws.ToString(put.Name), "version": aws.ToString(put.VersionId), "stage": put.VersionStages[1]})
	reply(`{"ARN":"` + arn + `","Name":"boiler","Description":"synthetic","RotationEnabled":false,"DeletedDate":1700000000.125,"VersionIdsToStages":{"` + version + `":["AWSPREVIOUS"],"` + next + `":["AWSCURRENT","blue"]}}`)
	info, err := vault.DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: name})
	if err != nil {
		return err
	}
	record("secretsmanager", "DescribeSecret", "describe", map[string]any{"arn": aws.ToString(info.ARN), "name": aws.ToString(info.Name), "description": aws.ToString(info.Description), "deleted": fmt.Sprint(info.DeletedDate.UnixNano()), "previous": info.VersionIdsToStages[version][0], "stage": info.VersionIdsToStages[next][1]})
	reply(`{"ARN":"` + arn + `","Name":"boiler","VersionId":"` + next + `","VersionStages":["AWSCURRENT","blue"],"SecretString":"next\nvalue","CreatedDate":1700000000.125}`)
	pinned, err := vault.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: name, VersionId: aws.String(next), VersionStage: aws.String("blue")})
	if err != nil {
		return err
	}
	record("secretsmanager", "GetSecretValue", "read-version", map[string]any{"arn": aws.ToString(pinned.ARN), "name": aws.ToString(pinned.Name), "version": aws.ToString(pinned.VersionId), "value": aws.ToString(pinned.SecretString), "stage": pinned.VersionStages[1], "created": fmt.Sprint(pinned.CreatedDate.UnixNano())})
	reply(`{}`)
	if _, err = vault.DeleteSecret(ctx, &secretsmanager.DeleteSecretInput{SecretId: name, ForceDeleteWithoutRecovery: aws.Bool(true)}); err != nil {
		return err
	}
	record("secretsmanager", "DeleteSecret", "delete", map[string]any{})

	params := ssm.New(ssm.Options{Region: region, Credentials: creds, HTTPClient: mock, HTTPSignerV4: signer, RetryMaxAttempts: 1, DisableClockSkewCorrection: true})
	path := aws.String("/demo/config")
	reply(`{"Version":7,"Tier":"Standard"}`)
	storedParameter, err := params.PutParameter(ctx, &ssm.PutParameterInput{Name: path, Value: aws.String("fake\nvalue"), Type: pt.ParameterTypeSecureString, KeyId: aws.String("alias/demo"), Overwrite: aws.Bool(true)})
	if err != nil {
		return err
	}
	record("ssm", "PutParameter", "put_parameter", map[string]any{"version": fmt.Sprint(storedParameter.Version), "tier": string(storedParameter.Tier)})
	const parameter = `{"Name":"/demo/config","Type":"SecureString","Value":"fake\nvalue","Version":7,"Selector":":7"}`
	reply(`{"Parameter":` + parameter + `}`)
	single, err := params.GetParameter(ctx, &ssm.GetParameterInput{Name: aws.String(*path + ":7"), WithDecryption: aws.Bool(true)})
	if err != nil {
		return err
	}
	param := single.Parameter
	record("ssm", "GetParameter", "get_parameter", map[string]any{"name": aws.ToString(param.Name), "value": aws.ToString(param.Value), "type": string(param.Type), "version": fmt.Sprint(param.Version), "selector": aws.ToString(param.Selector)})
	reply(`{"Parameters":[{"Name":"/demo/plain","Type":"StringList","Value":"a,b","Version":4}],"InvalidParameters":["/demo/missing"]}`)
	batch, err := params.GetParameters(ctx, &ssm.GetParametersInput{Names: []string{"/demo/missing", "/demo/plain"}, WithDecryption: aws.Bool(false)})
	if err != nil {
		return err
	}
	if len(batch.Parameters) != 1 || len(batch.InvalidParameters) != 1 {
		return fmt.Errorf("expected partial SSM batch")
	}
	record("ssm", "GetParameters", "get_parameters", map[string]any{"value": aws.ToString(batch.Parameters[0].Value), "invalid": batch.InvalidParameters[0]})

	keys := kms.New(kms.Options{Region: region, Credentials: creds, HTTPClient: mock, HTTPSignerV4: signer, RetryMaxAttempts: 1, DisableClockSkewCorrection: true})
	reply(`{"KeyId":"arn:aws:kms:us-east-2:123456789012:key/` + version + `","MacAlgorithm":"HMAC_SHA_256","Mac":"AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="}`)
	mac, err := keys.GenerateMac(ctx, &kms.GenerateMacInput{KeyId: aws.String("alias/otp"), Message: []byte{0, 255, 1}, MacAlgorithm: kt.MacAlgorithmSpecHmacSha256})
	if err != nil {
		return err
	}
	record("kms", "GenerateMac", "mac", map[string]any{"key": aws.ToString(mac.KeyId), "algorithm": string(mac.MacAlgorithm), "hex": hex.EncodeToString(mac.Mac)})
	mail := ses.New(ses.Options{Region: region, Credentials: creds, HTTPClient: mock, HTTPSignerV4: signer, RetryMaxAttempts: 1, DisableClockSkewCorrection: true})
	reply(`<SendEmailResponse xmlns="http://ses.amazonaws.com/doc/2010-12-01/"><SendEmailResult><MessageId>mid</MessageId></SendEmailResult></SendEmailResponse>`)
	sent, err := mail.SendEmail(ctx, &ses.SendEmailInput{Source: aws.String("from@example.com"), Destination: &st.Destination{ToAddresses: []string{"to+test@example.com", "other@example.com"}}, Message: &st.Message{Subject: &st.Content{Data: aws.String("Verify & sign in")}, Body: &st.Body{Text: &st.Content{Data: aws.String("Your code: 123 + 456"), Charset: aws.String("UTF-8")}}}})
	if err != nil {
		return err
	}
	record("ses", "SendEmail", "send", map[string]any{"id": aws.ToString(sent.MessageId)})
	return nil
}
