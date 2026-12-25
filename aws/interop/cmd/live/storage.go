package main

import (
	"context"
	"io"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddb "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Check the effects through a separate SDK before the launcher cleans up.
// No resource names or response data are returned to the caller.
func checkBucket(ctx context.Context, cfg aws.Config, id string, extended bool) error {
	if len(id) != 32 {
		return invalid
	}
	client := s3.NewFromConfig(cfg)
	bucket := aws.String("blood-aws-it-" + id)
	owner := aws.String(os.Getenv("SDK_DISPOSABLE_ACCOUNT"))
	keys := []string{id}
	if extended {
		// The second key differs only in the final digit and retains the namespace.
		suffix := "0"
		if strings.HasSuffix(id, "0") {
			suffix = "1"
		}
		keys = append(keys, id[:31]+suffix)
		uploads, err := client.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{
			Bucket: bucket, ExpectedBucketOwner: owner, MaxUploads: aws.Int32(1),
		})
		if err != nil || uploads.IsTruncated == nil || *uploads.IsTruncated || len(uploads.Uploads) != 0 {
			return invalid
		}
	}
	for _, key := range keys {
		r, err := client.GetObject(ctx, &s3.GetObjectInput{
			Bucket: bucket, Key: &key, ExpectedBucketOwner: owner,
		})
		if err != nil {
			return err
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 33))
		r.Body.Close()
		if err != nil || string(body) != id || r.VersionId != nil {
			return invalid
		}
	}
	return nil
}

func checkTable(ctx context.Context, cfg aws.Config, id string, extended bool) error {
	client := dynamodb.NewFromConfig(cfg)
	table := aws.String("blood-aws-it-" + id)
	if extended {
		// A wrong partition key in the batch or transaction must also fail.
		page, err := client.Scan(ctx, &dynamodb.ScanInput{
			TableName: table, ConsistentRead: aws.Bool(true), Select: ddb.SelectCount, Limit: aws.Int32(1),
		})
		if err != nil || page.Count != 0 || page.ScannedCount != 0 || len(page.LastEvaluatedKey) != 0 {
			return invalid
		}
		return nil
	}
	r, err := client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: table, ConsistentRead: aws.Bool(true),
		Key: map[string]ddb.AttributeValue{"pk": &ddb.AttributeValueMemberS{Value: id}},
	})
	if err != nil || len(r.Item) != 0 {
		return invalid
	}
	return nil
}
