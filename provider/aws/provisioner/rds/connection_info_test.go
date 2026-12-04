package rds

import (
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/stretchr/testify/require"
)

func TestRequiresTLS(t *testing.T) {
	tests := []struct {
		engine  string
		version string
		group   string
		want    bool
	}{
		{"postgres", "15", "default.postgres15", true},
		{"postgres", "16.4", "default.postgres16", true},
		{"postgres", "17.2", "default.postgres17", true},
		{"postgres", "14.12", "default.postgres14", false},
		{"postgres", "9.6.24", "default.postgres9.6", false},
		{"postgres", "11.22-rds.20240418", "default.postgres11", false},
		{"postgres", "16.4", "my-params", false},
		{"postgres", "16.4", "default-postgres16", false},
		{"aurora-postgresql", "16.4", "default.aurora-postgresql16", false},
		{"postgres", "16.4", "", false},
		{"postgres", "", "default.postgres16", false},
		{"mysql", "8.4.3", "default.mysql8.4", false},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s %s %s", tt.engine, tt.version, tt.group), func(t *testing.T) {
			db := &rdstypes.DBInstance{Engine: aws.String(tt.engine), EngineVersion: aws.String(tt.version)}
			if tt.group != "" {
				db.DBParameterGroups = []rdstypes.DBParameterGroupStatus{{DBParameterGroupName: aws.String(tt.group)}}
			}
			require.Equal(t, tt.want, requiresTLS(db))
		})
	}
}

func connectionDescribe(version, group, extra string) string {
	return fmt.Sprintf(replicaDescribeXML, "available", fmt.Sprintf(
		"<Engine>postgres</Engine><EngineVersion>%s</EngineVersion>"+
			"<DBParameterGroups><DBParameterGroup><DBParameterGroupName>%s</DBParameterGroupName></DBParameterGroup></DBParameterGroups>%s",
		version, group, extra))
}

func connectionState(t *testing.T, host string) []byte {
	t.Helper()

	params := []Parameter{
		*NewParameter(ParamDBInstanceIdentifier, "rr1", &MetaData{}),
		*NewParameter(ParamMasterUserPassword, "pw", &MetaData{}),
	}
	if host != "" {
		params = append(params,
			*NewParameter(ParamMasterUsername, "app", &MetaData{}),
			*NewParameter(ParamPort, "5432", &MetaData{}),
			*NewParameter(ParamDBName, "app", &MetaData{}),
		)
	}

	s := NewState("db1", StateProvisionSucceeded, params)
	s.Host = host
	return replicaStateBytes(t, s)
}

func TestGetConnectionInfoRequireTLS(t *testing.T) {
	f := &replicaAWS{respond: map[string]string{"DescribeDBInstances": connectionDescribe("16.4", "default.postgres16", "")}}
	s := &replicaStorage{states: map[string][]byte{"db1": connectionState(t, "db.rds.amazonaws.com")}}
	before := s.states["db1"]

	conn, err := newReplicaProvisioner(t, f, s).GetConnectionInfo("db1")
	require.NoError(t, err)
	require.Equal(t, "db.rds.amazonaws.com", conn.Host)
	require.Equal(t, "app", conn.UserName)
	require.True(t, conn.RequireTLS)
	require.Equal(t, []string{"DescribeDBInstances"}, f.actions())
	require.Equal(t, "rr1", f.form("DescribeDBInstances").Get("DBInstanceIdentifier"))
	require.Equal(t, before, s.states["db1"])
}

func TestGetConnectionInfoFillsState(t *testing.T) {
	endpoint := "<Endpoint><Address>db.rds.amazonaws.com</Address><Port>5432</Port></Endpoint><MasterUsername>app</MasterUsername><DBName>app</DBName>"
	f := &replicaAWS{respond: map[string]string{"DescribeDBInstances": connectionDescribe("16.4", "default.postgres16", endpoint)}}
	s := &replicaStorage{states: map[string][]byte{"db1": connectionState(t, "")}}
	p := newReplicaProvisioner(t, f, s)

	conn, err := p.GetConnectionInfo("db1")
	require.NoError(t, err)
	require.Equal(t, "db.rds.amazonaws.com", conn.Host)
	require.Equal(t, "5432", conn.Port)
	require.Equal(t, "app", conn.UserName)
	require.Equal(t, "app", conn.Database)
	require.True(t, conn.RequireTLS)
	require.Equal(t, "db.rds.amazonaws.com", s.state(t, "db1").Host)
	require.Equal(t, []string{"DescribeDBInstances", "DescribeDBInstances"}, f.actions())

	_, err = p.GetConnectionInfo("db1")
	require.NoError(t, err)
	require.Len(t, f.actions(), 3)
}

func TestGetConnectionInfoDescribeError(t *testing.T) {
	f := &replicaAWS{respond: map[string]string{}}
	s := &replicaStorage{states: map[string][]byte{"db1": connectionState(t, "db.rds.amazonaws.com")}}

	_, err := newReplicaProvisioner(t, f, s).GetConnectionInfo("db1")
	require.ErrorContains(t, err, "failed to describe db instances")
}
