package main

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

func lambdaJobCases(ctx context.Context, client *lambda.Client, mock *mockHTTPClient, record func(string, string, string, map[string]any)) error {
	const job = `"JobId":"job-42","JobType":"StopDurableExecutionsByFunction","JobStatus":"COMPLETED","StartTimestamp":1700000000.125`
	mock.resp = makeMockResp(200, nil, []byte(`{`+job+`,"StopDurableExecutionsByFunctionDetails":{"ExecutionStatuses":["RUNNING","PAUSED"],"DryRun":true,"ApproximateExecutionsToStopCount":9}}`))
	details, err := client.GetDurableExecutionJob(ctx, &lambda.GetDurableExecutionJobInput{
		FunctionName: aws.String("sample"), JobId: aws.String("job-42"),
	})
	if err != nil {
		return err
	}
	stop := details.StopDurableExecutionsByFunctionDetails
	if stop == nil || len(stop.ExecutionStatuses) != 2 || details.StartTimestamp == nil {
		return fmt.Errorf("missing stop job details")
	}
	record("lambda", "GetDurableExecutionJob", "GetDurableExecutionJob", map[string]any{
		"id": aws.ToString(details.JobId), "type": string(details.JobType), "ns": fmt.Sprint(details.StartTimestamp.UnixNano()),
		"dry": fmt.Sprint(stop.DryRun), "count": fmt.Sprint(stop.ApproximateExecutionsToStopCount), "second": string(stop.ExecutionStatuses[1]),
	})

	mock.resp = makeMockResp(200, nil, []byte(`{"Jobs":[{`+job+`,"DryRun":false}],"NextMarker":"more+/="}`))
	page, err := client.ListDurableExecutionJobs(ctx, &lambda.ListDurableExecutionJobsInput{
		FunctionName: aws.String("sample"), Qualifier: aws.String("7"), DryRun: aws.Bool(false),
		JobStatuses: []types.DurableExecutionJobStatus{types.DurableExecutionJobStatusCompleted, types.DurableExecutionJobStatusFailed},
		JobType:     types.DurableExecutionJobTypeStopDurableExecutionsByFunction, Marker: aws.String("a+/="), MaxItems: aws.Int32(5),
	})
	if err != nil {
		return err
	}
	if len(page.Jobs) != 1 {
		return fmt.Errorf("expected one durable job")
	}
	record("lambda", "ListDurableExecutionJobs", "ListDurableExecutionJobs", map[string]any{
		"id": aws.ToString(page.Jobs[0].JobId), "status": string(page.Jobs[0].JobStatus), "dry": fmt.Sprint(page.Jobs[0].DryRun), "next": aws.ToString(page.NextMarker),
	})
	return nil
}
