package machine

import (
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/smithy-go"
)

func cloudFormation() *cloudformation.Client {
	return cloudformation.NewFromConfig(*awsConfig)
}

// DescribeStack returns the stack of the name, and false while CloudFormation holds no stack of
// the name, which DescribeStacks reports as a ValidationError, or answers with no stack.
func DescribeStack(name string) (Stack, bool, string) {
	described, err := cloudFormation().DescribeStacks(signalContext, &cloudformation.DescribeStacksInput{StackName: aws.String(name)})
	var apiError smithy.APIError
	if errors.As(err, &apiError) && apiError.ErrorCode() == "ValidationError" && strings.Contains(apiError.ErrorMessage(), "does not exist") {
		return Stack{}, false, ""
	}
	if err != nil {
		return Stack{}, false, err.Error()
	}
	if len(described.Stacks) == 0 {
		return Stack{}, false, ""
	}
	answer := described.Stacks[0]
	stack := Stack{Status: string(answer.StackStatus), StatusReason: aws.ToString(answer.StackStatusReason)}
	for _, parameter := range answer.Parameters {
		stack.Parameters = append(stack.Parameters, KeyValue{Key: aws.ToString(parameter.ParameterKey), Value: aws.ToString(parameter.ParameterValue)})
	}
	for _, output := range answer.Outputs {
		stack.Outputs = append(stack.Outputs, KeyValue{Key: aws.ToString(output.OutputKey), Value: aws.ToString(output.OutputValue)})
	}
	return stack, true, ""
}

// GetOriginalTemplate returns the template body that created or last updated the stack of the
// name, as it was submitted.
func GetOriginalTemplate(name string) (string, string) {
	original, err := cloudFormation().GetTemplate(signalContext, &cloudformation.GetTemplateInput{StackName: aws.String(name), TemplateStage: types.TemplateStageOriginal})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(original.TemplateBody), ""
}

// CreateChangeSet creates a change set of changeSetType, CREATE or UPDATE, from template and
// parameters, with the capability to name IAM resources, and returns its ID.
func CreateChangeSet(stack string, changeSetName string, changeSetType string, template string, parameters []KeyValue) (string, string) {
	var stackParameters []types.Parameter
	for _, parameter := range parameters {
		stackParameters = append(stackParameters, types.Parameter{ParameterKey: aws.String(parameter.Key), ParameterValue: aws.String(parameter.Value)})
	}
	created, err := cloudFormation().CreateChangeSet(signalContext, &cloudformation.CreateChangeSetInput{
		StackName: aws.String(stack), ChangeSetName: aws.String(changeSetName), ChangeSetType: types.ChangeSetType(changeSetType),
		TemplateBody: aws.String(template), Parameters: stackParameters, Capabilities: []types.Capability{types.CapabilityCapabilityNamedIam},
	})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(created.Id), ""
}

// DescribeChangeSet returns the status of the change set with the ID and the reason AWS gives for
// it.
func DescribeChangeSet(id string) (string, string, string) {
	changeSet, err := cloudFormation().DescribeChangeSet(signalContext, &cloudformation.DescribeChangeSetInput{ChangeSetName: aws.String(id)})
	if err != nil {
		return "", "", err.Error()
	}
	return string(changeSet.Status), aws.ToString(changeSet.StatusReason), ""
}

func DeleteChangeSet(id string) string {
	_, err := cloudFormation().DeleteChangeSet(signalContext, &cloudformation.DeleteChangeSetInput{ChangeSetName: aws.String(id)})
	return failureOf(err)
}

func ExecuteChangeSet(id string) string {
	_, err := cloudFormation().ExecuteChangeSet(signalContext, &cloudformation.ExecuteChangeSetInput{ChangeSetName: aws.String(id)})
	return failureOf(err)
}

func DeleteStack(name string) string {
	_, err := cloudFormation().DeleteStack(signalContext, &cloudformation.DeleteStackInput{StackName: aws.String(name)})
	return failureOf(err)
}
