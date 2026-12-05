package cli

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateAndMutateParams_BudgetRegex(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"plain number", "3", false},
		{"percentage", "10%", false},
		{"zero", "0", false},
		{"zero percent", "0%", false},
		{"hundred percent", "100%", false},
		{"double percent", "10%%", true},
		{"text", "abc", true},
		{"empty", "", true}, // empty is now rejected (clearableParams guard)
		{"negative", "-1", true},
		{"decimal", "1.5", true},
		{"over hundred percent", "101%", true},
		{"way over hundred percent", "200%", true},
	}

	for _, param := range []string{"karpenter_disruption_budget_nodes", "karpenter_build_disruption_budget_nodes"} {
		for _, tt := range cases {
			t.Run(param+"/"+tt.name, func(t *testing.T) {
				params := map[string]string{
					"karpenter_enabled": "true",
					param:               tt.value,
				}
				err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
				if (err != nil) != tt.wantErr {
					t.Errorf("%s=%q: got err=%v, wantErr=%v", param, tt.value, err, tt.wantErr)
				}
			})
		}
	}
}

func TestValidateAndMutateParams_TaintFormat(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"key=value:NoSchedule", "key=value:NoSchedule", false},
		{"key=:NoSchedule (empty value)", "key=:NoSchedule", false},
		{"key:NoSchedule (no value, no equals)", "key:NoSchedule", false},
		{"mixed format", "key1=val1:NoSchedule,key2:NoExecute", false},
		{"PreferNoSchedule", "gpu=true:PreferNoSchedule", false},
		{"NoExecute", "dedicated=build:NoExecute", false},
		{"invalid effect", "key:InvalidEffect", true},
		{"no colon", "keyvalue", true},
		{"empty key", ":NoSchedule", true},
		{"empty string", "", false}, // not set
		{"multiple commas", "a=b:NoSchedule,c=d:NoExecute,e:PreferNoSchedule", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled":     "true",
				"karpenter_node_taints": tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("taint=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
		})
	}
}

func TestValidateAndMutateParams_ReservedLabels(t *testing.T) {
	tests := []struct {
		name    string
		param   string
		value   string
		wantErr bool
	}{
		// Workload labels
		{"workload: valid label", "karpenter_node_labels", "team=backend", false},
		{"workload: reserved convox.io/nodepool", "karpenter_node_labels", "convox.io/nodepool=custom", true},
		{"workload: reserved among others", "karpenter_node_labels", "ok=fine,convox.io/nodepool=x", true},
		{"workload: empty", "karpenter_node_labels", "", false},

		// Build labels
		{"build: valid label", "karpenter_build_node_labels", "cost-center=builds", false},
		{"build: reserved convox-build", "karpenter_build_node_labels", "convox-build=yes", true},
		{"build: reserved convox.io/nodepool", "karpenter_build_node_labels", "convox.io/nodepool=x", true},
		{"build: empty", "karpenter_build_node_labels", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled": "true",
				tt.param:            tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("%s=%q: got err=%v, wantErr=%v", tt.param, tt.value, err, tt.wantErr)
			}
		})
	}
}

func TestValidateAndMutateParams_KarpenterConfigBase64(t *testing.T) {
	// Valid config should be re-encoded as normalized base64
	config := map[string]interface{}{
		"nodePool": map[string]interface{}{
			"disruption": map[string]interface{}{
				"consolidationPolicy": "WhenEmpty",
			},
		},
	}
	raw, _ := json.Marshal(config)

	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"raw JSON", string(raw), false},
		{"base64 encoded", base64.StdEncoding.EncodeToString(raw), false},
		{"invalid JSON", "{bad", true},
		{"invalid base64", "not-base64!@#", true},
		{"empty", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_config": tt.input,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("config=%q: got err=%v, wantErr=%v", tt.input, err, tt.wantErr)
			}
			// On success with non-empty input, result should be valid base64
			if err == nil && tt.input != "" {
				decoded, err := base64.StdEncoding.DecodeString(params["karpenter_config"])
				if err != nil {
					t.Errorf("output not valid base64: %v", err)
				}
				var out map[string]interface{}
				if err := json.Unmarshal(decoded, &out); err != nil {
					t.Errorf("decoded output not valid JSON: %v", err)
				}
			}
		})
	}
}

func TestValidateAndMutateParams_KarpenterConfigSizeLimit(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{"under limit (1KB)", 1024, false},
		{"just under limit (63KB)", 63 * 1024, false},
		{"over limit (65KB)", 65 * 1024, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Build a valid JSON object padded to the target size with a long string value
			padding := strings.Repeat("x", tt.size)
			config := `{"nodePool":{"description":"` + padding + `"}}`
			params := map[string]string{
				"karpenter_config": config,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if tt.wantErr && err == nil {
				t.Errorf("size=%d: expected error, got nil", tt.size)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("size=%d: unexpected error: %v", tt.size, err)
			}
			if tt.wantErr && err != nil && !strings.Contains(err.Error(), "exceeds maximum size") {
				t.Errorf("size=%d: expected size error, got: %v", tt.size, err)
			}
		})
	}
}

func TestValidateAndMutateParams_KarpenterConfigProtectedFields(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]interface{}
		wantErr bool
		errMsg  string
	}{
		{
			"valid nodePool override",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"disruption": map[string]interface{}{"consolidationPolicy": "WhenEmpty"},
				},
			},
			false, "",
		},
		{
			"valid ec2NodeClass override",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"blockDeviceMappings": []interface{}{},
				},
			},
			false, "",
		},
		{
			"blocked: ec2NodeClass.role",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{"role": "bad"},
			},
			true, "ec2NodeClass.role is managed by Convox",
		},
		{
			"blocked: ec2NodeClass.subnetSelectorTerms",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{"subnetSelectorTerms": []interface{}{}},
			},
			true, "ec2NodeClass.subnetSelectorTerms is managed by Convox",
		},
		{
			"blocked: nodeClassRef",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"spec": map[string]interface{}{
							"nodeClassRef": map[string]interface{}{"name": "x"},
						},
					},
				},
			},
			true, "nodeClassRef is managed by Convox",
		},
		{
			"unknown top-level key",
			map[string]interface{}{
				"unknown": "value",
			},
			true, "unknown top-level key",
		},
		{
			"ec2NodeClass not a map",
			map[string]interface{}{
				"ec2NodeClass": "not-a-map",
			},
			true, "ec2NodeClass must be a JSON object",
		},
		{
			"nodePool not a map",
			map[string]interface{}{
				"nodePool": "not-a-map",
			},
			true, "nodePool must be a JSON object",
		},
		// Reserved tag keys in ec2NodeClass.tags (FIX-014)
		{
			"reserved tag: Name",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"tags": map[string]interface{}{"Name": "custom"},
				},
			},
			true, "reserved tag key",
		},
		{
			"reserved tag: Rack",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"tags": map[string]interface{}{"Rack": "custom"},
				},
			},
			true, "reserved tag key",
		},
		{
			"reserved tag: name (lowercase)",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"tags": map[string]interface{}{"name": "custom"},
				},
			},
			true, "reserved tag key",
		},
		{
			"reserved tag: rack (lowercase)",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"tags": map[string]interface{}{"rack": "custom"},
				},
			},
			true, "reserved tag key",
		},
		{
			"reserved tag: RACK (uppercase)",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"tags": map[string]interface{}{"RACK": "custom"},
				},
			},
			true, "reserved tag key",
		},
		{
			"valid tag: Environment (non-reserved)",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"tags": map[string]interface{}{"Environment": "production"},
				},
			},
			false, "",
		},
		// Reserved labels in nodePool.template.metadata.labels
		{
			"reserved label: convox.io/nodepool in nodePool labels",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"metadata": map[string]interface{}{
							"labels": map[string]interface{}{
								"convox.io/nodepool": "custom",
							},
						},
					},
				},
			},
			true, "Convox-reserved label",
		},
		{
			"valid label in nodePool labels",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"metadata": map[string]interface{}{
							"labels": map[string]interface{}{
								"custom-label": "value",
							},
						},
					},
				},
			},
			false, "",
		},
		// Requirements validation
		{
			"blocked: empty requirements array",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"spec": map[string]interface{}{
							"requirements": []interface{}{},
						},
					},
				},
			},
			true, "requirements must not be empty",
		},
		{
			"blocked: requirements not an array",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"spec": map[string]interface{}{
							"requirements": "not-an-array",
						},
					},
				},
			},
			true, "requirements must be a JSON array",
		},
		{
			"valid: non-empty requirements array",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"spec": map[string]interface{}{
							"requirements": []interface{}{
								map[string]interface{}{
									"key": "karpenter.sh/capacity-type", "operator": "In", "values": []interface{}{"on-demand"},
								},
							},
						},
					},
				},
			},
			false, "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, _ := json.Marshal(tt.config)
			params := map[string]string{
				"karpenter_config": string(raw),
			}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

