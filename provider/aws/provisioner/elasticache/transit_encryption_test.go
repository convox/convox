package elasticache

import (
	"net/http"
	"testing"

	"github.com/convox/convox/provider/aws/provisioner"
	"github.com/stretchr/testify/require"
)

const (
	modifyGroupXML   = `<ModifyReplicationGroupResponse><ModifyReplicationGroupResult/></ModifyReplicationGroupResponse>`
	increaseCountXML = `<IncreaseReplicaCountResponse><IncreaseReplicaCountResult/></IncreaseReplicaCountResponse>`
	createGroupXML   = `<CreateReplicationGroupResponse><CreateReplicationGroupResult/></CreateReplicationGroupResponse>`

	refusedRequired = "transitEncryptionMode: required would disconnect the running app"
)

func modifyFields(f *fakeAWS) map[string]string {
	form := f.form("ModifyReplicationGroup")
	if form == nil {
		return nil
	}

	out := map[string]string{}
	for k, v := range form {
		switch k {
		case "Action", "Version", "ApplyImmediately", "ReplicationGroupId":
		default:
			out[k] = v[0]
		}
	}
	return out
}

func TestUpdateTransitEncryption(t *testing.T) {
	on := map[string]string{"TransitEncryptionEnabled": "true", "TransitEncryptionMode": "preferred"}
	turningOn := []string{
		"in-transit encryption is being turned on: deploy again once the cache is available to move the app to TLS",
		"successfully applied the replication group updates",
	}
	turningOff := []string{
		"in-transit encryption is being turned off: deploy again once the cache is available",
		"successfully applied the replication group updates",
	}
	applied := []string{"successfully applied the replication group updates"}

	tests := []struct {
		name     string
		saved    map[string]string
		current  *provisioner.ConnectionInfo
		options  map[string]string
		group    awsReply
		want     map[string]string
		wantLogs []string
		wantTLS  bool
		wantErr  string
	}{
		{
			name:     "on",
			options:  map[string]string{ParamTransitEncryptionEnabled: "true"},
			group:    liveGroup("available", plainHost, tlsOff),
			want:     on,
			wantLogs: turningOn,
		},
		{
			name:     "on with preferred",
			options:  map[string]string{ParamTransitEncryptionEnabled: "true", ParamTransitEncryptionMode: "preferred"},
			group:    liveGroup("available", plainHost, tlsOff),
			want:     on,
			wantLogs: turningOn,
		},
		{
			name:     "on, already preferred",
			options:  map[string]string{ParamTransitEncryptionEnabled: "true"},
			group:    liveGroup("available", tlsHost, tlsPreferred),
			wantLogs: applied,
		},
		{
			name:     "on, already required",
			options:  map[string]string{ParamTransitEncryptionEnabled: "true"},
			group:    liveGroup("available", tlsHost, tlsRequired),
			wantLogs: applied,
		},
		{
			name:     "both options, already required",
			options:  map[string]string{ParamTransitEncryptionEnabled: "true", ParamTransitEncryptionMode: "required"},
			group:    liveGroup("available", tlsHost, tlsRequired),
			wantLogs: applied,
		},
		{
			name:     "both options, no mode reported",
			options:  map[string]string{ParamTransitEncryptionEnabled: "true", ParamTransitEncryptionMode: "required"},
			group:    liveGroup("available", tlsHost, tlsNoMode),
			wantLogs: applied,
		},
		{
			name:     "mode alone after false was removed",
			saved:    map[string]string{ParamTransitEncryptionEnabled: "false"},
			current:  &provisioner.ConnectionInfo{Host: tlsHost, RequireTLS: true},
			options:  map[string]string{ParamTransitEncryptionMode: "preferred"},
			group:    liveGroup("available", tlsHost, tlsPreferred),
			wantLogs: applied,
			wantTLS:  true,
		},
		{
			name:     "required alone after false was removed",
			saved:    map[string]string{ParamTransitEncryptionEnabled: "false"},
			current:  &provisioner.ConnectionInfo{Host: tlsHost, RequireTLS: true},
			options:  map[string]string{ParamTransitEncryptionMode: "required"},
			group:    liveGroup("available", tlsHost, tlsPreferred),
			want:     map[string]string{"TransitEncryptionEnabled": "true", "TransitEncryptionMode": "required"},
			wantLogs: applied,
			wantTLS:  true,
		},
		{
			name:     "required after the app moved",
			saved:    map[string]string{ParamTransitEncryptionEnabled: "true"},
			current:  &provisioner.ConnectionInfo{Host: tlsHost, RequireTLS: true},
			options:  map[string]string{ParamTransitEncryptionEnabled: "true", ParamTransitEncryptionMode: "required"},
			group:    liveGroup("available", tlsHost, tlsPreferred),
			want:     map[string]string{"TransitEncryptionEnabled": "true", "TransitEncryptionMode": "required"},
			wantLogs: applied,
			wantTLS:  true,
		},
		{
			name:     "required without the other option",
			current:  &provisioner.ConnectionInfo{Host: tlsHost, RequireTLS: true},
			options:  map[string]string{ParamTransitEncryptionMode: "required"},
			group:    liveGroup("available", tlsHost, tlsPreferred),
			want:     map[string]string{"TransitEncryptionEnabled": "true", "TransitEncryptionMode": "required"},
			wantLogs: applied,
			wantTLS:  true,
		},
		{
			name:     "back to preferred",
			saved:    map[string]string{ParamTransitEncryptionEnabled: "true", ParamTransitEncryptionMode: "required"},
			current:  &provisioner.ConnectionInfo{Host: tlsHost, RequireTLS: true},
			options:  map[string]string{ParamTransitEncryptionMode: "preferred"},
			group:    liveGroup("available", tlsHost, tlsRequired),
			want:     on,
			wantLogs: applied,
			wantTLS:  true,
		},
		{
			name:     "mode alone with TLS off",
			options:  map[string]string{ParamTransitEncryptionMode: "preferred"},
			group:    liveGroup("available", plainHost, tlsOff),
			want:     map[string]string{"TransitEncryptionMode": "preferred"},
			wantLogs: applied,
		},
		{
			name:     "off, already off",
			options:  map[string]string{ParamTransitEncryptionEnabled: "false"},
			group:    liveGroup("available", plainHost, tlsOff),
			wantLogs: applied,
		},
		{
			name:     "off",
			saved:    map[string]string{ParamTransitEncryptionEnabled: "true", ParamTransitEncryptionMode: "preferred"},
			current:  &provisioner.ConnectionInfo{Host: tlsHost, RequireTLS: true},
			options:  map[string]string{ParamTransitEncryptionEnabled: "false"},
			group:    liveGroup("available", tlsHost, tlsPreferred),
			want:     map[string]string{"TransitEncryptionEnabled": "false"},
			wantLogs: turningOff,
		},
		{
			name:     "on with a class on a TLS group",
			options:  map[string]string{ParamTransitEncryptionEnabled: "true", ParamCacheNodeType: "cache.m5.large"},
			group:    liveGroup("available", tlsHost, tlsRequired),
			want:     map[string]string{"CacheNodeType": "cache.m5.large"},
			wantLogs: applied,
		},
		{
			name:    "required with TLS off",
			options: map[string]string{ParamTransitEncryptionEnabled: "true", ParamTransitEncryptionMode: "required"},
			group:   liveGroup("available", plainHost, tlsOff),
			wantErr: refusedRequired,
		},
		{
			name:    "required before the app moved",
			saved:   map[string]string{ParamTransitEncryptionEnabled: "true"},
			current: &provisioner.ConnectionInfo{Host: plainHost},
			options: map[string]string{ParamTransitEncryptionMode: "required"},
			group:   liveGroup("available", tlsHost, tlsPreferred),
			wantErr: refusedRequired,
		},
		{
			name:    "group still changing",
			options: map[string]string{ParamTransitEncryptionEnabled: "true"},
			group:   liveGroup("modifying", tlsHost, tlsPreferred),
			wantErr: "replication group is modifying: deploy again once it is available",
		},
		{
			name:    "invalid mode",
			options: map[string]string{ParamTransitEncryptionEnabled: "true", ParamTransitEncryptionMode: "sometimes"},
			group:   liveGroup("available", plainHost, tlsOff),
			wantErr: "invalid value in the parameter 'TransitEncryptionMode'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := redisState(t, plainHost, false, tt.saved)
			f := &fakeAWS{respond: map[string]awsReply{
				"DescribeReplicationGroups": tt.group,
				"ModifyReplicationGroup":    reply(http.StatusOK, modifyGroupXML),
			}}
			before := s.states[testStateId]

			err := newRedisProvisioner(t, f, s).UpdateReplicationGroup(testStateId, tt.options, ProvisionExtraOpts{Current: tt.current})
			require.Equal(t, tt.want, modifyFields(f))
			require.Equal(t, tt.wantLogs, s.logs)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Equal(t, before, s.states[testStateId])
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantTLS, s.state(t).RequireTLS)
			for k, v := range tt.options {
				got, err := s.state(t).GetParameterValue(k)
				require.NoError(t, err)
				require.Equal(t, v, got)
			}
		})
	}
}

