package k8s

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/pkg/templater"
	"github.com/convox/convox/provider/aws/provisioner"
	"github.com/convox/convox/provider/aws/provisioner/elasticache"
	cvfake "github.com/convox/convox/provider/k8s/pkg/client/clientset/versioned/fake"
	"github.com/convox/convox/provider/k8s/template"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

const (
	cachePlainHost = "rg1.abc123.ng.0001.use1.cache.amazonaws.com"
	cacheTLSHost   = "master.rg1.abc123.use1.cache.amazonaws.com"
)

func cacheConfigMap(name, url, host string, labels map[string]string) *ac.ConfigMap {
	return &ac.ConfigMap{
		ObjectMeta: am.ObjectMeta{Namespace: "rack1-app1", Name: "resource-" + nameFilter(name), Labels: labels},
		Data:       map[string]string{"URL": url, "HOST": host},
	}
}

func TestReleaseTemplateElasticacheRedisURL(t *testing.T) {
	tests := []struct {
		password   string
		requireTLS bool
		want       string
	}{
		{"", false, "URL: redis://h.cache.amazonaws.com:6379/0\n"},
		{"", true, "URL: rediss://h.cache.amazonaws.com:6379/0\n"},
		{"token", false, "URL: rediss://token@h.cache.amazonaws.com:6379/0\n"},
		{"token", true, "URL: rediss://token@h.cache.amazonaws.com:6379/0\n"},
	}

	for _, tt := range tests {
		p, _ := resourceRenderProvider("")
		conn := &provisioner.ConnectionInfo{Host: "h.cache.amazonaws.com", Port: "6379", Password: tt.password, RequireTLS: tt.requireTLS}

		data, err := p.releaseTemplateCustomResource("", &structs.App{Name: "app1"}, nil, manifest.Resource{Type: "elasticache-redis", Name: "cache"}, conn)
		require.NoError(t, err)
		require.Contains(t, string(data), tt.want)
	}
}

func TestElasticacheConnection(t *testing.T) {
	labels := map[string]string{"provisioner": "elasticache", "resource": "cache1"}

	tests := []struct {
		name string
		cm   *ac.ConfigMap
		want *provisioner.ConnectionInfo
	}{
		{"plain", cacheConfigMap("cache1", "redis://"+cachePlainHost+":6379/0", cachePlainHost, labels), &provisioner.ConnectionInfo{Host: cachePlainHost}},
		{"TLS", cacheConfigMap("cache1", "rediss://"+cacheTLSHost+":6379/0", cacheTLSHost, labels), &provisioner.ConnectionInfo{Host: cacheTLSHost, RequireTLS: true}},
		{"containerized", cacheConfigMap("cache1", "redis://resource-cache:6379", "resource-cache", map[string]string{"resource": "cache1"}), nil},
		{"another resource", cacheConfigMap("cache2", "redis://"+cachePlainHost+":6379/0", cachePlainHost, map[string]string{"provisioner": "elasticache", "resource": "cache2"}), nil},
		{"no host", cacheConfigMap("cache1", "", "", labels), nil},
		{"none", cacheConfigMap("other", "redis://"+cachePlainHost+":6379/0", cachePlainHost, labels), nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, newTestAwsProvider(tt.cm).elasticacheConnection("app1", "cache1"))
		})
	}
}

func TestMapToElasticacheParameterIgnored(t *testing.T) {
	p := newTestAwsProvider()

	params, ignored := p.MapToElasticacheParameter("elasticache-redis", "app1", map[string]string{
		"class":                    "cache.t4g.micro",
		"password":                 "secret",
		"subnets":                  "subnet-1",
		"transitEncryption":        "true",
		"transitencryptionenabled": "true",
		"Version":                  "7.1",
		"vpc":                      "vpc-1",
	})
	require.Equal(t, []string{"Version", "transitEncryption"}, ignored)
	require.Equal(t, map[string]string{
		elasticache.ParamAuthToken:                "secret",
		elasticache.ParamCacheNodeType:            "cache.t4g.micro",
		elasticache.ParamEngine:                   "redis",
		elasticache.ParamSubnetIds:                "subnet-1",
		elasticache.ParamTransitEncryptionEnabled: "true",
		elasticache.ParamVPC:                      "vpc-1",
	}, params)

	_, ignored = p.MapToElasticacheParameter("elasticache-memcached", "app1", map[string]string{"nodes": "2"})
	require.Empty(t, ignored)
}

const cacheStateId = "cache-rrack1r-app1"

func cacheStateSecret(t *testing.T, host string, requireTLS bool) *ac.Secret {
	t.Helper()

	st := elasticache.NewState(cacheStateId, elasticache.StateProvisioning, []elasticache.Parameter{
		*elasticache.NewParameter(elasticache.ParamEngine, "redis", &elasticache.MetaData{}),
		*elasticache.NewParameter(elasticache.ParamReplicationGroupId, "rg1", &elasticache.MetaData{}),
		*elasticache.NewParameter(elasticache.ParamPort, "6379", &elasticache.MetaData{}),
		*elasticache.NewParameter(elasticache.ParamVPC, "vpc-1", &elasticache.MetaData{}),
		*elasticache.NewParameter(elasticache.ParamSubnetIds, "subnet-1", &elasticache.MetaData{}),
	})
	st.Host = host
	st.RequireTLS = requireTLS
	data, err := st.GetStateInBytes()
	require.NoError(t, err)

	return mkStateSecret("rack1-app1", cacheStateId, nil, map[string][]byte{StateDataKey: data})
}