func TestKarpenterNodePoolConfigParam_Validate(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	intPtr := func(i int) *int { return &i }
	boolPtr := func(b bool) *bool { return &b }

	tests := []struct {
		name    string
		param   KarpenterNodePoolConfigParam
		wantErr bool
		errMsg  string
	}{
		{
			"minimal valid",
			KarpenterNodePoolConfigParam{Name: "test"},
			false, "",
		},
		{
			"dedicated true valid",
			KarpenterNodePoolConfigParam{Name: "gpu", Dedicated: boolPtr(true)},
			false, "",
		},
		{
			"dedicated false valid",
			KarpenterNodePoolConfigParam{Name: "gpu", Dedicated: boolPtr(false)},
			false, "",
		},
		{
			"dedicated nil valid",
			KarpenterNodePoolConfigParam{Name: "gpu"},
			false, "",
		},
		{
			"dedicated true with taints valid",
			KarpenterNodePoolConfigParam{Name: "gpu", Dedicated: boolPtr(true), Taints: strPtr("nvidia.com/gpu=true:NoSchedule")},
			false, "",
		},
		{
			"empty name",
			KarpenterNodePoolConfigParam{Name: ""},
			true, "name is required",
		},
		{
			"reserved name: workload",
			KarpenterNodePoolConfigParam{Name: "workload"},
			true, "reserved",
		},
		{
			"reserved name: build",
			KarpenterNodePoolConfigParam{Name: "build"},
			true, "reserved",
		},
		{
			"valid taint key=value:Effect",
			KarpenterNodePoolConfigParam{Name: "test", Taints: strPtr("gpu=true:NoSchedule")},
			false, "",
		},
		{
			"valid taint key:Effect (no value)",
			KarpenterNodePoolConfigParam{Name: "test", Taints: strPtr("dedicated:NoSchedule")},
			false, "",
		},
		{
			"invalid taint effect",
			KarpenterNodePoolConfigParam{Name: "test", Taints: strPtr("key=val:BadEffect")},
			true, "invalid taint effect",
		},
		{
			"valid labels",
			KarpenterNodePoolConfigParam{Name: "test", Labels: strPtr("env=prod,team=backend")},
			false, "",
		},
		{
			"invalid label format",
			KarpenterNodePoolConfigParam{Name: "test", Labels: strPtr("noequalssign")},
			true, "invalid label",
		},
		{
			"valid weight 0",
			KarpenterNodePoolConfigParam{Name: "test", Weight: intPtr(0)},
			false, "",
		},
		{
			"valid weight 100",
			KarpenterNodePoolConfigParam{Name: "test", Weight: intPtr(100)},
			false, "",
		},
		{
			"invalid weight 101",
			KarpenterNodePoolConfigParam{Name: "test", Weight: intPtr(101)},
			true, "weight must be 0-100",
		},
		{
			"valid budget plain number",
			KarpenterNodePoolConfigParam{Name: "test", DisruptionBudgetNodes: strPtr("3")},
			false, "",
		},
		{
			"valid budget percentage",
			KarpenterNodePoolConfigParam{Name: "test", DisruptionBudgetNodes: strPtr("10%")},
			false, "",
		},
		{
			"invalid budget double percent",
			KarpenterNodePoolConfigParam{Name: "test", DisruptionBudgetNodes: strPtr("10%%")},
			true, "disruption_budget_nodes",
		},
		{
			"invalid budget over one hundred percent",
			KarpenterNodePoolConfigParam{Name: "test", DisruptionBudgetNodes: strPtr("200%")},
			true, "disruption_budget_nodes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.param.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

func TestKarpenterNodeOverlay_Validate(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	intPtr := func(i int) *int { return &i }
	req := func(op string, values ...string) KarpenterNodeOverlayRequirement {
		return KarpenterNodeOverlayRequirement{Key: "node.kubernetes.io/instance-type", Operator: op, Values: values}
	}

	tests := []struct {
		name    string
		overlay KarpenterNodeOverlay
		wantErr bool
		errMsg  string
	}{
		{
			"minimal capacity valid",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			false, "",
		},
		{
			"priceAdjustment percent valid",
			KarpenterNodeOverlay{Name: "spot", Requirements: []KarpenterNodeOverlayRequirement{req("In", "c6g.large")}, PriceAdjustment: strPtr("-30%")},
			false, "",
		},
		{
			"priceAdjustment absolute valid",
			KarpenterNodeOverlay{Name: "spot", Requirements: []KarpenterNodeOverlayRequirement{req("In", "c6g.large")}, PriceAdjustment: strPtr("+5")},
			false, "",
		},
		{
			"priceAdjustment positive percent valid",
			KarpenterNodeOverlay{Name: "spot", Requirements: []KarpenterNodeOverlayRequirement{req("In", "c6g.large")}, PriceAdjustment: strPtr("+50%")},
			false, "",
		},
		{
			"priceAdjustment floor -100% valid",
			KarpenterNodeOverlay{Name: "spot", Requirements: []KarpenterNodeOverlayRequirement{req("In", "c6g.large")}, PriceAdjustment: strPtr("-100%")},
			false, "",
		},
		{
			"price valid",
			KarpenterNodeOverlay{Name: "fixed", Requirements: []KarpenterNodeOverlayRequirement{req("In", "c6g.large")}, Price: strPtr("0.50")},
			false, "",
		},
		{
			"weight min 1 valid",
			KarpenterNodeOverlay{Name: "w", Requirements: []KarpenterNodeOverlayRequirement{req("In", "c6g.large")}, Capacity: map[string]string{"nvidia.com/gpu": "1"}, Weight: intPtr(1)},
			false, "",
		},
		{
			"weight max 10000 valid",
			KarpenterNodeOverlay{Name: "w", Requirements: []KarpenterNodeOverlayRequirement{req("In", "c6g.large")}, Capacity: map[string]string{"nvidia.com/gpu": "1"}, Weight: intPtr(10000)},
			false, "",
		},
		{
			"requirement Exists no values valid",
			KarpenterNodeOverlay{Name: "e", Requirements: []KarpenterNodeOverlayRequirement{{Key: "karpenter.sh/capacity-type", Operator: "Exists"}}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			false, "",
		},
		{
			"requirement Gt one value valid",
			KarpenterNodeOverlay{Name: "g", Requirements: []KarpenterNodeOverlayRequirement{{Key: "karpenter.k8s.aws/instance-memory", Operator: "Gt", Values: []string{"1024"}}}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			false, "",
		},
		{
			"empty name",
			KarpenterNodeOverlay{Name: "", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			true, "name is required",
		},
		{
			"invalid name uppercase",
			KarpenterNodeOverlay{Name: "G6F", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			true, "lowercase alphanumeric",
		},
		{
			"empty requirements",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			true, "requirements must not be empty",
		},
		{
			"requirement missing key",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{{Operator: "In", Values: []string{"g6f.large"}}}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			true, "must set a key",
		},
		{
			"requirement bad operator",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("Includes", "g6f.large")}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			true, "invalid requirement operator",
		},
		{
			"requirement In no values",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In")}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			true, "at least one value",
		},
		{
			"requirement Gt two values",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{{Key: "k", Operator: "Gt", Values: []string{"1", "2"}}}, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
			true, "exactly one value",
		},
		{
			"capacity standard resource cpu",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Capacity: map[string]string{"cpu": "4"}},
			true, "standard resource",
		},
		{
			"capacity standard resource memory",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Capacity: map[string]string{"memory": "8Gi"}},
			true, "standard resource",
		},
		{
			"capacity empty value",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Capacity: map[string]string{"nvidia.com/gpu": ""}},
			true, "must not be empty",
		},
		{
			"price and priceAdjustment mutually exclusive",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Price: strPtr("0.5"), PriceAdjustment: strPtr("-10%")},
			true, "mutually exclusive",
		},
		{
			"priceAdjustment unsigned percent rejected",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, PriceAdjustment: strPtr("50%")},
			true, "signed number or percentage",
		},
		{
			"priceAdjustment unsigned absolute rejected",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, PriceAdjustment: strPtr("1.5")},
			true, "signed number or percentage",
		},
		{
			"weight 0 rejected",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Capacity: map[string]string{"nvidia.com/gpu": "1"}, Weight: intPtr(0)},
			true, "weight must be 1-10000",
		},
		{
			"weight 10001 rejected",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Capacity: map[string]string{"nvidia.com/gpu": "1"}, Weight: intPtr(10001)},
			true, "weight must be 1-10000",
		},
		{
			"nothing to apply rejected",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}},
			true, "at least one of",
		},
		{
			"empty capacity counts as absent",
			KarpenterNodeOverlay{Name: "g6f", Requirements: []KarpenterNodeOverlayRequirement{req("In", "g6f.large")}, Capacity: map[string]string{}},
			true, "at least one of",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.overlay.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

func TestKarpenterNodeOverlays_Validate(t *testing.T) {
	reqs := []KarpenterNodeOverlayRequirement{{Key: "k", Operator: "In", Values: []string{"v"}}}

	if err := (KarpenterNodeOverlays{}).Validate(); err != nil {
		t.Errorf("empty overlays should validate (clear round-trip), got %v", err)
	}

	dup := KarpenterNodeOverlays{
		{Name: "a", Requirements: reqs, Capacity: map[string]string{"nvidia.com/gpu": "1"}},
		{Name: "a", Requirements: reqs, Capacity: map[string]string{"nvidia.com/gpu": "2"}},
	}
	if err := dup.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate names should be rejected, got %v", err)
	}
}

func TestValidateAndMutateParams_KarpenterNodeOverlays(t *testing.T) {
	overlays := []map[string]interface{}{
		{
			"name":         "g6f",
			"requirements": []map[string]interface{}{{"key": "node.kubernetes.io/instance-type", "operator": "In", "values": []string{"g6f.large"}}},
			"capacity":     map[string]string{"nvidia.com/gpu": "1"},
			"weight":       100,
		},
	}
	raw, _ := json.Marshal(overlays)

	heterogeneous, _ := json.Marshal([]map[string]interface{}{
		{"name": "a", "requirements": []map[string]interface{}{{"key": "node.kubernetes.io/instance-type", "operator": "In", "values": []string{"g6f.large"}}}, "capacity": map[string]string{"nvidia.com/gpu": "1"}},
		{"name": "b", "requirements": []map[string]interface{}{{"key": "karpenter.k8s.aws/instance-family", "operator": "In", "values": []string{"c6g"}}}, "priceAdjustment": "-30%"},
	})

	badCapacity, _ := json.Marshal([]map[string]interface{}{
		{"name": "bad", "requirements": []map[string]interface{}{{"key": "k", "operator": "In", "values": []string{"v"}}}, "capacity": map[string]string{"cpu": "4"}},
	})

	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"raw JSON array", string(raw), false},
		{"base64 encoded", base64.StdEncoding.EncodeToString(raw), false},
		{"heterogeneous entries", string(heterogeneous), false},
		{"invalid JSON", "[bad", true},
		{"standard resource capacity", string(badCapacity), true},
		{"empty clears", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{"karpenter_node_overlays_config": tt.input}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("input=%q: got err=%v, wantErr=%v", tt.input, err, tt.wantErr)
			}
			if err == nil {
				decoded, derr := base64.StdEncoding.DecodeString(params["karpenter_node_overlays_config"])
				if derr != nil {
					t.Errorf("stored value not base64: %v", derr)
				}
				var out []map[string]interface{}
				if jerr := json.Unmarshal(decoded, &out); jerr != nil {
					t.Errorf("stored value not a JSON array: %v", jerr)
				}
			}
		})
	}
}

func TestValidateAndMutateParams_KarpenterDoubleQuoteRejection(t *testing.T) {
	tests := []struct {
		name    string
		param   string
		value   string
		wantErr bool
	}{
		{"label with quote in value", "karpenter_node_labels", `key=val"ue`, true},
		{"label without quote", "karpenter_node_labels", "key=value", false},
		{"taint with quote in value", "karpenter_node_taints", `key=val"ue:NoSchedule`, true},
		{"taint without quote", "karpenter_node_taints", "key=value:NoSchedule", false},
		{"build label with quote", "karpenter_build_node_labels", `key=val"ue`, true},
		{"build label without quote", "karpenter_build_node_labels", "key=value", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled": "true",
				tt.param:            tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("%s=%q: got err=%v, wantErr=%v", tt.param, tt.value, err, tt.wantErr)
			}
		})
	}
}

