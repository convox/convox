package aws

import (
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/pkg/errors"
	ac "k8s.io/api/core/v1"
)

var _ k8s.InstanceEngine = (*Provider)(nil)

func (p *Provider) InstanceKeyroll() (*structs.KeyPair, error) {
	key := fmt.Sprintf("%s-keypair-%d", p.Name, time.Now().Unix())

	res, err := p.Ec2.CreateKeyPair(&ec2.CreateKeyPairInput{
		KeyName: &key,
	})
	if err != nil {
		return nil, err
	}

	return &structs.KeyPair{
		Name:       &key,
		PrivateKey: res.KeyMaterial,
	}, nil
}

func (p *Provider) TerminateNodeInstance(node *ac.Node) error {
	if id := parseInstanceID(node.Spec.ProviderID); id != "" {
		return p.terminateInstance(id)
	}
	return nil
}

// terminateInstance ignores an instance that is already gone.
func (p *Provider) terminateInstance(id string) error {
	_, err := p.Ec2.TerminateInstances(&ec2.TerminateInstancesInput{
		InstanceIds: []*string{aws.String(id)},
	})
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok && strings.Contains(aerr.Code(), "InvalidInstanceID") {
			return nil
		}
		return errors.WithStack(fmt.Errorf("failed to terminate EC2 instance %s: %s", id, err))
	}

	return nil
}

func parseInstanceID(providerID string) string {
	if !strings.HasPrefix(providerID, "aws://") {
		return ""
	}
	parts := strings.Split(strings.TrimPrefix(providerID, "aws://"), "/")
	instanceID := parts[len(parts)-1]
	if !strings.HasPrefix(instanceID, "i-") {
		return ""
	}
	return instanceID
}

func (p *Provider) GPUIntanceList(instanceTypes []string) ([]string, error) {
	return isNvididGpuInstanceType(p.Ec2, instanceTypes)
}

// Check if instance type has NVIDIA GPU (based on hardware accelerator info)
func isNvididGpuInstanceType(client *ec2.EC2, instanceTypes []string) ([]string, error) {
	input := &ec2.DescribeInstanceTypesInput{
		InstanceTypes: options.StringPtrArray(instanceTypes),
	}

	resp, err := client.DescribeInstanceTypes(input)
	if err != nil {
		return nil, err
	}

	if len(resp.InstanceTypes) == 0 {
		return nil, structs.ErrNotFound("instance type not found")
	}

	results := []string{}
	for i := range resp.InstanceTypes {
		isNvida := false
		if resp.InstanceTypes[i].GpuInfo != nil {
			for _, accel := range resp.InstanceTypes[i].GpuInfo.Gpus {
				if accel.Manufacturer != nil && *accel.Manufacturer == "NVIDIA" {
					isNvida = true
					break
				}
			}
		}

		if isNvida && resp.InstanceTypes[i].InstanceType != nil {
			results = append(results, *resp.InstanceTypes[i].InstanceType)
		}
	}

	return results, nil
}