func TestUpdateRequiredAfterRollback(t *testing.T) {
	s := redisState(t, tlsHost, true, map[string]string{ParamTransitEncryptionEnabled: "true"})
	f := &fakeAWS{respond: map[string]awsReply{"DescribeReplicationGroups": liveGroup("available", tlsHost, tlsPreferred)}}

	err := newRedisProvisioner(t, f, s).UpdateReplicationGroup(testStateId, map[string]string{ParamTransitEncryptionMode: "required"}, ProvisionExtraOpts{Current: &provisioner.ConnectionInfo{Host: plainHost}})
	require.ErrorContains(t, err, refusedRequired)
	require.Equal(t, []string{"DescribeReplicationGroups"}, f.actions())

	mode, err := s.state(t).GetParameterValuePtr(ParamTransitEncryptionMode)
	require.NoError(t, err)
	require.Nil(t, mode)
}

func TestUpdateTransitEncryptionWithNodes(t *testing.T) {
	s := redisState(t, tlsHost, false, map[string]string{ParamNumCacheClusters: "1"})
	f := &fakeAWS{respond: map[string]awsReply{
		"DescribeReplicationGroups": liveGroup("available", tlsHost, tlsRequired),
		"IncreaseReplicaCount":      reply(http.StatusOK, increaseCountXML),
	}}

	err := newRedisProvisioner(t, f, s).UpdateReplicationGroup(testStateId, map[string]string{ParamTransitEncryptionEnabled: "true", ParamNumCacheClusters: "2"}, ProvisionExtraOpts{})
	require.NoError(t, err)
	require.Equal(t, []string{"DescribeReplicationGroups", "DescribeReplicationGroups", "IncreaseReplicaCount"}, f.actions())
	require.Equal(t, 1, s.saves)
}

