// Package awsfake answers AWS SDK calls in tests from a handler, through a middleware that runs
// after the SDK validates each request and before it serializes it, so no request leaves.
package awsfake

import (
	"context"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/smithy-go/middleware"
)

// Call is one SDK call: the service's ID, such as "SSM", the operation, and its request.
type Call struct {
	Service   string
	Operation string
	Request   any
}

// Fake records each call and answers it with Handle's response.
type Fake struct {
	mutex  sync.Mutex
	Calls  []Call
	Handle func(call Call) (any, error)
}

// Config returns an SDK configuration whose clients send every call to the fake.
func (fake *Fake) Config() aws.Config {
	return aws.Config{
		Region:      "us-east-2",
		Credentials: aws.AnonymousCredentials{},
		APIOptions: []func(*middleware.Stack) error{func(stack *middleware.Stack) error {
			return stack.Initialize.Add(middleware.InitializeMiddlewareFunc("awsfake", func(ctx context.Context, request middleware.InitializeInput, _ middleware.InitializeHandler) (middleware.InitializeOutput, middleware.Metadata, error) {
				call := Call{Service: awsmiddleware.GetServiceID(ctx), Operation: awsmiddleware.GetOperationName(ctx), Request: request.Parameters}
				fake.mutex.Lock()
				fake.Calls = append(fake.Calls, call)
				fake.mutex.Unlock()
				response, err := fake.Handle(call)
				return middleware.InitializeOutput{Result: response}, middleware.Metadata{}, err
			}), middleware.After)
		}},
	}
}
