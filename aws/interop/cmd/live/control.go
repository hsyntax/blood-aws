package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

// ForceDeleteWithoutRecovery is asynchronous. Confirm absence or a deletion
// timestamp for this run without fetching any secret value or retrying deletion.
func verifySecretDeletion(ctx context.Context, cfg aws.Config, id string) error {
	client := secretsmanager.NewFromConfig(cfg)
	name := "blood-aws-it-" + id
	prefix := "arn:aws:secretsmanager:" + cfg.Region + ":" + os.Getenv("SDK_DISPOSABLE_ACCOUNT") + ":secret:" + name + "-"
	for attempt := 0; attempt < 8; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		r, err := client.DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: &name})
		var missing *types.ResourceNotFoundException
		if errors.As(err, &missing) {
			return nil
		}
		if err != nil {
			return err
		}
		arn := aws.ToString(r.ARN)
		if aws.ToString(r.Name) != name || !strings.HasPrefix(arn, prefix) || len(arn) != len(prefix)+6 {
			return invalid
		}
		if r.DeletedDate != nil {
			return nil
		}
	}
	return invalid
}