func TestKarpenterNodePoolConfigParam_DoubleQuoteRejection(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	tests := []struct {
		name    string
		param   KarpenterNodePoolConfigParam
		wantErr bool
	}{
		{"additional pool label with quote", KarpenterNodePoolConfigParam{Name: "test", Labels: strPtr(`key=val"ue`)}, true},
		{"additional pool label clean", KarpenterNodePoolConfigParam{Name: "test", Labels: strPtr("key=value")}, false},
		{"additional pool taint with quote", KarpenterNodePoolConfigParam{Name: "test", Taints: strPtr(`key=val"ue:NoSchedule`)}, true},
		{"additional pool taint clean", KarpenterNodePoolConfigParam{Name: "test", Taints: strPtr("key=value:NoSchedule")}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.param.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateAndMutateParams_KarpenterNotAWS(t *testing.T) {
	// Karpenter validation should only run for AWS provider
	params := map[string]string{
		"karpenter_enabled": "true",
	}
	err := validateAndMutateParams(params, "gcp", map[string]string{}, false)
	if err == nil {
		t.Error("expected error for non-AWS karpenter_enabled, got nil")
	}
}

// === Tests for karpenter_enabled gating ===

func TestValidateAndMutateParams_KarpenterEnabledGating(t *testing.T) {
	// Param value validations fire whenever a karpenter param is set,
	// regardless of whether karpenter_enabled is in the same call.
	alwaysValidatedCases := []struct {
		name   string
		params map[string]string
	}{
		{"invalid capacity_types", map[string]string{"karpenter_capacity_types": "invalid"}},
		{"invalid cpu_limit", map[string]string{"karpenter_cpu_limit": "-5"}},
		{"invalid memory_limit_gb", map[string]string{"karpenter_memory_limit_gb": "abc"}},
		{"invalid consolidate_after", map[string]string{"karpenter_consolidate_after": "bad"}},
		{"invalid node_expiry", map[string]string{"karpenter_node_expiry": "bad"}},
		{"invalid budget", map[string]string{"karpenter_disruption_budget_nodes": "abc"}},
		{"invalid taints", map[string]string{"karpenter_node_taints": "nocolon"}},
		{"reserved labels", map[string]string{"karpenter_node_labels": "convox.io/nodepool=x"}},
		{"enabled=false explicit", map[string]string{"karpenter_enabled": "false", "karpenter_capacity_types": "invalid"}},
	}
	for _, tt := range alwaysValidatedCases {
		t.Run("validated/"+tt.name, func(t *testing.T) {
			err := validateAndMutateParams(tt.params, "aws", map[string]string{}, false)
			if err == nil {
				t.Errorf("expected error for invalid param, got nil")
			}
		})
	}

	// karpenter_config is validated OUTSIDE the karpenter_enabled block
	t.Run("karpenter_config still validated without enabled", func(t *testing.T) {
		params := map[string]string{"karpenter_config": "{bad"}
		err := validateAndMutateParams(params, "aws", map[string]string{}, false)
		if err == nil {
			t.Error("expected error: karpenter_config validated even without karpenter_enabled=true")
		}
	})

	t.Run("additional_karpenter_nodepools_config still validated without enabled", func(t *testing.T) {
		params := map[string]string{"additional_karpenter_nodepools_config": "[bad]"}
		err := validateAndMutateParams(params, "aws", map[string]string{}, false)
		if err == nil {
			t.Error("expected error: additional_karpenter_nodepools_config validated even without karpenter_enabled=true")
		}
	})
}

// === Tests for karpenter_arch ===

func TestValidateAndMutateParams_Arch(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"valid amd64", "amd64", false},
		{"valid arm64", "arm64", false},
		{"valid both", "amd64,arm64", false},
		{"valid with spaces", "amd64, arm64", false},
		{"invalid arch", "x86_64", true},
		{"typo amd65", "amd65", true},
		{"nonsense", "invalid", true},
		{"mixed valid/invalid", "amd64,x86_64", true},
		{"empty string", "", true},
		{"trailing comma", "amd64,", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{"karpenter_arch": tt.value}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("karpenter_arch=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
		})
	}
}

// === Tests for karpenter_capacity_types and karpenter_build_capacity_types ===

func TestValidateAndMutateParams_CapacityTypes(t *testing.T) {
	tests := []struct {
		name    string
		param   string
		value   string
		wantErr bool
	}{
		{"valid on-demand", "karpenter_capacity_types", "on-demand", false},
		{"valid spot", "karpenter_capacity_types", "spot", false},
		{"valid both", "karpenter_capacity_types", "on-demand,spot", false},
		{"valid with spaces", "karpenter_capacity_types", "on-demand, spot", false},
		{"invalid type", "karpenter_capacity_types", "reserved", true},
		{"mixed valid/invalid", "karpenter_capacity_types", "on-demand,invalid", true},
		{"empty string", "karpenter_capacity_types", "", true},
		{"case sensitive On-Demand", "karpenter_capacity_types", "On-Demand", true},
		{"trailing comma", "karpenter_capacity_types", "on-demand,", true},
		{"leading comma", "karpenter_capacity_types", ",on-demand", true},

		{"build: valid on-demand", "karpenter_build_capacity_types", "on-demand", false},
		{"build: valid spot", "karpenter_build_capacity_types", "spot", false},
		{"build: valid both", "karpenter_build_capacity_types", "on-demand,spot", false},
		{"build: invalid type", "karpenter_build_capacity_types", "reserved", true},
		{"build: empty string", "karpenter_build_capacity_types", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled": "true",
				tt.param:            tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("%s=%q: got err=%v, wantErr=%v", tt.param, tt.value, err, tt.wantErr)
			}
		})
	}
}

// === Tests for karpenter_cpu_limit ===

func TestValidateAndMutateParams_CpuLimit(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"valid 1", "1", false},
		{"valid 100", "100", false},
		{"zero", "0", true},
		{"negative", "-1", true},
		{"not a number", "abc", true},
		{"decimal", "1.5", true},
		{"empty string", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled":   "true",
				"karpenter_cpu_limit": tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("cpu_limit=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
		})
	}
}

// === Tests for karpenter_build_cpu_limit ===

func TestValidateAndMutateParams_BuildCpuLimit(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"valid 1", "1", false},
		{"valid 32", "32", false},
		{"zero", "0", true},
		{"negative", "-1", true},
		{"not a number", "abc", true},
		{"decimal", "1.5", true},
		{"empty string", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled":         "true",
				"karpenter_build_cpu_limit": tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("build_cpu_limit=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
		})
	}
}

// === Tests for karpenter_build_memory_limit_gb ===

func TestValidateAndMutateParams_BuildMemoryLimitGb(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"valid 1", "1", false},
		{"valid 256", "256", false},
		{"zero", "0", true},
		{"negative", "-1", true},
		{"not a number", "abc", true},
		{"decimal", "1.5", true},
		{"empty string", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled":               "true",
				"karpenter_build_memory_limit_gb": tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("build_memory_limit_gb=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
		})
	}
}

// === Tests for karpenter_build_imds_tokens and karpenter_build_imds_hop_limit ===

func TestValidateAndMutateParams_BuildImdsTokens(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
		errMsg  string
	}{
		{"optional is valid", "optional", false, ""},
		{"required is valid", "required", false, ""},
		{"empty is valid (clearable inherit)", "", false, ""},
		{"junk rejected", "banana", true, "must be 'optional' or 'required'"},
		{"REQUIRED rejected (case-sensitive)", "REQUIRED", true, "must be 'optional' or 'required'"},
		{"Optional rejected (case-sensitive)", "Optional", true, "must be 'optional' or 'required'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{"karpenter_build_imds_tokens": tt.value}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Fatalf("karpenter_build_imds_tokens=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
				t.Errorf("error %q should contain %q", err.Error(), tt.errMsg)
			}
		})
	}
}

func TestValidateAndMutateParams_BuildImdsHopLimit(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
		errMsg  string
	}{
		{"zero is valid (inherit sentinel)", "0", false, ""},
		{"one is valid", "1", false, ""},
		{"two is valid", "2", false, ""},
		{"three is valid", "3", false, ""},
		{"64 is valid", "64", false, ""},
		{"65 rejected", "65", true, "must be an integer from 0 to 64"},
		{"negative rejected", "-1", true, "must be an integer from 0 to 64"},
		{"not a number rejected", "abc", true, "must be an integer from 0 to 64"},
		{"decimal rejected", "1.5", true, "must be an integer from 0 to 64"},
		{"empty rejected (non-clearable)", "", true, "requires an explicit value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{"karpenter_enabled": "true", "karpenter_build_imds_hop_limit": tt.value}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Fatalf("karpenter_build_imds_hop_limit=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
				t.Errorf("error %q should contain %q", err.Error(), tt.errMsg)
			}
		})
	}
}

// === Tests for karpenter_memory_limit_gb ===

func TestValidateAndMutateParams_MemoryLimitGb(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"valid 1", "1", false},
		{"valid 512", "512", false},
		{"zero", "0", true},
		{"negative", "-1", true},
		{"not a number", "abc", true},
		{"decimal", "1.5", true},
		{"empty string", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled":         "true",
				"karpenter_memory_limit_gb": tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("memory_limit_gb=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
		})
	}
}

// === Tests for karpenter_consolidate_after and karpenter_build_consolidate_after ===

func TestValidateAndMutateParams_ConsolidateAfter(t *testing.T) {
	tests := []struct {
		name    string
		param   string
		value   string
		wantErr bool
	}{
		{"valid 30s", "karpenter_consolidate_after", "30s", false},
		{"valid 5m", "karpenter_consolidate_after", "5m", false},
		{"valid 1h", "karpenter_consolidate_after", "1h", false},
		{"invalid: no unit", "karpenter_consolidate_after", "30", true},
		{"invalid: days", "karpenter_consolidate_after", "1d", true},
		{"invalid: text", "karpenter_consolidate_after", "abc", true},
		{"empty", "karpenter_consolidate_after", "", true},
		{"invalid: space", "karpenter_consolidate_after", "30 s", true},
		{"invalid: decimal", "karpenter_consolidate_after", "1.5h", true},

		{"build: valid 30s", "karpenter_build_consolidate_after", "30s", false},
		{"build: valid 5m", "karpenter_build_consolidate_after", "5m", false},
		{"build: invalid text", "karpenter_build_consolidate_after", "abc", true},
		{"build: empty", "karpenter_build_consolidate_after", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled": "true",
				tt.param:            tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("%s=%q: got err=%v, wantErr=%v", tt.param, tt.value, err, tt.wantErr)
			}
		})
	}
}

// === Tests for karpenter_node_expiry ===

func TestValidateAndMutateParams_NodeExpiry(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"valid 720h", "720h", false},
		{"valid 1h", "1h", false},
		{"valid Never", "Never", false},
		{"invalid: minutes", "30m", true},
		{"invalid: seconds", "60s", true},
		{"invalid: text", "abc", true},
		{"invalid: never lowercase", "never", true},
		{"empty", "", true},
		{"invalid: no unit", "720", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled":     "true",
				"karpenter_node_expiry": tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("node_expiry=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
		})
	}
}

// === Additional karpenter_config protected field tests ===

