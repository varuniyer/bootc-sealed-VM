package machine

import (
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

func simpleStorageService() *s3.Client {
	return s3.NewFromConfig(*awsConfig)
}

// DeleteBucketPolicy deletes the policy of bucket, and changes nothing while the bucket is missing.
func DeleteBucketPolicy(bucket string) string {
	_, err := simpleStorageService().DeleteBucketPolicy(signalContext, &s3.DeleteBucketPolicyInput{Bucket: aws.String(bucket)})
	var apiError smithy.APIError
	if err != nil && (!errors.As(err, &apiError) || apiError.ErrorCode() != "NoSuchBucket") {
		return err.Error()
	}
	return ""
}

// ListObjects returns the keys on the page of bucket's objects that continuation names, with the
// token of the next page, which is empty after the last, and false while the bucket is missing.
func ListObjects(bucket string, continuation string) ([]string, string, bool, string) {
	var keys []string
	request := &s3.ListObjectsV2Input{Bucket: aws.String(bucket)}
	if continuation != "" {
		request.ContinuationToken = aws.String(continuation)
	}
	page, err := simpleStorageService().ListObjectsV2(signalContext, request)
	var missing *types.NoSuchBucket
	if errors.As(err, &missing) {
		return keys, "", false, ""
	}
	if err != nil {
		return keys, "", false, err.Error()
	}
	for _, object := range page.Contents {
		keys = append(keys, aws.ToString(object.Key))
	}
	next := ""
	if aws.ToBool(page.IsTruncated) {
		next = aws.ToString(page.NextContinuationToken)
	}
	return keys, next, true, ""
}

// DeleteObjects deletes the objects keys of bucket in one request, which takes at most the 1000
// keys of one ListObjects page. S3 answers a key it kept, as under a bucket policy that denies the
// deletion, in the answer's Errors, and the failure names the first such key and its code.
func DeleteObjects(bucket string, keys []string) string {
	var objects []types.ObjectIdentifier
	for _, key := range keys {
		objects = append(objects, types.ObjectIdentifier{Key: aws.String(key)})
	}
	deleted, err := simpleStorageService().DeleteObjects(signalContext, &s3.DeleteObjectsInput{Bucket: aws.String(bucket), Delete: &types.Delete{Objects: objects, Quiet: aws.Bool(true)}})
	if err != nil {
		return err.Error()
	}
	if len(deleted.Errors) > 0 {
		return "S3 kept the object " + aws.ToString(deleted.Errors[0].Key) + " of the bucket " + bucket + ": " + aws.ToString(deleted.Errors[0].Code)
	}
	return ""
}
