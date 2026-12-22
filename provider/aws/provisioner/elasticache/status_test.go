package elasticache

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/convox/convox/provider/aws/provisioner"
	"github.com/convox/logger"
	"github.com/stretchr/testify/require"
)

func TestWaitUntilTargetStatus(t *testing.T) {
	denied := errors.New("denied")

	tests := []struct {
		name     string
		statuses []string
		err      error
		delay    time.Duration
		timeout  time.Duration
		wantErr  string
		calls    int
	}{
		{name: "available", statuses: []string{"available"}, delay: time.Hour, timeout: time.Second, calls: 1},
		{name: "describe error", err: denied, delay: time.Hour, timeout: time.Second, wantErr: "denied", calls: 1},
		{name: "creating then available", statuses: []string{"creating", "available"}, delay: 50 * time.Millisecond, timeout: time.Minute, calls: 2},
		{name: "never available", statuses: []string{"create-failed"}, delay: time.Hour, timeout: 50 * time.Millisecond, wantErr: "timeout reached", calls: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &Provisioner{logger: logger.New("ns=elasticache-status-test")}
			conf := &StatusWaiterConf{Pending: []string{"creating"}, Target: []string{"available"}, Delay: tt.delay, Timeout: tt.timeout}

			calls := 0
			start := time.Now()
			err := p.waitUntilTargetReplicationGroupStatus("rg1", conf, func(string) (string, error) {
				calls++
				if tt.err != nil {
					return "", tt.err
				}
				return tt.statuses[min(calls, len(tt.statuses))-1], nil
			})

			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}
			require.Equal(t, tt.calls, calls)
			require.GreaterOrEqual(t, time.Since(start), time.Duration(tt.calls-1)*tt.delay)
		})
	}
}

func TestImportedConnectionInfoDoesNotWait(t *testing.T) {
	group := strings.Replace(fmt.Sprintf(replicationGroupXML, "available"), "</ReplicationGroup>",
		"<NodeGroups><NodeGroup><PrimaryEndpoint><Address>rg1.cache</Address><Port>6379</Port></PrimaryEndpoint></NodeGroup></NodeGroups></ReplicationGroup>", 1)
	cluster := strings.Replace(fmt.Sprintf(cacheClusterXML, "available"), "</CacheCluster>",
		"<ConfigurationEndpoint><Address>mc1.cache</Address><Port>11211</Port></ConfigurationEndpoint></CacheCluster>", 1)

	tests := []struct {
		engine string
		want   provisioner.ConnectionInfo
	}{
		{engine: "redis", want: provisioner.ConnectionInfo{Host: "rg1.cache", Port: "6379"}},
		{engine: "memcached", want: provisioner.ConnectionInfo{Host: "mc1.cache", Port: "11211"}},
	}

	for _, tt := range tests {
		t.Run(tt.engine, func(t *testing.T) {
			f := &fakeAWS{respond: map[string]awsReply{
				"DescribeReplicationGroups": reply(http.StatusOK, group),
				"DescribeCacheClusters":     reply(http.StatusOK, cluster),
			}}
			p := newUninstallProvisioner(t, f, tt.engine, "", true, false)

			start := time.Now()
			info, err := p.GetConnectionInfo(testStateId)
			require.NoError(t, err)
			require.Equal(t, tt.want, *info)
			require.Less(t, time.Since(start), 10*time.Second)
		})
	}
}