func TestValidateAndMutateParams_KarpenterConfigMoreProtectedFields(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]interface{}
		wantErr bool
		errMsg  string
	}{
		{
			"blocked: ec2NodeClass.instanceProfile",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{"instanceProfile": "custom"},
			},
			true, "ec2NodeClass.instanceProfile is managed by Convox",
		},
		{
			"blocked: ec2NodeClass.securityGroupSelectorTerms",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{"securityGroupSelectorTerms": []interface{}{}},
			},
			true, "ec2NodeClass.securityGroupSelectorTerms is managed by Convox",
		},
		{
			"ec2NodeClass.tags not a JSON object",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{"tags": "not-a-map"},
			},
			true, "ec2NodeClass.tags must be a JSON object",
		},
		{
			"nodePool.template not a map (hard error)",
			map[string]interface{}{
				"nodePool": map[string]interface{}{"template": "not-a-map"},
			},
			true, "nodePool.template must be a JSON object",
		},
		{
			"nodePool.template.spec not a map (hard error)",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"spec": "not-a-map",
					},
				},
			},
			true, "nodePool.template.spec must be a JSON object",
		},
		{
			"nodePool.template.metadata not a map (hard error)",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"metadata": "not-a-map",
					},
				},
			},
			true, "nodePool.template.metadata must be a JSON object",
		},
		{
			"nodePool.template.metadata.labels not a map (hard error)",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"metadata": map[string]interface{}{
							"labels": "not-a-map",
						},
					},
				},
			},
			true, "nodePool.template.metadata.labels must be a JSON object",
		},
		{
			"nodePool.template.metadata.labels as array (hard error)",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"metadata": map[string]interface{}{
							"labels": []interface{}{"a", "b"},
						},
					},
				},
			},
			true, "nodePool.template.metadata.labels must be a JSON object",
		},
		{
			"valid metadata with labels still passes",
			map[string]interface{}{
				"nodePool": map[string]interface{}{
					"template": map[string]interface{}{
						"metadata": map[string]interface{}{
							"labels": map[string]interface{}{
								"custom-label": "value",
							},
						},
					},
				},
			},
			false, "",
		},
		{
			"ec2NodeClass.amiFamily without amiSelectorTerms",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{"amiFamily": "AL2023"},
			},
			true, "amiFamily requires ec2NodeClass.amiSelectorTerms",
		},
		{
			"ec2NodeClass.amiFamily not a valid family",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"amiFamily":        "Ubuntu",
					"amiSelectorTerms": []interface{}{map[string]interface{}{"id": "ami-0123456789abcdef0"}},
				},
			},
			true, "is not a valid AMI family",
		},
		{
			"ec2NodeClass.amiFamily not a string",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{"amiFamily": 2023},
			},
			true, "ec2NodeClass.amiFamily must be a string",
		},
		{
			"ec2NodeClass.amiFamily with empty amiSelectorTerms",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"amiFamily":        "AL2023",
					"amiSelectorTerms": []interface{}{},
				},
			},
			true, "amiSelectorTerms must not be empty",
		},
		{
			"ec2NodeClass.amiFamily with non-array amiSelectorTerms",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"amiFamily":        "AL2023",
					"amiSelectorTerms": "al2023@latest",
				},
			},
			true, "amiSelectorTerms must be a JSON array",
		},
		{
			"ec2NodeClass.amiFamily Custom without userData",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"amiFamily":        "Custom",
					"amiSelectorTerms": []interface{}{map[string]interface{}{"id": "ami-0123456789abcdef0"}},
				},
			},
			true, "requires ec2NodeClass.userData",
		},
		{
			"ec2NodeClass.amiFamily Custom with userData passes",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"amiFamily":        "Custom",
					"amiSelectorTerms": []interface{}{map[string]interface{}{"id": "ami-0123456789abcdef0"}},
					"userData":         "#!/bin/bash\ntrue",
				},
			},
			false, "",
		},
		{
			"ec2NodeClass.amiFamily with id amiSelectorTerms passes",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"amiFamily":        "AL2023",
					"amiSelectorTerms": []interface{}{map[string]interface{}{"id": "ami-0123456789abcdef0"}},
				},
			},
			false, "",
		},
		{
			"ec2NodeClass.amiSelectorTerms alone still passes",
			map[string]interface{}{
				"ec2NodeClass": map[string]interface{}{
					"amiSelectorTerms": []interface{}{map[string]interface{}{"alias": "al2023@latest"}},
				},
			},
			false, "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, _ := json.Marshal(tt.config)
			params := map[string]string{
				"karpenter_config": string(raw),
			}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

// === karpenter_config edge cases ===

func TestValidateAndMutateParams_KarpenterConfigEdgeCases(t *testing.T) {
	// JSON array instead of object (base64-encoded to bypass raw-JSON detection)
	t.Run("JSON array instead of object", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString([]byte(`[1,2,3]`))
		params := map[string]string{
			"karpenter_config": encoded,
		}
		err := validateAndMutateParams(params, "aws", map[string]string{}, false)
		if err == nil {
			t.Error("expected error for JSON array, got nil")
		}
		if err != nil && !strings.Contains(err.Error(), "invalid karpenter_config JSON") {
			t.Errorf("expected JSON parse error, got: %v", err)
		}
	})

	// Exact boundary: 64KB
	t.Run("exactly 64KB", func(t *testing.T) {
		padding := strings.Repeat("x", 64*1024-30) // account for JSON wrapper overhead
		config := `{"nodePool":{"d":"` + padding + `"}}`
		if len(config) <= 64*1024 {
			params := map[string]string{"karpenter_config": config}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if err != nil && strings.Contains(err.Error(), "exceeds maximum size") {
				t.Errorf("config at/under 64KB should not fail size check: %v", err)
			}
		}
	})
}

// === Tests for additional_karpenter_nodepools_config ===

func TestValidateAndMutateParams_AdditionalKarpenterNodepoolsConfig(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
		errMsg  string
	}{
		{"valid single pool", `[{"name":"gpu"}]`, false, ""},
		{"valid multiple pools", `[{"name":"gpu"},{"name":"high-mem"}]`, false, ""},
		{"empty array", `[]`, false, ""},
		{"missing name", `[{"cpu_limit":4}]`, true, "name is required"},
		{"duplicate names", `[{"name":"gpu"},{"name":"gpu"}]`, true, "duplicate"},
		{"reserved name workload", `[{"name":"workload"}]`, true, "reserved"},
		{"reserved name build", `[{"name":"build"}]`, true, "reserved"},
		{"reserved name default", `[{"name":"default"}]`, true, "reserved"},
		{"reserved name system", `[{"name":"system"}]`, true, "reserved"},
		{"invalid JSON", `[not json]`, true, "invalid karpenter nodepools config"},
		{"invalid pool field", `[{"name":"gpu","cpu_limit":-1}]`, true, "cpu_limit"},
		{"valid ami_id", `[{"name":"gpu","ami_id":"ami-0123456789abcdef0"}]`, false, ""},
		{"invalid ami_id", `[{"name":"gpu","ami_id":"ami-nope"}]`, true, "invalid ami_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"additional_karpenter_nodepools_config": tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
			// On success with non-empty input, result should be base64 encoded
			if err == nil && tt.value != "" && tt.value != "[]" {
				decoded, derr := base64.StdEncoding.DecodeString(params["additional_karpenter_nodepools_config"])
				if derr != nil {
					t.Errorf("output not valid base64: %v", derr)
				}
				var out []interface{}
				if uerr := json.Unmarshal(decoded, &out); uerr != nil {
					t.Errorf("decoded output not valid JSON array: %v", uerr)
				}
			}
		})
	}
}

func TestValidateAndMutateParams_AdditionalKarpenterNodepoolsConfigBase64(t *testing.T) {
	raw := `[{"name":"gpu"}]`
	encoded := base64.StdEncoding.EncodeToString([]byte(raw))
	params := map[string]string{
		"additional_karpenter_nodepools_config": encoded,
	}
	err := validateAndMutateParams(params, "aws", map[string]string{}, false)
	if err != nil {
		t.Errorf("expected no error for base64-encoded input, got: %v", err)
	}
	// Verify output is base64
	decoded, derr := base64.StdEncoding.DecodeString(params["additional_karpenter_nodepools_config"])
	if derr != nil {
		t.Fatalf("output not valid base64: %v", derr)
	}
	var out []interface{}
	if uerr := json.Unmarshal(decoded, &out); uerr != nil {
		t.Errorf("decoded output not valid JSON: %v", uerr)
	}
}

// === Non-AWS rejection for various karpenter_ params ===

func TestValidateAndMutateParams_KarpenterNotAWS_AllParams(t *testing.T) {
	karpenterParams := []string{
		"karpenter_enabled",
		"karpenter_capacity_types",
		"karpenter_cpu_limit",
		"karpenter_config",
		"karpenter_node_labels",
		"karpenter_node_taints",
	}
	for _, param := range karpenterParams {
		t.Run(param, func(t *testing.T) {
			params := map[string]string{param: "some-value"}
			err := validateAndMutateParams(params, "gcp", map[string]string{}, false)
			if err == nil {
				t.Errorf("expected error for %s on non-AWS, got nil", param)
			}
			if err != nil && !strings.Contains(err.Error(), "only supported for AWS") {
				t.Errorf("unexpected error message: %v", err)
			}
		})
	}

	// additional_karpenter_nodepools_config should also be rejected on non-AWS
	t.Run("additional_karpenter_nodepools_config rejected on non-AWS", func(t *testing.T) {
		params := map[string]string{
			"additional_karpenter_nodepools_config": `[{"name":"gpu"}]`,
		}
		err := validateAndMutateParams(params, "gcp", map[string]string{}, false)
		if err == nil {
			t.Error("expected error for additional_karpenter_nodepools_config on non-AWS, got nil")
		}
		if err != nil && !strings.Contains(err.Error(), "only supported for AWS") {
			t.Errorf("unexpected error message: %v", err)
		}
	})
}

// === Pool name format regex ===

func TestKarpenterNodePoolConfigParam_NameFormat(t *testing.T) {
	tests := []struct {
		name     string
		poolName string
		wantErr  bool
	}{
		{"valid lowercase", "gpu", false},
		{"valid with dash", "high-mem", false},
		{"valid with numbers", "pool1", false},
		{"valid max length 63", strings.Repeat("a", 63), false},
		{"too long 64", strings.Repeat("a", 64), true},
		{"starts with number", "1pool", true},
		{"starts with dash", "-pool", true},
		{"uppercase", "GPU", true},
		{"contains underscore", "my_pool", true},
		{"contains dot", "my.pool", true},
		{"single char", "a", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := KarpenterNodePoolConfigParam{Name: tt.poolName}
			err := p.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("name=%q: got err=%v, wantErr=%v", tt.poolName, err, tt.wantErr)
			}
		})
	}
}

// === All reserved pool names ===

func TestKarpenterNodePoolConfigParam_AllReservedNames(t *testing.T) {
	reserved := []string{"workload", "build", "default", "system"}
	for _, name := range reserved {
		t.Run(name, func(t *testing.T) {
			p := KarpenterNodePoolConfigParam{Name: name}
			err := p.Validate()
			if err == nil {
				t.Errorf("name=%q should be reserved, got no error", name)
			}
			if err != nil && !strings.Contains(err.Error(), "reserved") {
				t.Errorf("expected 'reserved' in error, got: %v", err)
			}
		})
	}
}

// === Pool-level field validations ===

