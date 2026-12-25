// Live reference checks use only the explicitly supplied temporary session.
// Keep errors and response data out of logs, including identity and resource IDs.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddb "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

var invalid = errors.New("invalid reference result")

func reference(ctx context.Context, cfg aws.Config, operation, id string) ([]string, error) {
	rows := []string{}
	switch operation {
	case "GetCallerIdentity":
		r, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
		if err != nil || aws.ToString(r.Account) != os.Getenv("SDK_DISPOSABLE_ACCOUNT") {
			return nil, invalid
		}
		return []string{aws.ToString(r.Account) + " " + aws.ToString(r.Arn) + " " + aws.ToString(r.UserId)}, nil
	case "ListFunctions":
		pages := lambda.NewListFunctionsPaginator(lambda.NewFromConfig(cfg), &lambda.ListFunctionsInput{MaxItems: aws.Int32(5)})
		for i := 0; pages.HasMorePages(); i++ {
			if i >= 20 {
				return nil, invalid
			}
			page, err := pages.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, f := range page.Functions {
				rows = append(rows, aws.ToString(f.FunctionArn)+" "+aws.ToString(f.FunctionName)+" "+aws.ToString(f.Version))
			}
		}
	case "DescribeInstances":
		pages := ec2.NewDescribeInstancesPaginator(ec2.NewFromConfig(cfg), &ec2.DescribeInstancesInput{MaxResults: aws.Int32(5)})
		for i := 0; pages.HasMorePages(); i++ {
			if i >= 20 {
				return nil, invalid
			}
			page, err := pages.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, r := range page.Reservations {
				for _, instance := range r.Instances {
					state := ""
					if instance.State != nil {
						state = string(instance.State.Name)
					}
					rows = append(rows, aws.ToString(instance.InstanceId)+" "+state+" "+string(instance.InstanceType))
				}
			}
		}
	case "s3":
		r, err := s3.NewFromConfig(cfg).GetObject(ctx, &s3.GetObjectInput{
			Bucket: aws.String("blood-aws-it-" + id), Key: &id, ExpectedBucketOwner: aws.String(os.Getenv("SDK_DISPOSABLE_ACCOUNT")),
		})
		if err != nil {
			return nil, err
		}
		defer r.Body.Close()
		body, err := io.ReadAll(io.LimitReader(r.Body, 33))
		if err != nil || string(body) != id || r.VersionId != nil {
			return nil, invalid
		}
	case "dynamodb":
		r, err := dynamodb.NewFromConfig(cfg).GetItem(ctx, &dynamodb.GetItemInput{
			TableName: aws.String("blood-aws-it-" + id), ConsistentRead: aws.Bool(true),
			Key: map[string]ddb.AttributeValue{"pk": &ddb.AttributeValueMemberS{Value: id}},
		})
		if err != nil || len(r.Item) != 0 {
			return nil, invalid
		}
	case "kms":
		text, err := io.ReadAll(io.LimitReader(os.Stdin, 128))
		if err != nil {
			return nil, err
		}
		mac, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(text)))
		if err != nil || len(mac) != 32 {
			return nil, invalid
		}
		r, err := kms.NewFromConfig(cfg).VerifyMac(ctx, &kms.VerifyMacInput{
			KeyId: aws.String(os.Getenv("SDK_FIXTURE_KMS_KEY_ARN")), MacAlgorithm: "HMAC_SHA_256", Message: []byte(id), Mac: mac,
		})
		if err != nil || !r.MacValid {
			return nil, invalid
		}
	default:
		return nil, invalid
	}
	return rows, nil
}

func main() {
	key, secret, token := os.Getenv("AWS_ACCESS_KEY_ID"), os.Getenv("AWS_SECRET_ACCESS_KEY"), os.Getenv("AWS_SESSION_TOKEN")
	region, id := os.Getenv("AWS_REGION"), os.Getenv("SDK_DISPOSABLE_RUN")
	if len(os.Args) != 2 || key == "" || secret == "" || token == "" || region == "" || len(id) != 32 {
		os.Exit(2)
	}
	cfg := aws.Config{Region: region, Credentials: credentials.NewStaticCredentialsProvider(key, secret, token), RetryMaxAttempts: 1,
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	rows, err := reference(ctx, cfg, os.Args[1], id)
	if err != nil {
		os.Exit(1)
	}
	sort.Strings(rows)
	fmt.Printf("%x\n", sha256.Sum256([]byte(strings.Join(rows, "\n"))))
}
