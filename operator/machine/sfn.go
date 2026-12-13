package machine

import (
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
)

func StartExecution(stateMachineARN string) string {
	_, err := sfn.NewFromConfig(*awsConfig).StartExecution(signalContext, &sfn.StartExecutionInput{StateMachineArn: aws.String(stateMachineARN)})
	return failureOf(err)
}