// useTLSCache points p at a cache with TLS on. Describe calls after the first okCalls fail.
func useTLSCache(t *testing.T, p *Provider, mode string, okCalls int32) {
	t.Helper()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		if calls.Add(1) > okCalls {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>denied</Message></Error></ErrorResponse>`)
			return
		}
		_, _ = io.WriteString(w, `<DescribeReplicationGroupsResponse><DescribeReplicationGroupsResult><ReplicationGroups><ReplicationGroup>`+
			`<ReplicationGroupId>rg1</ReplicationGroupId><Status>available</Status>`+
			`<TransitEncryptionEnabled>true</TransitEncryptionEnabled><TransitEncryptionMode>`+mode+`</TransitEncryptionMode>`+
			`<NodeGroups><NodeGroup><PrimaryEndpoint><Address>`+cacheTLSHost+`</Address><Port>6379</Port></PrimaryEndpoint></NodeGroup></NodeGroups>`+
			`</ReplicationGroup></ReplicationGroups></DescribeReplicationGroupsResult></DescribeReplicationGroupsResponse>`)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")

	p.VpcID, p.SubnetIDs = "vpc-1", "subnet-1"
	p.ElasticacheProvisioner = elasticache.NewProvisioner(p)
}

func TestReleaseElasticacheResourcesEndpoint(t *testing.T) {
	const (
		plainURL    = "URL: redis://" + cachePlainHost + ":6379/0\n"
		newPlainURL = "URL: redis://" + cacheTLSHost + ":6379/0\n"
		tlsURL      = "URL: rediss://" + cacheTLSHost + ":6379/0\n"
	)
	ignored, unchanged := "resource cache: ignored unknown options: transitEncryption", "resource cache: no changes detected"
	applied := "resource cache: successfully applied the replication group updates"
	changed := fmt.Sprintf("resource cache: primary endpoint changed from %s to %s", cachePlainHost, cacheTLSHost)

	tests := []struct {
		name       string
		savedHost  string
		savedTLS   bool
		newRelease bool
		option     string
		mode       string
		okCalls    int32
		want       string
		wantLogs   []string
	}{
		{"new release takes the new endpoint", cachePlainHost, false, true, "transitEncryption", "required", 10, tlsURL, []string{ignored, unchanged, changed}},
		{"new release after a rollback", cacheTLSHost, true, true, "transitEncryption", "required", 10, tlsURL, []string{ignored, unchanged, changed}},
		{"new release with a failed refresh keeps the URL", cachePlainHost, false, true, "transitEncryption", "required", 1, plainURL, []string{ignored, unchanged}},
		{"current release keeps the URL", cachePlainHost, false, false, "transitEncryption", "required", 10, plainURL, []string{ignored, unchanged}},
		{"current release after a rollback keeps the URL", cacheTLSHost, true, false, "transitEncryption", "required", 10, plainURL, []string{ignored, unchanged}},
		{"new release that asks for TLS", cachePlainHost, false, true, "transitEncryptionEnabled", "preferred", 10, tlsURL, []string{applied, changed}},
		{"new release that does not ask for TLS", cachePlainHost, false, true, "transitEncryption", "preferred", 10, newPlainURL, []string{ignored, unchanged, changed}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newTestAwsProvider(
				cacheStateSecret(t, tt.savedHost, tt.savedTLS),
				cacheConfigMap("cache", "redis://"+cachePlainHost+":6379/0", cachePlainHost, map[string]string{"provisioner": "elasticache", "resource": "cache"}),
			)
			p.templater = templater.New(template.TemplatesFS)
			useTLSCache(t, p, tt.mode, tt.okCalls)
			t.Cleanup(func() { tempRdsEventLogStore.Reset("", "app1") })

			m := &manifest.Manifest{Resources: manifest.Resources{{Name: "cache", Type: "elasticache-redis", Options: map[string]string{tt.option: "true"}}}}

			items, deps, err := p.releaseElasticacheResources(&structs.App{Name: "app1"}, nil, m, tt.newRelease)
			require.NoError(t, err)
			require.Empty(t, deps)
			require.Len(t, items, 1)
			require.Contains(t, string(items[0]), tt.want)
			require.Equal(t, tt.wantLogs, tempRdsEventLogStore.Get("", "app1"))
		})
	}
}

func TestReleasePromoteElasticacheEndpoint(t *testing.T) {
	const m = "resources:\n  cache:\n    type: elasticache-redis\nservices:\n  web:\n    build: .\n    port: 5000\n"

	for release, want := range map[string]string{
		"rel4": "URL: redis://" + cachePlainHost + ":6379/0\n",
		"rel5": "URL: rediss://" + cacheTLSHost + ":6379/0\n",
	} {
		t.Run(release, func(t *testing.T) {
			p, applied := pausePromoteProvider(t, nil)
			kk, ok := p.Cluster.(*fake.Clientset)
			require.True(t, ok)
			kc, ok := p.Convox.(*cvfake.Clientset)
			require.True(t, ok)
			createRelease(t, kc, "rack1-app1", "rel4", m)
			createRelease(t, kc, "rack1-app1", "rel5", m)
			setAppRelease(t, kk, "rack1-app1", "rel4")
			_, err := kk.CoreV1().Secrets("rack1-app1").Create(context.TODO(), cacheStateSecret(t, cachePlainHost, false), am.CreateOptions{})
			require.NoError(t, err)
			useTLSCache(t, p, "required", 10)

			require.NoError(t, p.ReleasePromote("app1", release, structs.ReleasePromoteOptions{}))
			require.Contains(t, string(*applied), want)
		})
	}
}