func TestKarpenterNodePoolConfigParam_PoolFields(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	intPtr := func(i int) *int { return &i }

	tests := []struct {
		name    string
		param   KarpenterNodePoolConfigParam
		wantErr bool
		errMsg  string
	}{
		// CapacityTypes
		{"capacity: valid on-demand", KarpenterNodePoolConfigParam{Name: "test", CapacityTypes: strPtr("on-demand")}, false, ""},
		{"capacity: valid spot", KarpenterNodePoolConfigParam{Name: "test", CapacityTypes: strPtr("spot")}, false, ""},
		{"capacity: valid both", KarpenterNodePoolConfigParam{Name: "test", CapacityTypes: strPtr("on-demand,spot")}, false, ""},
		{"capacity: invalid", KarpenterNodePoolConfigParam{Name: "test", CapacityTypes: strPtr("reserved")}, true, "invalid capacity type"},

		// Arch
		{"arch: valid amd64", KarpenterNodePoolConfigParam{Name: "test", Arch: strPtr("amd64")}, false, ""},
		{"arch: valid arm64", KarpenterNodePoolConfigParam{Name: "test", Arch: strPtr("arm64")}, false, ""},
		{"arch: valid both", KarpenterNodePoolConfigParam{Name: "test", Arch: strPtr("amd64,arm64")}, false, ""},
		{"arch: invalid", KarpenterNodePoolConfigParam{Name: "test", Arch: strPtr("x86")}, true, "invalid arch"},

		// CpuLimit
		{"cpu: valid", KarpenterNodePoolConfigParam{Name: "test", CpuLimit: intPtr(4)}, false, ""},
		{"cpu: zero", KarpenterNodePoolConfigParam{Name: "test", CpuLimit: intPtr(0)}, true, "cpu_limit must be positive"},
		{"cpu: negative", KarpenterNodePoolConfigParam{Name: "test", CpuLimit: intPtr(-1)}, true, "cpu_limit must be positive"},

		// MemoryLimitGb
		{"memory: valid", KarpenterNodePoolConfigParam{Name: "test", MemoryLimitGb: intPtr(16)}, false, ""},
		{"memory: zero", KarpenterNodePoolConfigParam{Name: "test", MemoryLimitGb: intPtr(0)}, true, "memory_limit_gb must be positive"},
		{"memory: negative", KarpenterNodePoolConfigParam{Name: "test", MemoryLimitGb: intPtr(-1)}, true, "memory_limit_gb must be positive"},

		// ConsolidateAfter
		{"consolidate: valid 30s", KarpenterNodePoolConfigParam{Name: "test", ConsolidateAfter: strPtr("30s")}, false, ""},
		{"consolidate: valid 5m", KarpenterNodePoolConfigParam{Name: "test", ConsolidateAfter: strPtr("5m")}, false, ""},
		{"consolidate: valid 1h", KarpenterNodePoolConfigParam{Name: "test", ConsolidateAfter: strPtr("1h")}, false, ""},
		{"consolidate: invalid", KarpenterNodePoolConfigParam{Name: "test", ConsolidateAfter: strPtr("abc")}, true, "consolidate_after"},

		// NodeExpiry
		{"expiry: valid 720h", KarpenterNodePoolConfigParam{Name: "test", NodeExpiry: strPtr("720h")}, false, ""},
		{"expiry: valid Never", KarpenterNodePoolConfigParam{Name: "test", NodeExpiry: strPtr("Never")}, false, ""},
		{"expiry: invalid 30m", KarpenterNodePoolConfigParam{Name: "test", NodeExpiry: strPtr("30m")}, true, "node_expiry"},

		// ConsolidationPolicy
		{"policy: WhenEmpty", KarpenterNodePoolConfigParam{Name: "test", ConsolidationPolicy: strPtr("WhenEmpty")}, false, ""},
		{"policy: WhenEmptyOrUnderutilized", KarpenterNodePoolConfigParam{Name: "test", ConsolidationPolicy: strPtr("WhenEmptyOrUnderutilized")}, false, ""},
		{"policy: invalid", KarpenterNodePoolConfigParam{Name: "test", ConsolidationPolicy: strPtr("Always")}, true, "consolidation_policy"},

		// VolumeType
		{"volume: gp2", KarpenterNodePoolConfigParam{Name: "test", VolumeType: strPtr("gp2")}, false, ""},
		{"volume: gp3", KarpenterNodePoolConfigParam{Name: "test", VolumeType: strPtr("gp3")}, false, ""},
		{"volume: io1", KarpenterNodePoolConfigParam{Name: "test", VolumeType: strPtr("io1")}, false, ""},
		{"volume: io2", KarpenterNodePoolConfigParam{Name: "test", VolumeType: strPtr("io2")}, false, ""},
		{"volume: invalid", KarpenterNodePoolConfigParam{Name: "test", VolumeType: strPtr("standard")}, true, "volume_type"},

		// Disk
		{"disk: valid", KarpenterNodePoolConfigParam{Name: "test", Disk: intPtr(20)}, false, ""},
		{"disk: zero", KarpenterNodePoolConfigParam{Name: "test", Disk: intPtr(0)}, false, ""},
		{"disk: negative", KarpenterNodePoolConfigParam{Name: "test", Disk: intPtr(-1)}, true, "disk must be non-negative"},

		// Weight (supplementing existing tests)
		{"weight: negative", KarpenterNodePoolConfigParam{Name: "test", Weight: intPtr(-1)}, true, "weight must be 0-100"},

		// Labels edge cases
		{"labels: empty key", KarpenterNodePoolConfigParam{Name: "test", Labels: strPtr("=value")}, true, "invalid label"},
		{"labels: empty value", KarpenterNodePoolConfigParam{Name: "test", Labels: strPtr("key=")}, true, "invalid label"},
		{"labels: reserved convox.io/nodepool", KarpenterNodePoolConfigParam{Name: "test", Labels: strPtr("convox.io/nodepool=custom")}, true, "Convox-reserved label"},
		{"labels: reserved among others", KarpenterNodePoolConfigParam{Name: "test", Labels: strPtr("ok=fine,convox.io/nodepool=x")}, true, "Convox-reserved label"},
		{"labels: non-reserved ok", KarpenterNodePoolConfigParam{Name: "test", Labels: strPtr("team=backend,env=prod")}, false, ""},

		// AmiID
		{"ami_id: valid 8 hex", KarpenterNodePoolConfigParam{Name: "test", AmiID: strPtr("ami-0123abcd")}, false, ""},
		{"ami_id: valid 17 hex", KarpenterNodePoolConfigParam{Name: "test", AmiID: strPtr("ami-0123456789abcdef0")}, false, ""},
		{"ami_id: missing prefix", KarpenterNodePoolConfigParam{Name: "test", AmiID: strPtr("0123456789abcdef0")}, true, "invalid ami_id"},
		{"ami_id: non-hex character", KarpenterNodePoolConfigParam{Name: "test", AmiID: strPtr("ami-0123456789abcdefz")}, true, "invalid ami_id"},
		{"ami_id: uppercase hex", KarpenterNodePoolConfigParam{Name: "test", AmiID: strPtr("ami-0123ABCD")}, true, "invalid ami_id"},
		{"ami_id: length between 8 and 17", KarpenterNodePoolConfigParam{Name: "test", AmiID: strPtr("ami-0123456789ab")}, true, "invalid ami_id"},
		{"ami_id: empty", KarpenterNodePoolConfigParam{Name: "test", AmiID: strPtr("")}, true, "invalid ami_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.param.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

// === KarpenterNodePools slice validation ===

func TestKarpenterNodePools_Validate(t *testing.T) {
	tests := []struct {
		name    string
		pools   KarpenterNodePools
		wantErr bool
		errMsg  string
	}{
		{"empty slice", KarpenterNodePools{}, false, ""},
		{"single valid", KarpenterNodePools{{Name: "gpu"}}, false, ""},
		{"multiple valid", KarpenterNodePools{{Name: "gpu"}, {Name: "high-mem"}}, false, ""},
		{"duplicate names", KarpenterNodePools{{Name: "gpu"}, {Name: "gpu"}}, true, "duplicate"},
		{"one invalid", KarpenterNodePools{{Name: ""}}, true, "name is required"},
		{"valid then invalid", KarpenterNodePools{{Name: "gpu"}, {Name: ""}}, true, "name is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.pools.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

// === Tests for karpenter_auth_mode one-way lock and dependency ===

func TestValidateAndMutateParams_KarpenterAuthMode(t *testing.T) {
	tests := []struct {
		name          string
		params        map[string]string
		currentParams map[string]string
		wantErr       bool
		errMsg        string
	}{
		{
			"disabling karpenter_auth_mode once enabled is a hard error",
			map[string]string{"karpenter_auth_mode": "false"},
			map[string]string{"karpenter_auth_mode": "true"},
			true,
			"karpenter_auth_mode cannot be disabled once enabled",
		},
		{
			"enabling karpenter_enabled without karpenter_auth_mode anywhere is an error",
			map[string]string{"karpenter_enabled": "true"},
			map[string]string{},
			true,
			"karpenter_enabled=true requires karpenter_auth_mode=true",
		},
		{
			"enabling karpenter_enabled when current karpenter_auth_mode is false is an error",
			map[string]string{"karpenter_enabled": "true"},
			map[string]string{"karpenter_auth_mode": "false"},
			true,
			"karpenter_enabled=true requires karpenter_auth_mode=true",
		},
		{
			"both karpenter_auth_mode=true and karpenter_enabled=true in same call is allowed",
			map[string]string{"karpenter_auth_mode": "true", "karpenter_enabled": "true"},
			map[string]string{},
			false,
			"",
		},
		{
			"karpenter_enabled=true with karpenter_auth_mode=true in same call succeeds when auth_mode already applied",
			map[string]string{"karpenter_auth_mode": "true", "karpenter_enabled": "true"},
			map[string]string{"karpenter_auth_mode": "true"},
			false,
			"",
		},
		{
			"karpenter_enabled=true when current karpenter_auth_mode is already true succeeds",
			map[string]string{"karpenter_enabled": "true"},
			map[string]string{"karpenter_auth_mode": "true"},
			false,
			"",
		},
		{
			"setting karpenter_auth_mode=true from false is allowed",
			map[string]string{"karpenter_auth_mode": "true"},
			map[string]string{"karpenter_auth_mode": "false"},
			false,
			"",
		},
		{
			"setting karpenter_auth_mode=true when not previously set is allowed",
			map[string]string{"karpenter_auth_mode": "true"},
			map[string]string{},
			false,
			"",
		},
		{
			"karpenter_auth_mode=true is idempotent (already true, setting true again)",
			map[string]string{"karpenter_auth_mode": "true"},
			map[string]string{"karpenter_auth_mode": "true"},
			false,
			"",
		},
		{
			"empty karpenter_auth_mode when enabled is blocked (one-way bypass prevention)",
			map[string]string{"karpenter_auth_mode": ""},
			map[string]string{"karpenter_auth_mode": "true"},
			true,
			"requires an explicit value",
		},
		{
			"non-AWS rejection takes precedence over auth_mode check",
			map[string]string{"karpenter_auth_mode": "true"},
			map[string]string{},
			true,
			"only supported for AWS",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := "aws"
			// The non-AWS test case
			if tt.name == "non-AWS rejection takes precedence over auth_mode check" {
				provider = "gcp"
			}
			err := validateAndMutateParams(tt.params, provider, tt.currentParams, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

func TestValidateAndMutateParams_EksAccessEntries(t *testing.T) {
	tests := []struct {
		name          string
		params        map[string]string
		currentParams map[string]string
		provider      string
		wantErr       bool
		errMsg        string
	}{
		{
			"disabling eks_access_entries once enabled is rejected",
			map[string]string{"eks_access_entries": "false"},
			map[string]string{"eks_access_entries": "true"},
			"aws",
			true,
			"eks_access_entries cannot be disabled once enabled",
		},
		{
			"enabling eks_access_entries from false is allowed",
			map[string]string{"eks_access_entries": "true"},
			map[string]string{"eks_access_entries": "false"},
			"aws",
			false,
			"",
		},
		{
			"enabling eks_access_entries when not previously set is allowed",
			map[string]string{"eks_access_entries": "true"},
			map[string]string{},
			"aws",
			false,
			"",
		},
		{
			"eks_access_entries=true is idempotent",
			map[string]string{"eks_access_entries": "true"},
			map[string]string{"eks_access_entries": "true"},
			"aws",
			false,
			"",
		},
		{
			"empty eks_access_entries when enabled is blocked",
			map[string]string{"eks_access_entries": ""},
			map[string]string{"eks_access_entries": "true"},
			"aws",
			true,
			"requires an explicit value",
		},
		{
			"invalid eks_access_entries value is rejected",
			map[string]string{"eks_access_entries": "banana"},
			map[string]string{},
			"aws",
			true,
			"must be 'true' or 'false'",
		},
		{
			"eks_access_entries on non-AWS provider is rejected",
			map[string]string{"eks_access_entries": "true"},
			map[string]string{},
			"gcp",
			true,
			"unknown parameter",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAndMutateParams(tt.params, tt.provider, tt.currentParams, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

func TestValidateAndMutateParams_KarpenterNonDedicatedNodeGroups(t *testing.T) {
	dedicatedTrue := `[{"type":"m5.large","dedicated":true,"label":"gpu"}]`
	dedicatedFalse := `[{"type":"m5.large","dedicated":false}]`
	noDedicatedField := `[{"type":"m5.large"}]`
	mixedGroups := `[{"type":"m5.large","dedicated":true,"label":"gpu"},{"type":"c5.xlarge"}]`
	dedicatedTrueB64 := base64.StdEncoding.EncodeToString([]byte(dedicatedTrue))
	dedicatedFalseB64 := base64.StdEncoding.EncodeToString([]byte(dedicatedFalse))
	noDedicatedFieldB64 := base64.StdEncoding.EncodeToString([]byte(noDedicatedField))

	tests := []struct {
		name          string
		params        map[string]string
		currentParams map[string]string
		wantErr       bool
		errMsg        string
	}{
		{
			"enabling karpenter with non-dedicated current node groups is an error",
			map[string]string{"karpenter_enabled": "true"},
			map[string]string{"karpenter_auth_mode": "true", "additional_node_groups_config": dedicatedFalseB64},
			true,
			"dedicated=true",
		},
		{
			"enabling karpenter with dedicated current node groups succeeds",
			map[string]string{"karpenter_enabled": "true"},
			map[string]string{"karpenter_auth_mode": "true", "additional_node_groups_config": dedicatedTrueB64},
			false,
			"",
		},
		{
			"enabling karpenter with node groups missing dedicated field is an error",
			map[string]string{"karpenter_enabled": "true"},
			map[string]string{"karpenter_auth_mode": "true", "additional_node_groups_config": noDedicatedFieldB64},
			true,
			"dedicated=true",
		},
		{
			"enabling karpenter with dedicated=true in new config succeeds",
			map[string]string{
				"karpenter_enabled":             "true",
				"additional_node_groups_config": dedicatedTrue,
			},
			map[string]string{"karpenter_auth_mode": "true"},
			false,
			"",
		},
		{
			"enabling karpenter with dedicated=false in new config is an error",
			map[string]string{
				"karpenter_enabled":             "true",
				"additional_node_groups_config": dedicatedFalse,
			},
			map[string]string{"karpenter_auth_mode": "true"},
			true,
			"dedicated=true",
		},
		{
			"new config overrides current params (new config has dedicated=true)",
			map[string]string{
				"karpenter_enabled":             "true",
				"additional_node_groups_config": dedicatedTrue,
			},
			map[string]string{"karpenter_auth_mode": "true", "additional_node_groups_config": noDedicatedFieldB64},
			false,
			"",
		},
		{
			"mixed groups where one lacks dedicated is an error",
			map[string]string{"karpenter_enabled": "true"},
			map[string]string{"karpenter_auth_mode": "true", "additional_node_groups_config": base64.StdEncoding.EncodeToString([]byte(mixedGroups))},
			true,
			"dedicated=true",
		},
		{
			"no additional node groups with karpenter succeeds",
			map[string]string{"karpenter_enabled": "true"},
			map[string]string{"karpenter_auth_mode": "true"},
			false,
			"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAndMutateParams(tt.params, "aws", tt.currentParams, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

func TestValidateAndMutateParams_KarpenterReenableValidation(t *testing.T) {
	tests := []struct {
		name          string
		params        map[string]string
		currentParams map[string]string
		wantErr       bool
		errMsg        string
	}{
		{
			"stale invalid capacity_types in currentParams caught on re-enable",
			map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"},
			map[string]string{"karpenter_auth_mode": "true", "karpenter_capacity_types": "INVALID"},
			true,
			"invalid karpenter capacity type",
		},
		{
			"stale invalid cpu_limit in currentParams caught on re-enable",
			map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"},
			map[string]string{"karpenter_auth_mode": "true", "karpenter_cpu_limit": "-5"},
			true,
			"karpenter_cpu_limit must be a positive integer",
		},
		{
			"stale invalid build_imds_hop_limit in currentParams caught on re-enable",
			map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"},
			map[string]string{"karpenter_auth_mode": "true", "karpenter_build_imds_hop_limit": "-5"},
			true,
			"karpenter_build_imds_hop_limit must be an integer from 0 to 64",
		},
		{
			"stale invalid build_imds_tokens in currentParams caught on re-enable",
			map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"},
			map[string]string{"karpenter_auth_mode": "true", "karpenter_build_imds_tokens": "banana"},
			true,
			"must be 'optional' or 'required'",
		},
		{
			"stale invalid build_disruption_budget_nodes in currentParams caught on re-enable",
			map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"},
			map[string]string{"karpenter_auth_mode": "true", "karpenter_build_disruption_budget_nodes": "200%"},
			true,
			"karpenter_build_disruption_budget_nodes must be a node count or a percentage",
		},
		{
			"valid currentParams pass re-enable validation",
			map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"},
			map[string]string{"karpenter_auth_mode": "true", "karpenter_capacity_types": "on-demand"},
			false,
			"",
		},
		{
			"explicit param in call overrides stale currentParam",
			map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true", "karpenter_capacity_types": "spot"},
			map[string]string{"karpenter_auth_mode": "true", "karpenter_capacity_types": "INVALID"},
			false,
			"",
		},
		{
			"injected keys are not sent to params after validation",
			map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"},
			map[string]string{"karpenter_auth_mode": "true", "karpenter_capacity_types": "on-demand"},
			false,
			"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Copy params so we can check for cleanup
			paramsCopy := make(map[string]string)
			for k, v := range tt.params {
				paramsCopy[k] = v
			}
			err := validateAndMutateParams(paramsCopy, "aws", tt.currentParams, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}

	// Verify injected keys are cleaned up and NOT present in params after validation
	t.Run("injected keys cleaned up from params", func(t *testing.T) {
		params := map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"}
		currentParams := map[string]string{"karpenter_auth_mode": "true", "karpenter_capacity_types": "on-demand", "karpenter_cpu_limit": "100"}
		err := validateAndMutateParams(params, "aws", currentParams, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, exists := params["karpenter_capacity_types"]; exists {
			t.Error("injected key karpenter_capacity_types should have been removed from params after validation")
		}
		if _, exists := params["karpenter_cpu_limit"]; exists {
			t.Error("injected key karpenter_cpu_limit should have been removed from params after validation")
		}
	})
}

func TestValidateAndMutateParams_BuildImdsParamsNotLaunchTemplateConflict(t *testing.T) {
	// The build-only IMDS params must NOT be in ltParams, so setting them with
	// karpenter_enabled=true on a non-HA rack is accepted. currentParams supplies
	// high_availability=false (read by the gate) and karpenter_auth_mode=true.
	params := map[string]string{
		"karpenter_enabled":              "true",
		"karpenter_build_imds_tokens":    "required",
		"karpenter_build_imds_hop_limit": "1",
	}
	currentParams := map[string]string{"high_availability": "false", "karpenter_auth_mode": "true"}
	if err := validateAndMutateParams(params, "aws", currentParams, false); err != nil {
		t.Errorf("build IMDS params alongside karpenter_enabled=true on non-HA rack should be accepted, got: %v", err)
	}
}

func TestCheckRackNameRegex(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
		errMsg  string
	}{
		{"valid short name", "myrack", false, ""},
		{"valid with numbers", "rack123", false, ""},
		{"valid with hyphens", "my-rack-1", false, ""},
		{"valid 26 chars", "abcdefghijklmnopqrstuvwxyz", false, ""},
		{"too long 27 chars", "abcdefghijklmnopqrstuvwxyza", true, "26 characters"},
		{"starts with digit", "1rack", true, "must start with a lowercase letter"},
		{"starts with hyphen", "-rack", true, "must start with a lowercase letter"},
		{"uppercase letters", "MyRack", true, "must start with a lowercase letter"},
		{"special characters", "my_rack", true, "must start with a lowercase letter"},
		{"empty string", "", true, "must start with a lowercase letter"},
		{"single char", "a", false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkRackNameRegex(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("name=%q: got err=%v, wantErr=%v", tt.input, err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("name=%q: error %q does not contain %q", tt.input, err.Error(), tt.errMsg)
				}
			}
		})
	}
}

func TestAdditionalNodeGroups_Validate_AutoAssignIdsFromZero(t *testing.T) {
	ngs := AdditionalNodeGroups{
		{Type: "m5.large"},
		{Type: "c5.xlarge"},
	}
	if err := ngs.Validate("aws"); err != nil {
		t.Fatal(err)
	}
	if ngs[0].Id == nil || *ngs[0].Id != 0 {
		t.Errorf("expected first id=0, got %v", ngs[0].Id)
	}
	if ngs[1].Id == nil || *ngs[1].Id != 1 {
		t.Errorf("expected second id=1, got %v", ngs[1].Id)
	}
}

func TestValidateAndMutateParams_PreserveExistingNodeGroupIds(t *testing.T) {
	id5 := 5
	lbl := "gpu"
	existingWithId := AdditionalNodeGroups{{Type: "g6.xlarge", Id: &id5, Dedicated: boolPtr(true), Label: &lbl}}
	existingWithIdJSON, _ := json.Marshal(existingWithId)
	existingWithIdB64 := base64.StdEncoding.EncodeToString(existingWithIdJSON)

	existingNoId := `[{"type":"g6.xlarge","dedicated":true,"label":"gpu"}]`
	existingNoIdB64 := base64.StdEncoding.EncodeToString([]byte(existingNoId))

	tests := []struct {
		name          string
		newConfig     string
		currentConfig string
		wantId        int
	}{
		{
			"preserves existing id from currentParams",
			`[{"type":"g6.xlarge","dedicated":true,"label":"gpu"}]`,
			existingWithIdB64,
			5,
		},
		{
			"legacy config without id gets 0-based index",
			`[{"type":"g6.xlarge","dedicated":true,"label":"gpu"}]`,
			existingNoIdB64,
			0,
		},
		{
			"no currentParams — auto-assigns 0-based",
			`[{"type":"g6.xlarge","dedicated":true,"label":"gpu"}]`,
			"",
			0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"additional_node_groups_config": tt.newConfig,
			}
			currentParams := map[string]string{}
			if tt.currentConfig != "" {
				currentParams["additional_node_groups_config"] = tt.currentConfig
			}

			if err := validateAndMutateParams(params, "aws", currentParams, false); err != nil {
				t.Fatal(err)
			}

			// Decode the result
			decoded, err := base64.StdEncoding.DecodeString(params["additional_node_groups_config"])
			if err != nil {
				t.Fatal(err)
			}
			var result AdditionalNodeGroups
			if err := json.Unmarshal(decoded, &result); err != nil {
				t.Fatal(err)
			}
			if len(result) != 1 {
				t.Fatalf("expected 1 node group, got %d", len(result))
			}
			if result[0].Id == nil {
				t.Fatal("expected non-nil id")
			}
			if *result[0].Id != tt.wantId {
				t.Errorf("expected id=%d, got id=%d", tt.wantId, *result[0].Id)
			}
		})
	}
}

func TestAdditionalNodeGroups_ZonesRoundTrip(t *testing.T) {
	t.Run("zones survives re-marshal", func(t *testing.T) {
		params := map[string]string{
			"additional_node_groups_config": `[{"type":"Standard_D2s_v3","zones":"1,2"}]`,
		}
		if err := validateAndMutateParams(params, "azure", map[string]string{}, false); err != nil {
			t.Fatal(err)
		}
		decoded, err := base64.StdEncoding.DecodeString(params["additional_node_groups_config"])
		if err != nil {
			t.Fatal(err)
		}
		var result AdditionalNodeGroups
		if err := json.Unmarshal(decoded, &result); err != nil {
			t.Fatal(err)
		}
		if result[0].Zones == nil || *result[0].Zones != "1,2" {
			t.Errorf("expected zones=1,2 to survive, got %v", result[0].Zones)
		}
	})

	t.Run("no zones emits no zones key", func(t *testing.T) {
		params := map[string]string{
			"additional_node_groups_config": `[{"type":"m5.large"}]`,
		}
		if err := validateAndMutateParams(params, "aws", map[string]string{}, false); err != nil {
			t.Fatal(err)
		}
		decoded, err := base64.StdEncoding.DecodeString(params["additional_node_groups_config"])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(decoded), "zones") {
			t.Errorf("expected no zones key, got %s", decoded)
		}
	})
}

func TestAdditionalNodeGroups_CapacityTypePerProvider(t *testing.T) {
	tests := []struct {
		name         string
		provider     string
		capacityType string
		wantErr      bool
	}{
		{"aws rejects Regular", "aws", "Regular", true},
		{"aws rejects Spot", "aws", "Spot", true},
		{"aws accepts SPOT", "aws", "SPOT", false},
		{"aws accepts ON_DEMAND", "aws", "ON_DEMAND", false},
		{"azure accepts Regular", "azure", "Regular", false},
		{"azure accepts SPOT", "azure", "SPOT", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"additional_node_groups_config": `[{"type":"m5.large","capacity_type":"` + tt.capacityType + `"}]`,
			}
			err := validateAndMutateParams(params, tt.provider, map[string]string{}, false)
			if tt.wantErr && err == nil {
				t.Errorf("expected rejection of capacity_type=%s on %s", tt.capacityType, tt.provider)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error for capacity_type=%s on %s: %v", tt.capacityType, tt.provider, err)
			}
		})
	}
}

func TestAdditionalNodeGroups_DuplicateIdRejected(t *testing.T) {
	params := map[string]string{
		"additional_node_groups_config": `[{"id":1,"type":"m5.large"},{"id":1,"type":"c5.large"}]`,
	}
	err := validateAndMutateParams(params, "aws", map[string]string{}, false)
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("expected duplicate id rejection, got %v", err)
	}
}

func TestKarpenterNodePoolConfigParam_DedicatedJSONRoundtrip(t *testing.T) {
	tests := []struct {
		name          string
		input         string
		wantDedicated *bool
		wantJSON      string
	}{
		{
			"dedicated true roundtrips",
			`[{"name":"gpu","dedicated":true}]`,
			boolPtr(true),
			`true`,
		},
		{
			"dedicated false roundtrips",
			`[{"name":"gpu","dedicated":false}]`,
			boolPtr(false),
			`false`,
		},
		{
			"dedicated absent stays nil",
			`[{"name":"gpu"}]`,
			nil,
			"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var npCfgs KarpenterNodePools
			if err := json.Unmarshal([]byte(tt.input), &npCfgs); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if len(npCfgs) != 1 {
				t.Fatalf("expected 1 pool, got %d", len(npCfgs))
			}

			got := npCfgs[0].Dedicated
			if tt.wantDedicated == nil {
				if got != nil {
					t.Errorf("expected nil Dedicated, got %v", *got)
				}
			} else {
				if got == nil {
					t.Fatalf("expected Dedicated=%v, got nil", *tt.wantDedicated)
				}
				if *got != *tt.wantDedicated {
					t.Errorf("expected Dedicated=%v, got %v", *tt.wantDedicated, *got)
				}
			}

			data, err := json.Marshal(npCfgs)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}

			if tt.wantDedicated == nil {
				if strings.Contains(string(data), `"dedicated"`) {
					t.Errorf("nil dedicated should be omitted from JSON, got: %s", data)
				}
			} else {
				if !strings.Contains(string(data), `"dedicated":`+tt.wantJSON) {
					t.Errorf("expected JSON to contain dedicated:%s, got: %s", tt.wantJSON, data)
				}
			}
		})
	}
}

func TestKarpenterNodePoolConfigParam_AmiIDJSONRoundtrip(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantAmiID string
	}{
		{"ami_id roundtrips", `[{"name":"gpu","ami_id":"ami-0123456789abcdef0"}]`, "ami-0123456789abcdef0"},
		{"ami_id absent stays nil", `[{"name":"gpu"}]`, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var npCfgs KarpenterNodePools
			if err := json.Unmarshal([]byte(tt.input), &npCfgs); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if len(npCfgs) != 1 {
				t.Fatalf("expected 1 pool, got %d", len(npCfgs))
			}

			got := npCfgs[0].AmiID
			if tt.wantAmiID == "" {
				if got != nil {
					t.Errorf("expected nil AmiID, got %v", *got)
				}
			} else {
				if got == nil {
					t.Fatalf("expected AmiID=%s, got nil", tt.wantAmiID)
				}
				if *got != tt.wantAmiID {
					t.Errorf("expected AmiID=%s, got %s", tt.wantAmiID, *got)
				}
			}

			data, err := json.Marshal(npCfgs)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}

			if tt.wantAmiID == "" {
				if strings.Contains(string(data), `"ami_id"`) {
					t.Errorf("nil ami_id should be omitted from JSON, got: %s", data)
				}
			} else {
				if !strings.Contains(string(data), `"ami_id":"`+tt.wantAmiID+`"`) {
					t.Errorf("expected JSON to contain ami_id:%s, got: %s", tt.wantAmiID, data)
				}
			}
		})
	}
}

func TestValidateAndMutateParams_KarpenterDedicatedNodepools(t *testing.T) {
	tests := []struct {
		name    string
		params  map[string]string
		wantErr bool
	}{
		{
			"dedicated true passes validation",
			map[string]string{
				"additional_karpenter_nodepools_config": `[{"name":"gpu","dedicated":true}]`,
			},
			false,
		},
		{
			"dedicated false passes validation",
			map[string]string{
				"additional_karpenter_nodepools_config": `[{"name":"gpu","dedicated":false}]`,
			},
			false,
		},
		{
			"dedicated absent passes validation",
			map[string]string{
				"additional_karpenter_nodepools_config": `[{"name":"gpu"}]`,
			},
			false,
		},
		{
			"dedicated true with taints passes validation",
			map[string]string{
				"additional_karpenter_nodepools_config": `[{"name":"gpu","dedicated":true,"taints":"nvidia.com/gpu=true:NoSchedule"}]`,
			},
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAndMutateParams(tt.params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateAndMutateParams_EmptyParamRejection(t *testing.T) {
	tests := []struct {
		name    string
		param   string
		value   string
		wantErr bool
		errMsg  string
	}{
		{"empty karpenter_arch", "karpenter_arch", "", true, "requires an explicit value"},
		{"whitespace karpenter_arch", "karpenter_arch", "  ", true, "requires an explicit value"},
		{"empty karpenter_capacity_types", "karpenter_capacity_types", "", true, "requires an explicit value"},
		{"empty karpenter_build_capacity_types", "karpenter_build_capacity_types", "", true, "requires an explicit value"},
		{"empty karpenter_cpu_limit", "karpenter_cpu_limit", "", true, "requires an explicit value"},
		{"empty karpenter_memory_limit_gb", "karpenter_memory_limit_gb", "", true, "requires an explicit value"},
		{"empty karpenter_build_cpu_limit", "karpenter_build_cpu_limit", "", true, "requires an explicit value"},
		{"empty karpenter_build_memory_limit_gb", "karpenter_build_memory_limit_gb", "", true, "requires an explicit value"},
		{"empty karpenter_build_imds_hop_limit", "karpenter_build_imds_hop_limit", "", true, "requires an explicit value"},
		{"empty karpenter_consolidate_after", "karpenter_consolidate_after", "", true, "requires an explicit value"},
		{"empty karpenter_build_consolidate_after", "karpenter_build_consolidate_after", "", true, "requires an explicit value"},
		{"empty karpenter_node_expiry", "karpenter_node_expiry", "", true, "requires an explicit value"},
		{"empty karpenter_disruption_budget_nodes", "karpenter_disruption_budget_nodes", "", true, "requires an explicit value"},
		{"empty karpenter_build_disruption_budget_nodes", "karpenter_build_disruption_budget_nodes", "", true, "requires an explicit value"},
		{"empty karpenter_auth_mode", "karpenter_auth_mode", "", true, "requires an explicit value"},
		{"empty karpenter_enabled", "karpenter_enabled", "", true, "requires an explicit value"},
		// Non-karpenter params also rejected when empty
		{"empty idle_timeout", "idle_timeout", "", true, "requires an explicit value"},
		{"empty node_type", "node_type", "", true, "requires an explicit value"},
		{"empty node_disk", "node_disk", "", true, "requires an explicit value"},
		{"empty fluentd_memory", "fluentd_memory", "", true, "requires an explicit value"},
		{"empty k8s_version", "k8s_version", "", true, "managed internally"},
		{"empty node_capacity_type", "node_capacity_type", "", true, "requires an explicit value"},
		// Valid values still pass
		{"valid karpenter_arch", "karpenter_arch", "amd64", false, ""},
		{"valid karpenter_cpu_limit", "karpenter_cpu_limit", "100", false, ""},
		{"valid idle_timeout", "idle_timeout", "7200", false, ""},
		{"valid node_type", "node_type", "t3.large", false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{tt.param: tt.value}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("param %s=%q: got err=%v, wantErr=%v", tt.param, tt.value, err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

func TestValidateAndMutateParams_EmptyClearableParams(t *testing.T) {
	// These params have valid "clear to empty" semantics and must NOT be rejected.
	clearable := []struct {
		name  string
		param string
	}{
		{"tags", "tags"},
		{"schedule_rack_scale_down with pair", "schedule_rack_scale_down"},
		{"karpenter_node_labels", "karpenter_node_labels"},
		{"karpenter_node_taints", "karpenter_node_taints"},
		{"karpenter_build_node_labels", "karpenter_build_node_labels"},
		{"karpenter_instance_families", "karpenter_instance_families"},
		{"karpenter_instance_sizes", "karpenter_instance_sizes"},
		{"karpenter_build_instance_families", "karpenter_build_instance_families"},
		{"karpenter_build_instance_sizes", "karpenter_build_instance_sizes"},
		{"karpenter_build_imds_tokens", "karpenter_build_imds_tokens"},
	}

	for _, tt := range clearable {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{tt.param: ""}
			// Schedule params must be paired — send both empty
			if tt.param == "schedule_rack_scale_down" {
				params["schedule_rack_scale_up"] = ""
			}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if err != nil {
				t.Errorf("param %s=\"\" should be allowed (clearable), got err: %v", tt.param, err)
			}
		})
	}
}

func TestValidateAndMutateParams_SchedulePairValidation(t *testing.T) {
	tests := []struct {
		name    string
		params  map[string]string
		wantErr bool
		errMsg  string
	}{
		{
			"both set",
			map[string]string{
				"schedule_rack_scale_down": "0 18 * * 5",
				"schedule_rack_scale_up":   "0 0 * * 0",
			},
			false, "",
		},
		{
			"both empty (clear schedule)",
			map[string]string{
				"schedule_rack_scale_down": "",
				"schedule_rack_scale_up":   "",
			},
			false, "",
		},
		{
			"only down set",
			map[string]string{
				"schedule_rack_scale_down": "0 18 * * 5",
			},
			true, "schedule_rack_scale_down",
		},
		{
			"only up set",
			map[string]string{
				"schedule_rack_scale_up": "0 0 * * 0",
			},
			true, "schedule_rack_scale_up",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAndMutateParams(tt.params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("got err=%v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr && err != nil && tt.errMsg != "" {
				if !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errMsg)
				}
			}
		})
	}
}

func TestValidateAndMutateParams_InstallOnlyParams(t *testing.T) {
	installOnly := []string{
		"high_availability",
		"private",
		"cidr",
		"vpc_id",
		"internet_gateway_id",
		"private_subnets_ids",
		"public_subnets_ids",
		"availability_zones",
		"region",
	}

	for _, param := range installOnly {
		t.Run(param, func(t *testing.T) {
			params := map[string]string{param: "anything"}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if err == nil {
				t.Errorf("param %s should be blocked post-install, got nil error", param)
			}
			if err != nil && !strings.Contains(err.Error(), "can only be set during rack installation") {
				t.Errorf("error %q does not contain expected message", err.Error())
			}
		})

		// Also test empty value — should still be blocked (install-only, not just non-empty)
		t.Run(param+"_empty", func(t *testing.T) {
			params := map[string]string{param: ""}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if err == nil {
				t.Errorf("param %s=\"\" should be blocked post-install, got nil error", param)
			}
			if err != nil && !strings.Contains(err.Error(), "can only be set during rack installation") {
				t.Errorf("error %q does not contain expected message", err.Error())
			}
		})
	}
}

func TestValidateAndMutateParams_K8sResourceQuantity(t *testing.T) {
	tests := []struct {
		name    string
		param   string
		value   string
		wantErr bool
	}{
		{"cpu millicores", "contour_cpu_request", "100m", false},
		{"memory MiB", "envoy_memory_request", "256Mi", false},
		{"memory GiB", "envoy_memory_request", "1Gi", false},
		{"decimal cpu", "envoy_cpu_request", "0.5", false},
		{"decimal with unit", "envoy_memory_request", "1.5Gi", false},
		{"bare integer", "envoy_memory_request", "512", false},
		{"KiB", "envoy_memory_request", "100Ki", false},
		{"TiB", "envoy_memory_request", "2Ti", false},

		{"reject text", "contour_cpu_request", "abc", true},
		{"reject lowercase unit", "envoy_memory_request", "256mi", true},
		{"reject SI decimal", "envoy_memory_request", "1GB", true},
		{"reject space", "envoy_cpu_request", "100 m", true},
		{"reject unit only", "contour_cpu_request", "Mi", true},
		{"reject negative", "envoy_cpu_request", "-1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{tt.param: tt.value}
			err := validateAndMutateParams(params, "aws", map[string]string{}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("%s=%q: got err=%v, wantErr=%v", tt.param, tt.value, err, tt.wantErr)
			}
		})
	}
}

func TestValidateAndMutateParams_K8sResourceClearable(t *testing.T) {
	clearable := []string{"contour_cpu_request", "envoy_cpu_request", "envoy_memory_request"}
	for _, p := range clearable {
		t.Run(p+"/empty_accepted", func(t *testing.T) {
			err := validateAndMutateParams(map[string]string{p: ""}, "aws", map[string]string{}, false)
			if err != nil {
				t.Errorf("param %s=\"\" should be clearable, got: %v", p, err)
			}
		})
	}
}

func boolPtr(b bool) *bool { return &b }

func TestValidateAndMutateParams_KarpenterDisruptionWindow(t *testing.T) {
	cases := []struct {
		name    string
		params  map[string]string
		current map[string]string
		reject  bool
	}{
		{"both set", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "8h"}, nil, false},
		{"lowercase day names", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * mon-fri", "karpenter_disruption_block_duration": "8h"}, nil, false},
		{"weekly complement", map[string]string{"karpenter_disruption_block_schedule": "0 13 * * SAT", "karpenter_disruption_block_duration": "164h"}, nil, false},
		{"macro", map[string]string{"karpenter_disruption_block_schedule": "@weekly", "karpenter_disruption_block_duration": "100h"}, nil, false},
		{"minutes", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * *", "karpenter_disruption_block_duration": "90m"}, nil, false},
		{"zero padded fields", map[string]string{"karpenter_disruption_block_schedule": "00 09 * * MON-FRI", "karpenter_disruption_block_duration": "8h"}, nil, false},
		{"nightly window", map[string]string{"karpenter_disruption_block_schedule": "30 22 * * *", "karpenter_disruption_block_duration": "7h30m"}, nil, false},

		{"schedule alone", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI"}, nil, true},
		{"duration alone", map[string]string{"karpenter_disruption_block_duration": "8h"}, nil, true},
		{"monthly macro", map[string]string{"karpenter_disruption_block_schedule": "@monthly", "karpenter_disruption_block_duration": "8h"}, nil, true},
		{"day of month restricted", map[string]string{"karpenter_disruption_block_schedule": "0 9 1 * *", "karpenter_disruption_block_duration": "8h"}, nil, true},
		{"month restricted", map[string]string{"karpenter_disruption_block_schedule": "0 9 * 3 *", "karpenter_disruption_block_duration": "8h"}, nil, true},
		{"six fields", map[string]string{"karpenter_disruption_block_schedule": "0 0 9 * * MON", "karpenter_disruption_block_duration": "8h"}, nil, true},
		{"every two hours", map[string]string{"karpenter_disruption_block_schedule": "30 */2 * * *", "karpenter_disruption_block_duration": "20h"}, nil, true},
		{"hourly cron", map[string]string{"karpenter_disruption_block_schedule": "0 * * * *", "karpenter_disruption_block_duration": "2h"}, nil, true},
		{"every minute", map[string]string{"karpenter_disruption_block_schedule": "* * * * *", "karpenter_disruption_block_duration": "23h"}, nil, true},
		{"hour range", map[string]string{"karpenter_disruption_block_schedule": "0 9-17 * * *", "karpenter_disruption_block_duration": "8h"}, nil, true},
		{"minute out of range", map[string]string{"karpenter_disruption_block_schedule": "60 9 * * *", "karpenter_disruption_block_duration": "8h"}, nil, true},
		{"hour out of range", map[string]string{"karpenter_disruption_block_schedule": "0 24 * * *", "karpenter_disruption_block_duration": "8h"}, nil, true},
		{"quote in schedule", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * SAT\"", "karpenter_disruption_block_duration": "8h"}, nil, true},
		{"zero duration", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "0h"}, nil, true},
		{"bad duration unit", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "1d"}, nil, true},
		{"daily schedule reaches next firing", map[string]string{"karpenter_disruption_block_schedule": "0 4 * * *", "karpenter_disruption_block_duration": "164h"}, nil, true},
		{"weekly schedule reaches next firing", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON", "karpenter_disruption_block_duration": "168h"}, nil, true},
		{"weekday range reaches next firing", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "72h"}, nil, true},
		{"weekday list reaches next firing", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * 0,6", "karpenter_disruption_block_duration": "100h"}, nil, true},
		{"weekday step reaches next firing", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * */2", "karpenter_disruption_block_duration": "100h"}, nil, true},

		{"duration edited against stored schedule", map[string]string{"karpenter_disruption_block_duration": "6h"},
			map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "8h"}, false},
		{"clearing one leaves the other stored", map[string]string{"karpenter_disruption_block_duration": ""},
			map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "8h"}, true},
		{"clearing both", map[string]string{"karpenter_disruption_block_schedule": "", "karpenter_disruption_block_duration": ""},
			map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "8h"}, false},

		{"window with stored karpenter_config budgets", map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "8h"},
			map[string]string{"karpenter_config": base64.StdEncoding.EncodeToString([]byte(`{"nodePool":{"disruption":{"budgets":[{"nodes":"5"}]}}}`))}, true},
		{"karpenter_config budgets with stored window", map[string]string{"karpenter_config": `{"nodePool":{"disruption":{"budgets":[{"nodes":"5"}]}}}`},
			map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "8h"}, true},
		{"karpenter_config without budgets", map[string]string{"karpenter_config": `{"nodePool":{"disruption":{"consolidateAfter":"24h"}}}`},
			map[string]string{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "8h"}, false},
		{"stored config budgets untouched by an unrelated set", map[string]string{"karpenter_cpu_limit": "200"},
			map[string]string{"karpenter_config": base64.StdEncoding.EncodeToString([]byte(`{"nodePool":{"disruption":{"budgets":[{"nodes":"5"}]}}}`)), "karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "8h"}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			current := tc.current
			if current == nil {
				current = map[string]string{}
			}
			err := validateAndMutateParams(tc.params, "aws", current, false)
			if tc.reject && err == nil {
				t.Fatalf("expected rejection, got nil")
			}
			if !tc.reject && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateAndMutateParams_SystemNodeMinCountPerAZ(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"valid 1", "1", false},
		{"valid 2", "2", false},
		{"above the old Karpenter ceiling", "11", false},
		{"at the ceiling", "100", false},
		{"above the ceiling", "101", true},
		{"far above the ceiling", "500", true},
		{"zero", "0", true},
		{"negative", "-1", true},
		{"not a number", "abc", true},
		{"decimal", "1.5", true},
		{"empty string", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{
				"karpenter_enabled":                      "true",
				"karpenter_system_node_min_count_per_az": tt.value,
			}
			err := validateAndMutateParams(params, "aws", map[string]string{"karpenter_auth_mode": "true"}, false)
			if (err != nil) != tt.wantErr {
				t.Errorf("karpenter_system_node_min_count_per_az=%q: got err=%v, wantErr=%v", tt.value, err, tt.wantErr)
			}
		})
	}

	t.Run("stale out-of-range value is caught on re-enable", func(t *testing.T) {
		params := map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"}
		current := map[string]string{
			"karpenter_auth_mode":                    "true",
			"karpenter_system_node_min_count_per_az": "500",
		}
		err := validateAndMutateParams(params, "aws", current, false)
		if err == nil || !strings.Contains(err.Error(), "karpenter_system_node_min_count_per_az must be an integer from 1 to 100") {
			t.Errorf("a stored value above the ceiling should be rejected on re-enable, got %v", err)
		}
	})

	t.Run("a valid stored value is not forwarded on re-enable", func(t *testing.T) {
		params := map[string]string{"karpenter_enabled": "true", "karpenter_auth_mode": "true"}
		current := map[string]string{
			"karpenter_auth_mode":                    "true",
			"karpenter_system_node_min_count_per_az": "3",
		}
		if err := validateAndMutateParams(params, "aws", current, false); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, ok := params["karpenter_system_node_min_count_per_az"]; ok {
			t.Error("the injected key should be removed before UpdateParams")
		}
	})
}
