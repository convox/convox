package elasticache

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/convox/convox/provider/aws/provisioner"
	"github.com/convox/logger"
	"github.com/stretchr/testify/require"
)

const (
	plainHost = "rg1.abc123.ng.0001.use1.cache.amazonaws.com"
	tlsHost   = "master.rg1.abc123.use1.cache.amazonaws.com"

	groupXML = `<DescribeReplicationGroupsResponse><DescribeReplicationGroupsResult><ReplicationGroups><ReplicationGroup>` +
		`<ReplicationGroupId>rg1</ReplicationGroupId><Status>%s</Status>%s` +
		`</ReplicationGroup></ReplicationGroups></DescribeReplicationGroupsResult></DescribeReplicationGroupsResponse>`
	endpointXML = `<NodeGroups><NodeGroup><PrimaryEndpoint><Address>%s</Address><Port>6379</Port></PrimaryEndpoint>` +
		`<NodeGroupMembers><NodeGroupMember><CacheClusterId>rg1-001</CacheClusterId></NodeGroupMember></NodeGroupMembers></NodeGroup></NodeGroups>`
	tlsOff       = `<TransitEncryptionEnabled>false</TransitEncryptionEnabled>`
	tlsNoMode    = `<TransitEncryptionEnabled>true</TransitEncryptionEnabled>`
	tlsPreferred = tlsNoMode + `<TransitEncryptionMode>preferred</TransitEncryptionMode>`
	tlsRequired  = tlsNoMode + `<TransitEncryptionMode>required</TransitEncryptionMode>`
)

func liveGroup(status, host, tls string) awsReply {
	return reply(http.StatusOK, fmt.Sprintf(groupXML, status, tls+fmt.Sprintf(endpointXML, host)))
}

type recordingStorage struct {
	states  map[string][]byte
	saves   int
	logs    []string
	saveErr error
}

func (s *recordingStorage) GetState(id string) ([]byte, error) {
	if data, ok := s.states[id]; ok {
		return data, nil
	}
	return nil, errors.New("state not found")
}

func (s *recordingStorage) SaveState(id string, data []byte, _ string, _ map[string]string) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.saves++
	s.states[id] = data
	return nil
}

func (s *recordingStorage) SendStateLog(_, message string) error {
	s.logs = append(s.logs, message)
	return nil
}

func (s *recordingStorage) state(t *testing.T) *StateData {
	t.Helper()

	st := NewEmptyState()
	require.NoError(t, st.LoadState(s.states[testStateId]))
	return st
}

func redisState(t *testing.T, host string, requireTLS bool, values map[string]string) *recordingStorage {
	t.Helper()

	params := []Parameter{}
	for k, m := range GetParametersMetaDataForReplicationGroupInstall() {
		params = append(params, *NewParameter(k, values[k], m))
	}

	st := NewState(testStateId, StateProvisioning, params)
	st.AddOrUpdateParameter(*NewParameter(ParamEngine, "redis", &MetaData{}))
	st.AddOrUpdateParameter(*NewParameter(ParamReplicationGroupId, "rg1", &MetaData{}))
	st.AddOrUpdateParameter(*NewParameter(ParamPort, "6379", &MetaData{}))
	st.Host = host
	st.RequireTLS = requireTLS

	data, err := st.GetStateInBytes()
	require.NoError(t, err)
	return &recordingStorage{states: map[string][]byte{testStateId: data}}
}

func newRedisProvisioner(t *testing.T, f *fakeAWS, s provisioner.Storage) *Provisioner {
	t.Helper()

	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)

	return &Provisioner{
		elasticacheClient: elasticache.NewFromConfig(aws.Config{
			Region:           "us-east-1",
			Credentials:      aws.AnonymousCredentials{},
			BaseEndpoint:     aws.String(srv.URL),
			RetryMaxAttempts: 1,
		}),
		storage: s,
		logger:  logger.New("ns=elasticache-test"),
	}
}

