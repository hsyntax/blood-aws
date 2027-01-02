package main

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
)

// Exercise the real Go serializers and response readers without sending traffic.
func lambdaReadCases(ctx context.Context, client *lambda.Client, mock *mockHTTPClient, record func(string, string, string, map[string]any)) error {
	const function = "arn:aws:lambda:us-east-2:123456789012:function:sample"
	const config = "arn:aws:lambda:us-east-2:123456789012:code-signing-config:csc-0123456789abcdef0"
	const signing = `{"CodeSigningConfigId":"csc-0123456789abcdef0","CodeSigningConfigArn":"` + config + `","AllowedPublishers":{"SigningProfileVersionArns":["arn:aws:signer:us-east-2:123456789012:/signing-profiles/signer/abc"]},"CodeSigningPolicies":{"UntrustedArtifactOnDeployment":"Enforce"},"LastModified":"2025-01-01T00:00:00Z"}`
	const capacity = "arn:aws:lambda:us-east-2:123456789012:capacity-provider:workers"
	const concurrency = `{"RequestedProvisionedConcurrentExecutions":2,"AvailableProvisionedConcurrentExecutions":0,"Status":"IN_PROGRESS"}`
	const asynchronous = `{"LastModified":1700000000.125,"MaximumRetryAttempts":0,"MaximumEventAgeInSeconds":300}`
	const alias = `{"Name":"beta","FunctionVersion":"8","RoutingConfig":{"AdditionalVersionWeights":{"9":0.25}}}`
	marker, max := aws.String("a+/="), aws.Int32(5)
	reply := func(body string) { mock.resp = makeMockResp(200, nil, []byte(body)) }
	page := func(field, row string) { reply(`{"` + field + `":[` + row + `],"NextMarker":"more+/="}`) }
	save := func(name string, fields map[string]any) { record("lambda", name, name, fields) }

	reply(`{"CodeSigningConfig":` + signing + `}`)
	sign, err := client.GetCodeSigningConfig(ctx, &lambda.GetCodeSigningConfigInput{CodeSigningConfigArn: aws.String(config)})
	if err != nil {
		return err
	}
	c := sign.CodeSigningConfig
	if c == nil || c.CodeSigningPolicies == nil || c.AllowedPublishers == nil || len(c.AllowedPublishers.SigningProfileVersionArns) != 1 {
		return fmt.Errorf("expected code signing configuration")
	}
	save("GetCodeSigningConfig", map[string]any{"policy": string(c.CodeSigningPolicies.UntrustedArtifactOnDeployment), "publisher": c.AllowedPublishers.SigningProfileVersionArns[0]})

	reply(`{"FunctionName":"sample","CodeSigningConfigArn":"` + config + `"}`)
	attached, err := client.GetFunctionCodeSigningConfig(ctx, &lambda.GetFunctionCodeSigningConfigInput{FunctionName: aws.String(function)})
	if err != nil {
		return err
	}
	save("GetFunctionCodeSigningConfig", map[string]any{"arn": aws.ToString(attached.CodeSigningConfigArn), "name": aws.ToString(attached.FunctionName)})

	reply(`{"RecursiveLoop":"Terminate"}`)
	recursion, err := client.GetFunctionRecursionConfig(ctx, &lambda.GetFunctionRecursionConfigInput{FunctionName: aws.String("sample")})
	if err != nil {
		return err
	}
	save("GetFunctionRecursionConfig", map[string]any{"loop": string(recursion.RecursiveLoop)})

	reply(`{"AppliedFunctionScalingConfig":{"MinExecutionEnvironments":0},"RequestedFunctionScalingConfig":{"MaxExecutionEnvironments":10}}`)
	scaling, err := client.GetFunctionScalingConfig(ctx, &lambda.GetFunctionScalingConfigInput{FunctionName: aws.String("sample"), Qualifier: aws.String("$LATEST.PUBLISHED")})
	if err != nil {
		return err
	}
	if scaling.AppliedFunctionScalingConfig == nil || scaling.RequestedFunctionScalingConfig == nil {
		return fmt.Errorf("expected scaling configs")
	}
	save("GetFunctionScalingConfig", map[string]any{"min": fmt.Sprint(*scaling.AppliedFunctionScalingConfig.MinExecutionEnvironments), "max": fmt.Sprint(*scaling.RequestedFunctionScalingConfig.MaxExecutionEnvironments)})

	reply(`{"Policy":"{\"Statement\":[]}","RevisionId":"rev"}`)
	policy, err := client.GetPolicy(ctx, &lambda.GetPolicyInput{FunctionName: aws.String("team.sample"), Qualifier: aws.String("$LATEST")})
	if err != nil {
		return err
	}
	save("GetPolicy", map[string]any{"policy": aws.ToString(policy.Policy), "revision": aws.ToString(policy.RevisionId)})

	reply(concurrency)
	provisioned, err := client.GetProvisionedConcurrencyConfig(ctx, &lambda.GetProvisionedConcurrencyConfigInput{FunctionName: aws.String(function), Qualifier: aws.String("live")})
	if err != nil {
		return err
	}
	save("GetProvisionedConcurrencyConfig", map[string]any{"available": fmt.Sprint(*provisioned.AvailableProvisionedConcurrentExecutions), "status": string(provisioned.Status)})

	reply(`{"Policy":"{\"Statement\":[]}","RevisionId":"00112233-4455-6677-8899-aabbccddeeff"}`)
	resource, err := client.GetResourcePolicy(ctx, &lambda.GetResourcePolicyInput{ResourceArn: aws.String("arn:aws:lambda:us-east-2:123456789012:runtime/python/3.12")})
	if err != nil {
		return err
	}
	save("GetResourcePolicy", map[string]any{"policy": aws.ToString(resource.Policy), "revision": aws.ToString(resource.RevisionId)})

	reply(`{"UpdateRuntimeOn":"FunctionUpdate","FunctionArn":"` + function + `"}`)
	runtime, err := client.GetRuntimeManagementConfig(ctx, &lambda.GetRuntimeManagementConfigInput{FunctionName: aws.String("sample"), Qualifier: aws.String("7")})
	if err != nil {
		return err
	}
	save("GetRuntimeManagementConfig", map[string]any{"arn": aws.ToString(runtime.FunctionArn), "update": string(runtime.UpdateRuntimeOn)})

	page("CodeSigningConfigs", signing)
	configs, err := client.ListCodeSigningConfigs(ctx, &lambda.ListCodeSigningConfigsInput{Marker: marker, MaxItems: max})
	if err != nil {
		return err
	}
	save("ListCodeSigningConfigs", map[string]any{"arn": aws.ToString(configs.CodeSigningConfigs[0].CodeSigningConfigArn), "next": aws.ToString(configs.NextMarker)})

	reply(`{"CapacityProviderArn":"` + capacity + `","FunctionVersions":[{"FunctionArn":"` + function + `:7","State":"Active"}],"NextMarker":"more+/="}`)
	versions, err := client.ListFunctionVersionsByCapacityProvider(ctx, &lambda.ListFunctionVersionsByCapacityProviderInput{CapacityProviderName: aws.String(capacity), Marker: marker, MaxItems: max})
	if err != nil {
		return err
	}
	save("ListFunctionVersionsByCapacityProvider", map[string]any{"arn": aws.ToString(versions.FunctionVersions[0].FunctionArn), "state": string(versions.FunctionVersions[0].State), "next": aws.ToString(versions.NextMarker)})

	page("FunctionArns", `"`+function+`"`)
	functions, err := client.ListFunctionsByCodeSigningConfig(ctx, &lambda.ListFunctionsByCodeSigningConfigInput{CodeSigningConfigArn: aws.String(config), Marker: marker, MaxItems: max})
	if err != nil {
		return err
	}
	save("ListFunctionsByCodeSigningConfig", map[string]any{"arn": functions.FunctionArns[0], "next": aws.ToString(functions.NextMarker)})

	page("ProvisionedConcurrencyConfigs", concurrency)
	provisions, err := client.ListProvisionedConcurrencyConfigs(ctx, &lambda.ListProvisionedConcurrencyConfigsInput{FunctionName: aws.String("sample"), Marker: marker, MaxItems: max})
	if err != nil {
		return err
	}
	save("ListProvisionedConcurrencyConfigs", map[string]any{"status": string(provisions.ProvisionedConcurrencyConfigs[0].Status), "next": aws.ToString(provisions.NextMarker)})

	reply(asynchronous)
	event, err := client.GetFunctionEventInvokeConfig(ctx, &lambda.GetFunctionEventInvokeConfigInput{FunctionName: aws.String("sample"), Qualifier: aws.String("live")})
	if err != nil {
		return err
	}
	save("GetFunctionEventInvokeConfig", map[string]any{"ns": fmt.Sprint(event.LastModified.UnixNano()), "retries": fmt.Sprint(*event.MaximumRetryAttempts)})

	page("FunctionEventInvokeConfigs", asynchronous)
	events, err := client.ListFunctionEventInvokeConfigs(ctx, &lambda.ListFunctionEventInvokeConfigsInput{FunctionName: aws.String("sample"), Marker: marker, MaxItems: max})
	if err != nil {
		return err
	}
	save("ListFunctionEventInvokeConfigs", map[string]any{"ns": fmt.Sprint(events.FunctionEventInvokeConfigs[0].LastModified.UnixNano()), "next": aws.ToString(events.NextMarker)})

	reply(alias)
	beta, err := client.GetAlias(ctx, &lambda.GetAliasInput{FunctionName: aws.String("sample"), Name: aws.String("beta")})
	if err != nil {
		return err
	}
	save("GetAlias", map[string]any{"weight": fmt.Sprint(beta.RoutingConfig.AdditionalVersionWeights["9"]), "version": aws.ToString(beta.FunctionVersion)})

	page("Aliases", alias)
	aliases, err := client.ListAliases(ctx, &lambda.ListAliasesInput{FunctionName: aws.String("sample"), FunctionVersion: aws.String("8"), Marker: marker, MaxItems: max})
	if err != nil {
		return err
	}
	save("ListAliases", map[string]any{"name": aws.ToString(aliases.Aliases[0].Name), "next": aws.ToString(aliases.NextMarker)})
	return nil
}
