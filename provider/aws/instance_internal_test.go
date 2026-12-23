package aws

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
)

func TestParseInstanceID(t *testing.T) {
	tests := []struct {
		name       string
		providerID string
		expected   string
	}{
		{
			name:       "valid AWS provider ID",
			providerID: "aws:///us-east-1a/i-0123456789abcdef0",
			expected:   "i-0123456789abcdef0",
		},
		{
			name:       "empty string",
			providerID: "",
			expected:   "",
		},
		{
			name:       "non-AWS provider ID",
			providerID: "gce://my-project/us-central1-a/my-node",
			expected:   "",
		},
		{
			name:       "AWS prefix but no instance ID",
			providerID: "aws:///us-east-1a/vol-abc123",
			expected:   "",
		},
		{
			name:       "AWS prefix with trailing slash",
			providerID: "aws:///us-east-1a/",
			expected:   "",
		},
		{
			name:       "Azure provider ID",
			providerID: "azure:///subscriptions/sub/resourceGroups/rg/providers/Microsoft.Compute/virtualMachines/vm",
			expected:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseInstanceID(tt.providerID)
			require.Equal(t, tt.expected, result)
		})
	}
}

func TestTerminateNodeInstance(t *testing.T) {
	tests := map[string]struct {
		providerID string
		code       string
		calls      int
		err        string
	}{
		"terminated":        {providerID: "aws:///us-east-1a/i-0123", calls: 1},
		"already gone":      {providerID: "aws:///us-east-1a/i-0123", code: "InvalidInstanceID.NotFound", calls: 1},
		"refused":           {providerID: "aws:///us-east-1a/i-0123", code: "UnauthorizedOperation", calls: 1, err: "failed to terminate EC2 instance i-0123: UnauthorizedOperation"},
		"not an EC2 source": {providerID: "", calls: 0},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				require.Equal(t, "TerminateInstances", r.FormValue("Action"))
				require.Equal(t, "i-0123", r.FormValue("InstanceId.1"))
				if tt.code != "" {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprintf(w, "<Response><Errors><Error><Code>%s</Code><Message>no</Message></Error></Errors></Response>", tt.code)
					return
				}
				fmt.Fprint(w, "<TerminateInstancesResponse/>")
			}))
			defer srv.Close()

			s, err := session.NewSession(&aws.Config{
				Region:      aws.String("us-east-1"),
				Endpoint:    aws.String(srv.URL),
				Credentials: credentials.NewStaticCredentials("id", "secret", ""),
			})
			require.NoError(t, err)

			err = (&Provider{Ec2: ec2.New(s)}).TerminateNodeInstance(&ac.Node{Spec: ac.NodeSpec{ProviderID: tt.providerID}})
			if tt.err == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.err)
			}
			require.Equal(t, tt.calls, calls)
		})
	}
}