func TestRefreshConnectionInfo(t *testing.T) {
	option := map[string]string{ParamTransitEncryptionEnabled: "true"}

	tests := []struct {
		name     string
		saved    map[string]string
		savedTLS bool
		options  map[string]string
		group    awsReply
		wantHost string
		wantTLS  bool
		wantSave int
		wantLogs []string
		wantErr  string
	}{
		{name: "same endpoint", group: liveGroup("available", plainHost, tlsOff), wantHost: plainHost},
		{
			name:     "TLS turned on in AWS",
			group:    liveGroup("available", tlsHost, tlsPreferred),
			wantHost: tlsHost,
			wantSave: 1,
			wantLogs: []string{fmt.Sprintf("primary endpoint changed from %s to %s", plainHost, tlsHost)},
		},
		{
			name:     "TLS turned on in convox.yml",
			saved:    option,
			options:  option,
			group:    liveGroup("available", tlsHost, tlsPreferred),
			wantHost: tlsHost,
			wantTLS:  true,
			wantSave: 1,
			wantLogs: []string{fmt.Sprintf("primary endpoint changed from %s to %s", plainHost, tlsHost)},
		},
		{
			name:     "option removed from convox.yml",
			saved:    option,
			savedTLS: true,
			group:    liveGroup("available", tlsHost, tlsPreferred),
			wantHost: tlsHost,
			wantSave: 1,
			wantLogs: []string{fmt.Sprintf("primary endpoint changed from %s to %s", plainHost, tlsHost)},
		},
		{
			name:     "required in convox.yml, not applied yet",
			savedTLS: true,
			options:  map[string]string{ParamTransitEncryptionMode: "required"},
			group:    liveGroup("available", plainHost, tlsPreferred),
			wantHost: plainHost,
			wantTLS:  true,
		},
		{
			name:     "TLS required",
			group:    liveGroup("available", tlsHost, tlsRequired),
			wantHost: tlsHost,
			wantTLS:  true,
			wantSave: 1,
			wantLogs: []string{fmt.Sprintf("primary endpoint changed from %s to %s", plainHost, tlsHost)},
		},
		{name: "TLS without a mode", group: liveGroup("available", plainHost, tlsNoMode), wantHost: plainHost, wantTLS: true, wantSave: 1},
		{name: "TLS turned off", savedTLS: true, group: liveGroup("available", plainHost, tlsOff), wantHost: plainHost, wantSave: 1},
		{name: "modifying keeps the saved values", savedTLS: true, group: liveGroup("modifying", tlsHost, tlsOff), wantHost: plainHost, wantTLS: true},
		{name: "no primary endpoint", group: reply(http.StatusOK, fmt.Sprintf(groupXML, "available", tlsRequired)), wantHost: plainHost},
		{name: "describe error", group: reply(http.StatusBadRequest, fmt.Sprintf(queryErrorXML, "Throttling", "slow down")), wantHost: plainHost, wantErr: "slow down"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := redisState(t, plainHost, tt.savedTLS, tt.saved)
			f := &fakeAWS{respond: map[string]awsReply{"DescribeReplicationGroups": tt.group}}
			p := newRedisProvisioner(t, f, s)

			err := p.RefreshConnectionInfo(testStateId, tt.options)
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}
			require.Equal(t, tt.wantSave, s.saves)
			require.Equal(t, tt.wantLogs, s.logs)
			require.Equal(t, []string{"DescribeReplicationGroups"}, f.actions())

			conn, err := p.GetConnectionInfo(testStateId)
			require.NoError(t, err)
			require.Equal(t, &provisioner.ConnectionInfo{Host: tt.wantHost, Port: "6379", RequireTLS: tt.wantTLS}, conn)
			require.Len(t, f.actions(), 1)
		})
	}
}

func TestRefreshConnectionInfoSkips(t *testing.T) {
	creating := redisState(t, "", false, nil)

	memcached := redisState(t, "mc1.cfg.cache.amazonaws.com", false, nil)
	st := memcached.state(t)
	st.AddOrUpdateParameter(*NewParameter(ParamEngine, "memcached", &MetaData{}))
	data, err := st.GetStateInBytes()
	require.NoError(t, err)
	memcached.states[testStateId] = data

	for name, s := range map[string]*recordingStorage{"no saved host": creating, "memcached": memcached} {
		t.Run(name, func(t *testing.T) {
			f := &fakeAWS{}
			require.NoError(t, newRedisProvisioner(t, f, s).RefreshConnectionInfo(testStateId, nil))
			require.Empty(t, f.actions())
			require.Zero(t, s.saves)
		})
	}
}

func TestGetConnectionInfoFirstRead(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		imported bool
		tls      string
		want     bool
	}{
		{"created with TLS and no password", false, tlsRequired, true},
		{"created at preferred", false, tlsPreferred, true},
		{"imported at preferred", true, tlsPreferred, false},
		{"imported at required", true, tlsRequired, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := redisState(t, "", false, map[string]string{ParamTransitEncryptionEnabled: "true"})
			st := s.state(t)
			st.Imported = tt.imported
			data, err := st.GetStateInBytes()
			require.NoError(t, err)
			s.states[testStateId] = data

			f := &fakeAWS{respond: map[string]awsReply{"DescribeReplicationGroups": liveGroup("available", tlsHost, tt.tls)}}

			conn, err := newRedisProvisioner(t, f, s).GetConnectionInfo(testStateId)
			require.NoError(t, err)
			require.Equal(t, &provisioner.ConnectionInfo{Host: tlsHost, Port: "6379", RequireTLS: tt.want}, conn)
			require.Equal(t, tlsHost, s.state(t).Host)
			require.Equal(t, tt.want, s.state(t).RequireTLS)
		})
	}
}

func TestUpdateSyncsConnection(t *testing.T) {
	tests := []struct {
		name     string
		host     string
		savedTLS bool
		current  *provisioner.ConnectionInfo
		wantHost string
		wantTLS  bool
		wantSave int
	}{
		{"rolled back to the old URL", tlsHost, true, &provisioner.ConnectionInfo{Host: plainHost}, plainHost, false, 1},
		{"URL with a password", tlsHost, false, &provisioner.ConnectionInfo{Host: tlsHost, RequireTLS: true}, tlsHost, true, 1},
		{"same values", plainHost, false, &provisioner.ConnectionInfo{Host: plainHost}, plainHost, false, 0},
		{"nothing deployed", tlsHost, true, nil, tlsHost, true, 0},
		{"still being created", "", false, &provisioner.ConnectionInfo{Host: plainHost}, "", false, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := redisState(t, tt.host, tt.savedTLS, nil)
			f := &fakeAWS{}

			err := newRedisProvisioner(t, f, s).UpdateReplicationGroup(testStateId, map[string]string{ParamEngine: "redis"}, ProvisionExtraOpts{Current: tt.current})
			require.NoError(t, err)
			require.Empty(t, f.actions())
			require.Equal(t, tt.wantSave, s.saves)
			require.Equal(t, tt.wantHost, s.state(t).Host)
			require.Equal(t, tt.wantTLS, s.state(t).RequireTLS)
		})
	}
}

func TestConnectionSaveErrorIsNotFatal(t *testing.T) {
	s := redisState(t, tlsHost, true, nil)
	s.saveErr = errors.New("conflict")

	err := newRedisProvisioner(t, &fakeAWS{}, s).UpdateReplicationGroup(testStateId, map[string]string{ParamEngine: "redis"}, ProvisionExtraOpts{Current: &provisioner.ConnectionInfo{Host: plainHost}})
	require.NoError(t, err)
}
