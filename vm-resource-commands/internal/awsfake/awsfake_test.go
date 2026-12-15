package awsfake

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

func TestFakeAnswersAndValidates(t *testing.T) {
	fake := &Fake{Handle: func(call Call) (any, error) {
		if call.Operation == "GetParameter" {
			return nil, &types.ParameterNotFound{}
		}
		return &ec2.RunInstancesOutput{}, nil
	}}
	_, err := ssm.NewFromConfig(fake.Config()).GetParameter(context.Background(), &ssm.GetParameterInput{Name: aws.String("/x")})
	var missing *types.ParameterNotFound
	if !errors.As(err, &missing) {
		t.Errorf("GetParameter gave %v, want ParameterNotFound", err)
	}
	if _, err := ec2.NewFromConfig(fake.Config()).RunInstances(context.Background(), &ec2.RunInstancesInput{}); err == nil {
		t.Error("RunInstances without MinCount and MaxCount passed the SDK's validation")
	}
	if len(fake.Calls) != 1 || fake.Calls[0].Service != "SSM" || fake.Calls[0].Operation != "GetParameter" {
		t.Errorf("calls %+v", fake.Calls)
	}
}
