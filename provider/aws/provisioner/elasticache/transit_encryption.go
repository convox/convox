package elasticache

import (
	"errors"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	elasticachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	"github.com/convox/convox/provider/aws/provisioner"
)

// A group at preferred also takes plain connections, so there the app moves to TLS only when it asks for it.
func requiresTLS(rg *elasticachetypes.ReplicationGroup, asked bool) bool {
	return aws.ToBool(rg.TransitEncryptionEnabled) && (asked || rg.TransitEncryptionMode != elasticachetypes.TransitEncryptionModePreferred)
}

func (p *Provisioner) transitEncryptionChange(state *StateData, options map[string]string) (*bool, elasticachetypes.TransitEncryptionMode, error) {
	enabled, err := state.GetParameterValueBoolPtr(ParamTransitEncryptionEnabled)
	if err != nil && !provisioner.IsNotFoundError(err) {
		return nil, "", err
	}

	// The state keeps the value of an option that was removed from convox.yml.
	if _, ok := options[ParamTransitEncryptionEnabled]; !ok {
		enabled = nil
	}

	modeValue, _ := state.GetParameterValuePtr(ParamTransitEncryptionMode)
	mode := elasticachetypes.TransitEncryptionMode(aws.ToString(modeValue))
	if mode != "" && !slices.Contains(mode.Values(), mode) {
		return nil, "", fmt.Errorf("invalid value in the parameter '%s'", ParamTransitEncryptionMode)
	}

	repGrpId, err := state.GetParameterValue(ParamReplicationGroupId)
	if err != nil {
		return nil, "", err
	}

	rg, err := p.GetReplicationGroup(repGrpId)
	if err != nil {
		return nil, "", err
	}

	if status := aws.ToString(rg.Status); status != ReplicationGroupStatusAvailable {
		return nil, "", fmt.Errorf("replication group is %s: deploy again once it is available", status)
	}

	live, liveMode := aws.ToBool(rg.TransitEncryptionEnabled), rg.TransitEncryptionMode
	if liveMode == "" {
		liveMode = elasticachetypes.TransitEncryptionModeRequired
	}

	switch {
	case enabled != nil && !*enabled:
		if !live {
			return nil, "", nil
		}
		return enabled, "", nil
	case live && (mode == "" || mode == liveMode):
		return nil, "", nil
	case live || enabled != nil:
		enabled = aws.Bool(true)
		if mode == "" {
			mode = elasticachetypes.TransitEncryptionModePreferred
		}
	}

	if mode == elasticachetypes.TransitEncryptionModeRequired && !state.RequireTLS {
		return nil, "", errors.New("transitEncryptionMode: required would disconnect the running app: " +
			"set transitEncryptionEnabled: true and transitEncryptionMode: preferred, " +
			"deploy until the resource URL starts with rediss://, then set required")
	}

	return enabled, mode, nil
}
