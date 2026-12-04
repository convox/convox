package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ecr"
	"github.com/aws/aws-sdk-go/service/eks"
	"github.com/aws/aws-sdk-go/service/iam"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func (p *Provider) AppCreate(name string, opts structs.AppCreateOptions) (*structs.App, error) {
	a, err := p.Provider.AppCreate(name, opts)
	if err != nil {
		return nil, err
	}

	input := &ecr.CreateRepositoryInput{
		RepositoryName: aws.String(fmt.Sprintf("%s%s", p.RepositoryPrefix(), name)),
		ImageScanningConfiguration: &ecr.ImageScanningConfiguration{
			ScanOnPush: aws.Bool(p.EcrScanOnPushEnable),
		},
	}

	if p.EcrImmutableTagsEnabled {
		input.ImageTagMutability = aws.String(ecr.ImageTagMutabilityImmutable)
	}

	res, err := p.ECR.CreateRepository(input)
	if err != nil {
		return nil, err
	}

	patches := []k8s.Patch{
		{Op: "add", Path: "/metadata/annotations/convox.com~1registry", Value: *res.Repository.RepositoryUri},
	}

	patch, err := json.Marshal(patches)
	if err != nil {
		return nil, err
	}

	if _, err := p.Cluster.CoreV1().Namespaces().Patch(context.TODO(), p.AppNamespace(name), types.JSONPatchType, patch, v1.PatchOptions{}); err != nil {
		return nil, err
	}

	return a, nil
}

func (p *Provider) AppDelete(name string) error {
	if _, err := p.AppDeletable(name); err != nil {
		return err
	}

	err := p.cleanUpPodIdentity(name)
	if err != nil {
		return fmt.Errorf("cleanup associated pod identitiy: %s", err)
	}

	_, err = p.ECR.DeleteRepository(&ecr.DeleteRepositoryInput{
		Force:          aws.Bool(true),
		RepositoryName: aws.String(fmt.Sprintf("%s%s", p.RepositoryPrefix(), name)),
	})
	if err != nil {
		switch awsErrorCode(err) {
		case "RepositoryNotFoundException":
		default:
			return err
		}
	}

	return p.Provider.AppDelete(name)
}

func (p *Provider) cleanUpPodIdentity(app string) error {
	if os.Getenv("TEST") == "true" {
		return nil
	}

	var associations []*eks.PodIdentityAssociationSummary

	err := p.EKS.ListPodIdentityAssociationsPages(&eks.ListPodIdentityAssociationsInput{
		ClusterName: aws.String(p.Name),
		Namespace:   aws.String(p.Provider.AppNamespace(app)),
	}, func(page *eks.ListPodIdentityAssociationsOutput, _ bool) bool {
		associations = append(associations, page.Associations...)
		return true
	})
	if err != nil {
		return fmt.Errorf("failed to list associated pod identitiy: %s", err)
	}

	for _, association := range associations {
		role := p.getRoleName(app, aws.StringValue(association.ServiceAccount))

		rolePolicesResp, err := p.IAM.ListAttachedRolePolicies(&iam.ListAttachedRolePoliciesInput{
			RoleName: aws.String(role),
		})
		switch {
		case awsErrorCode(err) == iam.ErrCodeNoSuchEntityException:
		case err != nil:
			return err
		default:
			for _, policy := range rolePolicesResp.AttachedPolicies {
				_, err = p.IAM.DetachRolePolicy(&iam.DetachRolePolicyInput{
					PolicyArn: policy.PolicyArn,
					RoleName:  aws.String(role),
				})
				if err != nil && awsErrorCode(err) != iam.ErrCodeNoSuchEntityException {
					return err
				}
			}

			_, err = p.IAM.DeleteRole(&iam.DeleteRoleInput{
				RoleName: aws.String(role), // service name is same as sa name
			})
			if err != nil && awsErrorCode(err) != iam.ErrCodeNoSuchEntityException {
				return err
			}
		}

		_, err = p.EKS.DeletePodIdentityAssociation(&eks.DeletePodIdentityAssociationInput{
			AssociationId: association.AssociationId,
			ClusterName:   association.ClusterName,
		})
		if err != nil && awsErrorCode(err) != eks.ErrCodeResourceNotFoundException {
			return err
		}
	}

	return nil
}