func TestUpdateOtherOptionLeavesTransitEncryption(t *testing.T) {
	s := redisState(t, tlsHost, true, map[string]string{ParamTransitEncryptionEnabled: "true", ParamTransitEncryptionMode: "required"})
	f := &fakeAWS{respond: map[string]awsReply{"ModifyReplicationGroup": reply(http.StatusOK, modifyGroupXML)}}

	err := newRedisProvisioner(t, f, s).UpdateReplicationGroup(testStateId, map[string]string{ParamCacheNodeType: "cache.m5.large"}, ProvisionExtraOpts{})
	require.NoError(t, err)
	require.Equal(t, []string{"ModifyReplicationGroup"}, f.actions())
	require.Equal(t, map[string]string{"CacheNodeType": "cache.m5.large"}, modifyFields(f))
}

func TestInstallTransitEncryptionWithoutPassword(t *testing.T) {
	s := &recordingStorage{states: map[string][]byte{}}
	f := &fakeAWS{respond: map[string]awsReply{"CreateReplicationGroup": reply(http.StatusOK, createGroupXML)}}
	p := newRedisProvisioner(t, f, s)

	err := p.InstallReplicationGroup(testStateId, map[string]string{
		ParamEngine:                   "redis",
		ParamEngineVersion:            "7.1",
		ParamCacheNodeType:            "cache.t4g.micro",
		ParamCacheSubnetGroupName:     "subnets",
		ParamSecurityGroupIds:         "sg-1",
		ParamTransitEncryptionEnabled: "true",
	}, ProvisionExtraOpts{})
	require.NoError(t, err)

	form := f.form("CreateReplicationGroup")
	require.Equal(t, "true", form.Get("TransitEncryptionEnabled"))
	require.False(t, form.Has("AuthToken"))
}
