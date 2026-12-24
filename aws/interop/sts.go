package main

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/aws-sdk-go-v2/service/sts/types"
)

// Both actions use the same client with synthetic source credentials. The SDK
// itself must select anonymous authentication for the web identity exchange.
func buildSTSCases() (ProtocolFixtureFile, error) {
	fixture := ProtocolFixtureFile{Generator: "aws-sdk-go-v2/service/sts"}
	const region = "us-east-2"
	const role = "arn:aws:iam::123456789012:role/example/read"
	const session = "sample+test@example.com"
	const credentialsXML = `<Credentials><AccessKeyId>TESTROLEKEY000000001</AccessKeyId><SecretAccessKey>synthetic/secret+key=</SecretAccessKey><SessionToken>temporary+/=&amp;token</SessionToken><Expiration>2023-11-14T22:43:20Z</Expiration></Credentials>`
	ctx := context.Background()
	mock := &mockHTTPClient{}
	client := sts.New(sts.Options{
		Region: region, HTTPClient: mock, RetryMaxAttempts: 1, DisableClockSkewCorrection: true,
		Credentials:  credentials.NewStaticCredentialsProvider(testAccessKey, testSecretKey, testSessionToken),
		HTTPSignerV4: fixedTimeSigner{inner: v4.NewSigner(), now: time.Unix(defaultUnixTime, 0).UTC()},
	})
	for _, tc := range []struct {
		name, action, code string
		status             int
	}{
		{"role", "AssumeRole", "", 200},
		{"role_error", "AssumeRole", "AccessDenied", 403},
		{"web", "AssumeRoleWithWebIdentity", "", 200},
		{"web_error", "AssumeRoleWithWebIdentity", "InvalidIdentityToken", 400},
	} {
		response := fmt.Sprintf(`<%[1]sResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><%[1]sResult>%[2]s</%[1]sResult><ResponseMetadata><RequestId>test</RequestId></ResponseMetadata></%[1]sResponse>`, tc.action, credentialsXML)
		if tc.code != "" {
			response = fmt.Sprintf(`<ErrorResponse><Error><Type>Sender</Type><Code>%s</Code><Message>denied</Message></Error><RequestId>test</RequestId></ErrorResponse>`, tc.code)
		}
		mock.resp = makeMockResp(tc.status, nil, []byte(response))
		mock.captured = nil
		var issued *types.Credentials
		var err error
		web := tc.action == "AssumeRoleWithWebIdentity"
		if web {
			var out *sts.AssumeRoleWithWebIdentityOutput
			out, err = client.AssumeRoleWithWebIdentity(ctx, &sts.AssumeRoleWithWebIdentityInput{
				RoleArn: aws.String(role), RoleSessionName: aws.String(session), DurationSeconds: aws.Int32(1800),
				WebIdentityToken: aws.String("synthetic+/=token&claim"), ProviderId: aws.String("www.amazon.com"),
			})
			if out != nil {
				issued = out.Credentials
			}
		} else {
			var out *sts.AssumeRoleOutput
			out, err = client.AssumeRole(ctx, &sts.AssumeRoleInput{
				RoleArn: aws.String(role), RoleSessionName: aws.String(session), DurationSeconds: aws.Int32(1800),
				ExternalId: aws.String("test+id/=42"),
			})
			if out != nil {
				issued = out.Credentials
			}
		}
		if mock.captured == nil || (mock.captured.Authorization == "") != web {
			return fixture, fmt.Errorf("%s: expected HTTP request with anonymous=%t, got %v", tc.name, web, err)
		}
		if web {
			// The anonymous operation bypasses fixedTimeSigner. Normalize the random
			// invocation ID only, leaving the actual authentication headers intact.
			for i, h := range mock.captured.Headers {
				if h.Name == "amz-sdk-invocation-id" {
					mock.captured.Headers[i].Value = fixedInvocation
				}
			}
		}
		decoded := map[string]any{}
		if tc.code != "" {
			fields := extractAPIError(err)
			if fields["code"] != tc.code || fields["status"] != tc.status {
				return fixture, fmt.Errorf("%s: expected %s, got %v", tc.name, tc.code, err)
			}
			decoded["code"] = fields["code"]
		} else {
			if err != nil || issued == nil || issued.Expiration == nil {
				return fixture, fmt.Errorf("%s: expected temporary credentials, got %v", tc.name, err)
			}
			decoded["access_key_id"] = aws.ToString(issued.AccessKeyId)
			decoded["secret_access_key"] = aws.ToString(issued.SecretAccessKey)
			decoded["session_token"] = aws.ToString(issued.SessionToken)
			decoded["expiration"] = issued.Expiration.UTC().Format(time.RFC3339)
		}
		fixture.Cases = append(fixture.Cases, ProtocolCase{
			Name: tc.name, Operation: tc.action, Region: region,
			AccessKey: testAccessKey, SecretKey: testSecretKey, SessionToken: testSessionToken,
			Request: *mock.captured, Response: mock.resp, Decoded: decoded,
		})
	}
	return fixture, nil
}
