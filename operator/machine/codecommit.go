package machine

import (
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codecommit"
	"github.com/aws/aws-sdk-go-v2/service/codecommit/types"
)

// GetRepository reports whether the CodeCommit repository name exists.
func GetRepository(name string) (bool, string) {
	_, err := codecommit.NewFromConfig(*awsConfig).GetRepository(signalContext, &codecommit.GetRepositoryInput{RepositoryName: aws.String(name)})
	var missing *types.RepositoryDoesNotExistException
	if errors.As(err, &missing) {
		return false, ""
	}
	if err != nil {
		return false, err.Error()
	}
	return true, ""
}

func CreateRepository(name string) string {
	_, err := codecommit.NewFromConfig(*awsConfig).CreateRepository(signalContext, &codecommit.CreateRepositoryInput{RepositoryName: aws.String(name)})
	return failureOf(err)
}

// GetBranch fails while the CodeCommit repository lacks branch or AWS refuses to read it.
func GetBranch(repository string, branch string) string {
	_, err := codecommit.NewFromConfig(*awsConfig).GetBranch(signalContext, &codecommit.GetBranchInput{RepositoryName: aws.String(repository), BranchName: aws.String(branch)})
	return failureOf(err)
}
