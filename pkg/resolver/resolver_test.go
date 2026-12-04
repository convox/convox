package resolver

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSetupRouterOverrideUsed(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "10.96.100.50")

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(),
	}

	err := r.setupRouter()
	require.NoError(t, err)
	require.Equal(t, "10.96.100.50", r.routerInternal)
	require.Equal(t, "10.96.100.50", r.routerExternal)
	require.Equal(t, "10.96.100.50", r.routerExternalClusterIP)
}

func TestSetupRouterOverrideEmptyStringIgnored(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "")

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "router",
			Namespace: "test-ns",
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.96.0.100",
		},
	}

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(svc),
	}

	err := r.setupRouter()
	require.NoError(t, err)
	require.Equal(t, "10.96.0.100", r.routerInternal)
	require.Equal(t, "10.96.0.100", r.routerExternal)
}

func TestSetupRouterFallbackToServiceLookup(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "")

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "router",
			Namespace: "test-ns",
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.96.0.200",
		},
	}

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(svc),
	}

	err := r.setupRouter()
	require.NoError(t, err)
	require.Equal(t, "10.96.0.200", r.routerInternal)
	require.Equal(t, "10.96.0.200", r.routerExternal)
}

func TestSetupRouterFallbackWithLoadBalancer(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "")

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "router",
			Namespace: "test-ns",
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.96.0.100",
		},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{
					{IP: "203.0.113.50"},
				},
			},
		},
	}

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(svc),
	}

	err := r.setupRouter()
	require.NoError(t, err)
	require.Equal(t, "10.96.0.100", r.routerInternal)
	require.Equal(t, "203.0.113.50", r.routerExternal)
	require.Equal(t, "10.96.0.100", r.routerExternalClusterIP)
}

func TestSetupRouterOverrideTakesPrecedenceOverService(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "10.96.100.99")

	// Even with a service that has a LoadBalancer, the override should win
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "router",
			Namespace: "test-ns",
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.96.0.100",
		},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{
					{IP: "203.0.113.50"},
				},
			},
		},
	}

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(svc),
	}

	err := r.setupRouter()
	require.NoError(t, err)
	require.Equal(t, "10.96.100.99", r.routerInternal)
	require.Equal(t, "10.96.100.99", r.routerExternal)
	require.Equal(t, "10.96.100.99", r.routerExternalClusterIP)
}

func TestSetupRouterNoOverrideNoService(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "")

	// No router service exists — should return an error (cloud rack misconfiguration)
	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(),
	}

	err := r.setupRouter()
	require.Error(t, err)
}

func TestSetupRouterOverrideInvalidIP(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "not-an-ip")

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(),
	}

	err := r.setupRouter()
	require.Error(t, err)
	require.Contains(t, err.Error(), "not a valid IPv4 address")
}

func TestSetupRouterOverrideWhitespaceOnly(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "   ")

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(),
	}

	err := r.setupRouter()
	require.Error(t, err)
}

func TestSetupRouterOverrideIPv6Rejected(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "::1")

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(),
	}

	err := r.setupRouter()
	require.Error(t, err)
	require.Contains(t, err.Error(), "not a valid IPv4 address")
}

func TestSetupRouterOverrideTrimmedWhitespace(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "  10.96.0.1  ")

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(),
	}

	err := r.setupRouter()
	require.NoError(t, err)
	require.Equal(t, "10.96.0.1", r.routerInternal)
	require.Equal(t, "10.96.0.1", r.routerExternal)
	require.Equal(t, "10.96.0.1", r.routerExternalClusterIP)
}

func TestSetupRouterInternalRouterService(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "")

	router := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "router",
			Namespace: "test-ns",
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.96.0.100",
		},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{
					{IP: "203.0.113.50"},
				},
			},
		},
	}

	internal := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "router-internal",
			Namespace: "test-ns",
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.96.0.200",
		},
	}

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(router, internal),
	}

	err := r.setupRouter()
	require.NoError(t, err)
	require.Equal(t, "10.96.0.200", r.routerInternal)
	require.Equal(t, "203.0.113.50", r.routerExternal)
	require.Equal(t, "10.96.0.100", r.routerExternalClusterIP)
}

func TestResolveInternalOverrideResolvesExternalIngressHost(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "10.96.100.50")
	t.Setenv("PROXY_PROTOCOL", "")

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(),
		ingress: &Ingress{
			hosts:         map[string]bool{"registry.dev.localdev.convox.cloud": true},
			internalHosts: map[string]bool{},
		},
		service: &Service{},
	}

	err := r.setupRouter()
	require.NoError(t, err)

	ip, ok := r.resolveInternal("A", "registry.dev.localdev.convox.cloud")
	require.True(t, ok)
	require.Equal(t, "10.96.100.50", ip)
}

