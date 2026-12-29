package cli

import (
	"strings"
	"testing"
)

func TestValidateAndMutateParamsArchFamilyConflict(t *testing.T) {
	params := map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true", "karpenter_arch": "amd64", "karpenter_build_instance_families": "c6g"}
	current := map[string]string{"build_node_type": "m5.large"}
	err := validateAndMutateParams(params, "aws", current, false)
	if err == nil {
		t.Fatalf("expected arch/family conflict error, got nil")
	}
	if !strings.Contains(err.Error(), "karpenter_build_instance_families") {
		t.Errorf("expected arch/family conflict error, got: %v", err)
	}

	params = map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true", "karpenter_arch": "amd64,arm64", "karpenter_build_instance_families": "c6g"}
	current = map[string]string{"build_node_type": "c6g.large"}
	if err := validateAndMutateParams(params, "aws", current, false); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidateAndMutateParamsRejectsMixedArchNodeType(t *testing.T) {
	err := validateAndMutateParams(map[string]string{"node_type": "m5.large,m6g.large"}, "aws", map[string]string{"node_type": "m5.large"}, false)
	if err == nil {
		t.Fatalf("expected mixed architecture error, got nil")
	}
	if !strings.Contains(err.Error(), "node_type") {
		t.Errorf("expected error to name node_type, got: %v", err)
	}

	if err := validateAndMutateParams(map[string]string{"node_type": "m5a.2xlarge,m5.2xlarge"}, "aws", map[string]string{"node_type": "m5.large"}, false); err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	err = validateAndMutateParams(map[string]string{"build_node_type": "m5.large,m5a.large"}, "aws", map[string]string{"node_type": "m5.large"}, false)
	if err == nil {
		t.Fatalf("expected build_node_type list rejection, got nil")
	}
	if !strings.Contains(err.Error(), "build_node_type takes a single instance type") {
		t.Errorf("expected single instance type error, got: %v", err)
	}

	if err := validateAndMutateParams(map[string]string{"node_type": "s-2vcpu-4gb,g-2vcpu-8gb"}, "do", map[string]string{"node_type": "s-2vcpu-4gb"}, true); err != nil {
		t.Errorf("aws-only check must not fire for other providers: %v", err)
	}
}

func TestValidateAndMutateParamsArmNodeType(t *testing.T) {
	for provider, tc := range map[string]struct{ armType, impact string }{
		"gcp":   {"t2a-standard-4", "the rack goes offline"},
		"azure": {"Standard_D4ps_v5", "Elasticsearch"},
	} {
		armType := tc.armType
		t.Run(provider, func(t *testing.T) {
			err := validateAndMutateParams(map[string]string{"node_type": armType}, provider, map[string]string{}, false)
			if err == nil {
				t.Fatalf("expected Arm node_type to be refused")
			}
			for _, want := range []string{"node_type", "additional_node_groups_config", "--force"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected error to contain %q, got: %v", want, err)
				}
			}

			var forcedErr error
			stderr := captureStderr(t, func() {
				forcedErr = validateAndMutateParams(map[string]string{"node_type": armType}, provider, map[string]string{}, true)
			})
			if forcedErr != nil {
				t.Fatalf("forced Arm node_type should pass, got: %v", forcedErr)
			}
			if !strings.Contains(stderr, "WARNING: node_type "+armType) || !strings.Contains(stderr, tc.impact) {
				t.Errorf("expected a WARNING naming the node_type and %q, got: %q", tc.impact, stderr)
			}

			if err := validateAndMutateParams(map[string]string{"node_disk": "100"}, provider, map[string]string{"node_type": armType}, false); err != nil {
				t.Errorf("a stored Arm node_type must not block other params: %v", err)
			}
		})
	}

	for provider, x86Type := range map[string]string{"gcp": "n2-standard-4", "azure": "Standard_D4s_v5"} {
		if err := validateAndMutateParams(map[string]string{"node_type": x86Type}, provider, map[string]string{}, false); err != nil {
			t.Errorf("%s: x86 node_type should pass, got: %v", provider, err)
		}
	}

	if err := validateAndMutateParams(map[string]string{"node_type": "t4g.large"}, "aws", map[string]string{}, false); err != nil {
		t.Errorf("aws Arm node_type should pass, got: %v", err)
	}
}
