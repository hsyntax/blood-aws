package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/smithy-go/middleware"
)

func buildComputeCases() (map[string]*ProtocolFixtureFile, error) {
	ctx := context.Background()
	cases := map[string]*ProtocolFixtureFile{
		"ec2":    {Generator: "aws-sdk-go-v2/service/ec2"},
		"lambda": {Generator: "aws-sdk-go-v2/service/lambda"},
	}
	for _, name := range []string{"secretsmanager", "kms", "ses", "ssm"} {
		cases[name] = &ProtocolFixtureFile{Generator: "aws-sdk-go-v2/service/" + name}
	}
	mock := &mockHTTPClient{}
	signer := fixedTimeSigner{inner: v4.NewSigner(), now: time.Unix(defaultUnixTime, 0).UTC()}
	creds := credentials.NewStaticCredentialsProvider(testAccessKey, testSecretKey, "")
	instances := ec2.New(ec2.Options{
		Region: "us-east-2", Credentials: creds, HTTPClient: mock, HTTPSignerV4: signer,
		RetryMaxAttempts: 1, DisableClockSkewCorrection: true,
	})
	functions := lambda.New(lambda.Options{
		Region: "us-east-2", Credentials: creds, HTTPClient: mock, HTTPSignerV4: signer,
		RetryMaxAttempts: 1, DisableClockSkewCorrection: true,
	})
	record := func(service, operation, name string, fields map[string]any) {
		fixture := cases[service]
		fixture.Cases = append(fixture.Cases, ProtocolCase{
			Name: name, Operation: operation, Region: "us-east-2",
			AccessKey: testAccessKey, SecretKey: testSecretKey,
			Request: *mock.captured, Response: mock.resp, Decoded: fields,
		})
		mock.captured = nil
	}
	failure := func(service, operation, name string, err error) error {
		fields := extractAPIError(err)
		if fields["code"] == nil || fields["message"] == nil || fields["status"] != mock.resp.Status {
			return fmt.Errorf("%s expected service error, got %v", name, err)
		}
		record(service, operation, name, map[string]any{"code": fields["code"].(string), "message": fields["message"].(string)})
		return nil
	}

	mock.resp = makeMockResp(200, nil, []byte(`<DescribeInstancesResponse><reservationSet><item><instancesSet><item><instanceId>i-123</instanceId><instanceState><name>running</name></instanceState><instanceType>t3.micro</instanceType><subnetId>subnet-1</subnetId><ipAddress>192.0.2.9</ipAddress><tagSet><item><key>Role</key><value>worker</value></item></tagSet><groupSet><item><groupId>sg-123</groupId></item></groupSet></item></instancesSet></item></reservationSet><nextToken>next&amp;+</nextToken></DescribeInstancesResponse>`))
	page, err := instances.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		NextToken: aws.String("a+/="), MaxResults: aws.Int32(5),
		Filters: []ec2types.Filter{{Name: aws.String("tag:Name"), Values: []string{"a & b", "c+d"}}},
	})
	if err != nil {
		return nil, err
	}
	if len(page.Reservations) != 1 || len(page.Reservations[0].Instances) != 1 {
		return nil, fmt.Errorf("expected one described instance")
	}
	first := page.Reservations[0].Instances[0]
	if len(first.Tags) != 1 || len(first.SecurityGroups) != 1 {
		return nil, fmt.Errorf("missing identity fields")
	}
	record("ec2", "DescribeInstances", "describe", map[string]any{"id": aws.ToString(first.InstanceId), "type": string(first.InstanceType), "state": string(first.State.Name), "subnet": aws.ToString(first.SubnetId), "ip": aws.ToString(first.PublicIpAddress), "key": aws.ToString(first.Tags[0].Key), "value": aws.ToString(first.Tags[0].Value), "group": aws.ToString(first.SecurityGroups[0].GroupId), "next": aws.ToString(page.NextToken)})

	for _, token := range []string{"stable+/=", ""} {
		input := &ec2.RunInstancesInput{
			MinCount: aws.Int32(1), MaxCount: aws.Int32(1),
			LaunchTemplate:    &ec2types.LaunchTemplateSpecification{LaunchTemplateId: aws.String("lt-abc"), Version: aws.String("$Latest")},
			NetworkInterfaces: []ec2types.InstanceNetworkInterfaceSpecification{{DeviceIndex: aws.Int32(0), SubnetId: aws.String("subnet-1"), AssociatePublicIpAddress: aws.Bool(false), Groups: []string{"sg-1", "sg-2"}}},
		}
		name := "launch_with_token"
		var options []func(*ec2.Options)
		if token != "" {
			input.ClientToken = &token
		} else {
			// Blood delegates the decision to supply a token to the caller. Disable
			// just Go's UUID injection so its serializer also sees a missing token.
			name = "launch_without_token"
			options = append(options, func(o *ec2.Options) {
				o.APIOptions = append(o.APIOptions, func(s *middleware.Stack) error {
					_, err := s.Initialize.Remove("OperationIdempotencyTokenAutoFill")
					return err
				})
			})
		}
		mock.resp = makeMockResp(200, nil, []byte(`<RunInstancesResponse><instancesSet><item><instanceId>i-456</instanceId></item></instancesSet></RunInstancesResponse>`))
		launched, err := instances.RunInstances(ctx, input, options...)
		if err != nil {
			return nil, err
		}
		if len(launched.Instances) != 1 {
			return nil, fmt.Errorf("expected one launched instance")
		}
		record("ec2", "RunInstances", name, map[string]any{"id": aws.ToString(launched.Instances[0].InstanceId)})
	}

	targets := &ec2.TerminateInstancesInput{InstanceIds: []string{"i-456"}}
	mock.resp = makeMockResp(200, nil, []byte(`<TerminateInstancesResponse><instancesSet><item><instanceId>i-456</instanceId><currentState><name>shutting-down</name></currentState><previousState><name>running</name></previousState></item></instancesSet></TerminateInstancesResponse>`))
	ended, err := instances.TerminateInstances(ctx, targets)
	if err != nil {
		return nil, err
	}
	if len(ended.TerminatingInstances) != 1 {
		return nil, fmt.Errorf("expected one terminated instance")
	}
	state := ended.TerminatingInstances[0]
	record("ec2", "TerminateInstances", "terminate", map[string]any{"id": aws.ToString(state.InstanceId), "state": string(state.CurrentState.Name)})
	mock.resp = makeMockResp(400, nil, []byte(`<Response><Errors><Error><Code>InvalidInstanceID.NotFound</Code><Message>instance missing</Message></Error></Errors></Response>`))
	_, err = instances.TerminateInstances(ctx, targets)
	if err = failure("ec2", "TerminateInstances", "terminate_error", err); err != nil {
		return nil, err
	}

	mock.resp = makeMockResp(200, nil, []byte(`{"Functions":[{"FunctionName":"sample","FunctionArn":"arn:aws:lambda:us-east-2:123456789012:function:sample","Version":"7","Runtime":"provided.al2023"}],"NextMarker":"next+/="}`))
	listed, err := functions.ListFunctions(ctx, &lambda.ListFunctionsInput{Marker: aws.String("a+/="), MaxItems: aws.Int32(2)})
	if err != nil {
		return nil, err
	}
	if len(listed.Functions) != 1 {
		return nil, fmt.Errorf("expected one listed function")
	}
	f := listed.Functions[0]
	record("lambda", "ListFunctions", "list", map[string]any{"name": aws.ToString(f.FunctionName), "arn": aws.ToString(f.FunctionArn), "version": aws.ToString(f.Version), "runtime": string(f.Runtime), "next": aws.ToString(listed.NextMarker)})

	const functionARN = "arn:aws:lambda:us-east-2:123456789012:function:sample"
	mock.resp = makeMockResp(200, nil, []byte(`{"ReservedConcurrentExecutions":0}`))
	concurrency, err := functions.GetFunctionConcurrency(ctx, &lambda.GetFunctionConcurrencyInput{FunctionName: aws.String(functionARN)})
	if err != nil {
		return nil, err
	}
	if concurrency.ReservedConcurrentExecutions == nil {
		return nil, fmt.Errorf("expected an explicit zero concurrency")
	}
	record("lambda", "GetFunctionConcurrency", "concurrency", map[string]any{"reserved": strconv.Itoa(int(*concurrency.ReservedConcurrentExecutions))})

	mock.resp = makeMockResp(200, nil, []byte(`{"Tags":{"team":"one/two","empty":""}}`))
	tags, err := functions.ListTags(ctx, &lambda.ListTagsInput{Resource: aws.String(functionARN)})
	if err != nil {
		return nil, err
	}
	record("lambda", "ListTags", "tags", map[string]any{"team": tags.Tags["team"], "empty": tags.Tags["empty"]})

	mock.resp = makeMockResp(200, nil, []byte(`{"Layers":[{"LayerName":"tools","LatestMatchingVersion":{"Version":9,"CompatibleRuntimes":["python3.12"],"CompatibleArchitectures":["arm64"]}}],"NextMarker":"another+/="}`))
	layers, err := functions.ListLayers(ctx, &lambda.ListLayersInput{
		CompatibleArchitecture: "arm64", CompatibleRuntime: "python3.12", Marker: aws.String("a+/="), MaxItems: aws.Int32(2),
	})
	if err != nil {
		return nil, err
	}
	if len(layers.Layers) != 1 || layers.Layers[0].LatestMatchingVersion == nil {
		return nil, fmt.Errorf("expected one layer with a matching version")
	}
	layer := layers.Layers[0]
	version := layer.LatestMatchingVersion
	record("lambda", "ListLayers", "layers", map[string]any{
		"name": aws.ToString(layer.LayerName), "version": strconv.FormatInt(version.Version, 10),
		"runtime": string(version.CompatibleRuntimes[0]), "arch": string(version.CompatibleArchitectures[0]), "next": aws.ToString(layers.NextMarker),
	})

	mock.resp = makeMockResp(200, nil, []byte(`{"AccountLimit":{"ConcurrentExecutions":1000,"UnreservedConcurrentExecutions":0},"AccountUsage":{"FunctionCount":12,"TotalCodeSize":4294967297}}`))
	account, err := functions.GetAccountSettings(ctx, &lambda.GetAccountSettingsInput{})
	if err != nil {
		return nil, err
	}
	if account.AccountLimit == nil || account.AccountLimit.UnreservedConcurrentExecutions == nil || account.AccountUsage == nil {
		return nil, fmt.Errorf("expected account limits and usage")
	}
	record("lambda", "GetAccountSettings", "account", map[string]any{
		"limit": fmt.Sprint(account.AccountLimit.ConcurrentExecutions), "unreserved": fmt.Sprint(*account.AccountLimit.UnreservedConcurrentExecutions),
		"functions": fmt.Sprint(account.AccountUsage.FunctionCount), "size": fmt.Sprint(account.AccountUsage.TotalCodeSize),
	})

	const layerARN = "arn:aws:lambda:us-east-2:123456789012:layer:tools"
	mock.resp = makeMockResp(200, nil, []byte(`{"Configuration":{"FunctionName":"sample","Version":"7"},"Code":{"Location":"https://example.invalid/code"}}`))
	details, err := functions.GetFunction(ctx, &lambda.GetFunctionInput{FunctionName: aws.String(functionARN), Qualifier: aws.String("live")})
	if err != nil {
		return nil, err
	}
	if details.Configuration == nil || details.Code == nil {
		return nil, fmt.Errorf("expected function configuration and code")
	}
	record("lambda", "GetFunction", "GetFunction", map[string]any{"version": aws.ToString(details.Configuration.Version), "location": aws.ToString(details.Code.Location)})

	mock.resp = makeMockResp(200, nil, []byte(`{"FunctionName":"sample","Version":"7","RevisionId":"rev-7"}`))
	settings, err := functions.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{FunctionName: aws.String(functionARN), Qualifier: aws.String("7")})
	if err != nil {
		return nil, err
	}
	record("lambda", "GetFunctionConfiguration", "GetFunctionConfiguration", map[string]any{"version": aws.ToString(settings.Version), "revision": aws.ToString(settings.RevisionId)})

	mock.resp = makeMockResp(200, nil, []byte(`{"LayerName":"tools","State":"Pending"}`))
	resource, err := functions.GetLayer(ctx, &lambda.GetLayerInput{LayerName: aws.String(layerARN)})
	if err != nil {
		return nil, err
	}
	record("lambda", "GetLayer", "GetLayer", map[string]any{"name": aws.ToString(resource.LayerName), "state": string(resource.State)})

	const versionARN = layerARN + ":9"
	const versionJSON = `{"Content":{"CodeSize":19,"Location":"https://example.invalid/layer?token=sample"},"Version":9,"LayerVersionArn":"` + versionARN + `"}`
	mock.resp = makeMockResp(200, nil, []byte(versionJSON))
	byName, err := functions.GetLayerVersion(ctx, &lambda.GetLayerVersionInput{LayerName: aws.String(layerARN), VersionNumber: aws.Int64(9)})
	if err != nil {
		return nil, err
	}
	if byName.Content == nil {
		return nil, fmt.Errorf("expected layer content")
	}
	record("lambda", "GetLayerVersion", "version", map[string]any{"version": fmt.Sprint(byName.Version), "location": aws.ToString(byName.Content.Location), "size": fmt.Sprint(byName.Content.CodeSize)})

	mock.resp = makeMockResp(200, nil, []byte(versionJSON))
	byARN, err := functions.GetLayerVersionByArn(ctx, &lambda.GetLayerVersionByArnInput{Arn: aws.String(versionARN)})
	if err != nil {
		return nil, err
	}
	record("lambda", "GetLayerVersionByArn", "version_arn", map[string]any{"version": fmt.Sprint(byARN.Version), "arn": aws.ToString(byARN.LayerVersionArn)})

	mock.resp = makeMockResp(200, nil, []byte(`{"Policy":"{\"Statement\":[]}","RevisionId":"r1"}`))
	policy, err := functions.GetLayerVersionPolicy(ctx, &lambda.GetLayerVersionPolicyInput{LayerName: aws.String("tools"), VersionNumber: aws.Int64(9)})
	if err != nil {
		return nil, err
	}
	record("lambda", "GetLayerVersionPolicy", "version_policy", map[string]any{"policy": aws.ToString(policy.Policy), "revision": aws.ToString(policy.RevisionId)})

	mock.resp = makeMockResp(200, nil, []byte(`{"LayerVersions":[{"Version":9,"CompatibleArchitectures":["arm64"]}],"NextMarker":"more+/="}`))
	versions, err := functions.ListLayerVersions(ctx, &lambda.ListLayerVersionsInput{
		LayerName: aws.String("tools"), CompatibleArchitecture: "arm64", CompatibleRuntime: "python3.12", Marker: aws.String("a+/="), MaxItems: aws.Int32(5),
	})
	if err != nil {
		return nil, err
	}
	if len(versions.LayerVersions) != 1 {
		return nil, fmt.Errorf("expected one layer version")
	}
	record("lambda", "ListLayerVersions", "versions", map[string]any{"version": fmt.Sprint(versions.LayerVersions[0].Version), "next": aws.ToString(versions.NextMarker)})

	const urlJSON = `{"FunctionUrl":"https://1234567890abcdef.lambda-url.us-east-2.on.aws/","FunctionArn":"` + functionARN + `:live","CreationTime":"2025-03-22T10:00:00Z","LastModifiedTime":"2025-03-22T11:00:00Z","AuthType":"AWS_IAM","InvokeMode":"BUFFERED","Cors":{"AllowCredentials":false,"AllowMethods":["GET"],"MaxAge":120}}`
	mock.resp = makeMockResp(200, nil, []byte(urlJSON))
	urlConfig, err := functions.GetFunctionUrlConfig(ctx, &lambda.GetFunctionUrlConfigInput{FunctionName: aws.String(functionARN), Qualifier: aws.String("live")})
	if err != nil {
		return nil, err
	}
	if urlConfig.Cors == nil || urlConfig.Cors.AllowCredentials == nil || urlConfig.Cors.MaxAge == nil {
		return nil, fmt.Errorf("expected explicit CORS settings")
	}
	record("lambda", "GetFunctionUrlConfig", "url", map[string]any{
		"url": aws.ToString(urlConfig.FunctionUrl), "auth": string(urlConfig.AuthType), "mode": string(urlConfig.InvokeMode),
		"credentials": fmt.Sprint(*urlConfig.Cors.AllowCredentials), "age": fmt.Sprint(*urlConfig.Cors.MaxAge),
	})
	mock.resp = makeMockResp(200, nil, []byte(`{"FunctionUrlConfigs":[`+urlJSON+`],"NextMarker":"more+/="}`))
	urls, err := functions.ListFunctionUrlConfigs(ctx, &lambda.ListFunctionUrlConfigsInput{FunctionName: aws.String("sample"), Marker: aws.String("a+/="), MaxItems: aws.Int32(5)})
	if err != nil {
		return nil, err
	}
	if len(urls.FunctionUrlConfigs) != 1 {
		return nil, fmt.Errorf("expected one URL config")
	}
	record("lambda", "ListFunctionUrlConfigs", "urls", map[string]any{"arn": aws.ToString(urls.FunctionUrlConfigs[0].FunctionArn), "next": aws.ToString(urls.NextMarker)})

	if err := lambdaReadCases(ctx, functions, mock, record); err != nil {
		return nil, err
	}

	if err := lambdaDurableCases(ctx, functions, mock, record); err != nil {
		return nil, err
	}
	if err := lambdaJobCases(ctx, functions, mock, record); err != nil {
		return nil, err
	}
	if err := lambdaMappingCases(ctx, functions, mock, record); err != nil {
		return nil, err
	}

	invoke := &lambda.InvokeInput{FunctionName: aws.String("sample"), Qualifier: aws.String("v1"), InvocationType: lambdatypes.InvocationTypeRequestResponse, LogType: lambdatypes.LogTypeTail, Payload: []byte{0, 255, 1}}
	mock.resp = makeMockResp(200, []HeaderPair{{"X-Amz-Function-Error", "Handled"}, {"X-Amz-Executed-Version", "7"}, {"X-Amz-Log-Result", "bG9n"}}, []byte{255, 0, 1})
	called, err := functions.Invoke(ctx, invoke)
	if err != nil {
		return nil, err
	}
	record("lambda", "Invoke", "invoke", map[string]any{"status": strconv.Itoa(int(called.StatusCode)), "function_error": aws.ToString(called.FunctionError), "version": aws.ToString(called.ExecutedVersion), "log": aws.ToString(called.LogResult), "payload": hex.EncodeToString(called.Payload)})
	mock.resp = makeMockResp(429, []HeaderPair{{"X-Amzn-Errortype", "TooManyRequestsException:detail"}}, []byte(`{"message":"slow down"}`))
	_, err = functions.Invoke(ctx, invoke)
	if err = failure("lambda", "Invoke", "invoke_error", err); err != nil {
		return nil, err
	}
	if err := inventoryCases(ctx, instances, mock, record); err != nil {
		return nil, err
	}
	if err := controlPlaneCases(ctx, instances, mock, creds, signer, record); err != nil {
		return nil, err
	}
	return cases, nil
}