func TestResolveInternalServiceLookupUsesClusterIP(t *testing.T) {
	t.Setenv("ROUTER_IP_OVERRIDE", "")
	t.Setenv("PROXY_PROTOCOL", "")

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "router",
			Namespace: "test-ns",
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.96.0.100",
		},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{
					{IP: "203.0.113.50"},
				},
			},
		},
	}

	r := &Resolver{
		namespace:  "test-ns",
		kubernetes: fake.NewSimpleClientset(svc),
		ingress: &Ingress{
			hosts:         map[string]bool{"web.app.example.com": true},
			internalHosts: map[string]bool{},
		},
		service: &Service{},
	}

	err := r.setupRouter()
	require.NoError(t, err)

	ip, ok := r.resolveInternal("A", "web.app.example.com")
	require.True(t, ok)
	require.Equal(t, "10.96.0.100", ip)
}

func TestSetupRouterProxyProtocol(t *testing.T) {
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "router",
			Namespace: "test-ns",
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.96.0.100",
		},
	}

	for _, tt := range []struct {
		value    string
		override string
		want     bool
	}{
		{value: "true", want: true},
		{value: "true", override: "10.96.100.50", want: true},
		{value: ""},
		{value: "false"},
		{value: "1"},
		{value: "false", override: "10.96.100.50"},
	} {
		t.Run(tt.value+"/"+tt.override, func(t *testing.T) {
			t.Setenv("PROXY_PROTOCOL", tt.value)
			t.Setenv("ROUTER_IP_OVERRIDE", tt.override)

			r := &Resolver{
				namespace:  "test-ns",
				kubernetes: fake.NewSimpleClientset(svc),
			}

			require.NoError(t, r.setupRouter())
			require.Equal(t, tt.want, r.proxyProtocol)
		})
	}
}

func TestResolveInternalProxyProtocol(t *testing.T) {
	type answer struct {
		ip string
		ok bool
	}

	newResolver := func(httpproxy *HTTPProxy) *Resolver {
		return &Resolver{
			routerExternalClusterIP: "10.96.0.100",
			routerInternal:          "10.96.0.200",
			ingress: &Ingress{
				hosts:         map[string]bool{"web.app.example.com": true, "web.app.internal.example.com": true},
				internalHosts: map[string]bool{"web.app.internal.example.com": true},
			},
			httpproxy: httpproxy,
			service: &Service{
				hosts: map[string]string{"web.app.rack.local": "10.96.5.5"},
			},
		}
	}

	r := newResolver(&HTTPProxy{
		hosts:         map[string]bool{"api.app.example.com": true, "api.app.internal.example.com": true},
		internalHosts: map[string]bool{"api.app.internal.example.com": true},
	})

	for _, tt := range []struct {
		typ  string
		host string
		off  answer
		on   answer
	}{
		{"A", "web.app.example.com", answer{"10.96.0.100", true}, answer{"", false}},
		{"AAAA", "web.app.example.com", answer{"", true}, answer{"", false}},
		{"A", "api.app.example.com", answer{"10.96.0.100", true}, answer{"", false}},
		{"A", "web.app.internal.example.com", answer{"10.96.0.200", true}, answer{"10.96.0.200", true}},
		{"A", "api.app.internal.example.com", answer{"10.96.0.200", true}, answer{"10.96.0.200", true}},
		{"A", "web.app.rack.local", answer{"10.96.5.5", true}, answer{"10.96.5.5", true}},
		{"A", "example.org", answer{"", false}, answer{"", false}},
	} {
		for _, pp := range []bool{false, true} {
			r.proxyProtocol = pp
			want := tt.off
			if pp {
				want = tt.on
			}

			ip, ok := r.resolveInternal(tt.typ, tt.host)
			require.Equal(t, want, answer{ip, ok}, "%s %s proxyProtocol=%v", tt.typ, tt.host, pp)
		}
	}

	r = newResolver(nil)

	ip, ok := r.resolveInternal("A", "web.app.example.com")
	require.Equal(t, answer{"10.96.0.100", true}, answer{ip, ok})

	r.proxyProtocol = true

	ip, ok = r.resolveInternal("A", "web.app.example.com")
	require.Equal(t, answer{"", false}, answer{ip, ok})
}
