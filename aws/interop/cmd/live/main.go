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
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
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
	case "ListTables":
		pages := dynamodb.NewListTablesPaginator(dynamodb.NewFromConfig(cfg), &dynamodb.ListTablesInput{Limit: aws.Int32(5)})
		for i := 0; pages.HasMorePages(); i++ {
			if i >= 20 {
				return nil, invalid
			}
			page, err := pages.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			rows = append(rows, page.TableNames...)
		}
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
	case "DescribeNetworkInterfaces", "DescribeRouteTables", "DescribeSubnets", "DescribeVolumes", "DescribeVpcs":
		return ec2Inventory(ctx, ec2.NewFromConfig(cfg), operation)
	case "ingress", "ingress-deleted":
		return rows, verifyGroup(ctx, cfg, id, operation == "ingress-deleted")
	case "instance", "instance-terminated":
		return rows, verifyInstance(ctx, cfg, id, operation == "instance-terminated")
	case "s3", "s3-extended":
		return rows, checkBucket(ctx, cfg, id, operation == "s3-extended")
	case "dynamodb", "dynamodb-extended":
		return rows, checkTable(ctx, cfg, id, operation == "dynamodb-extended")
	case "secretsmanager":
		return rows, verifySecretDeletion(ctx, cfg, id)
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
