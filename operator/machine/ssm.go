package machine

import (
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

// GetParameter returns the decrypted value of the parameter name, and false while Parameter Store
// lacks it.
func GetParameter(name string) (string, bool, string) {
	fetched, err := ssm.NewFromConfig(*awsConfig).GetParameter(signalContext, &ssm.GetParameterInput{Name: aws.String(name), WithDecryption: aws.Bool(true)})
	var missing *types.ParameterNotFound
	if errors.As(err, &missing) {
		return "", false, ""
	}
	if err != nil {
		return "", false, err.Error()
	}
	return aws.ToString(fetched.Parameter.Value), true, ""
}

// GetParametersByPath returns the page of the parameters directly under path that nextToken names,
// decrypted, with the token of the next page, which is empty after the last.
func GetParametersByPath(path string, nextToken string) ([]Parameter, string, string) {
	var parameters []Parameter
	request := &ssm.GetParametersByPathInput{Path: aws.String(path), WithDecryption: aws.Bool(true)}
	if nextToken != "" {
		request.NextToken = aws.String(nextToken)
	}
	page, err := ssm.NewFromConfig(*awsConfig).GetParametersByPath(signalContext, request)
	if err != nil {
		return parameters, "", err.Error()
	}
	for _, parameter := range page.Parameters {
		parameters = append(parameters, Parameter{Name: aws.ToString(parameter.Name), Value: aws.ToString(parameter.Value)})
	}
	return parameters, aws.ToString(page.NextToken), ""
}

// GetParameterNames returns the names among names that Parameter Store holds.
func GetParameterNames(names []string) ([]string, string) {
	var found []string
	fetched, err := ssm.NewFromConfig(*awsConfig).GetParameters(signalContext, &ssm.GetParametersInput{Names: names})
	if err != nil {
		return found, err.Error()
	}
	for _, parameter := range fetched.Parameters {
		found = append(found, aws.ToString(parameter.Name))
	}
	return found, ""
}

// PutParameter writes value to the parameter name, as a SecureString when secure is set, as an AMI
// ID that Parameter Store validates when imageID is set, and replaces any value the parameter held.
func PutParameter(name string, value string, secure bool, imageID bool, detached bool) string {
	ctx, cancel := callContext(detached, 90)
	defer cancel()
	request := &ssm.PutParameterInput{Name: aws.String(name), Type: types.ParameterTypeString, Overwrite: aws.Bool(true), Value: aws.String(value)}
	if secure {
		request.Type = types.ParameterTypeSecureString
	}
	if imageID {
		request.DataType = aws.String("aws:ec2:image")
	}
	if _, err := ssm.NewFromConfig(*awsConfig).PutParameter(ctx, request); err != nil {
		return err.Error()
	}
	return ""
}

// DeleteParameters deletes the parameters names, at most 10, and skips each one Parameter Store
// lacks.
func DeleteParameters(names []string, detached bool) string {
	ctx, cancel := callContext(detached, 90)
	defer cancel()
	if _, err := ssm.NewFromConfig(*awsConfig).DeleteParameters(ctx, &ssm.DeleteParametersInput{Names: names}); err != nil {
		return err.Error()
	}
	return ""
}
