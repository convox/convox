package cli

import (
	"strings"
	"testing"
)

const webhookTestKey = "5257a869e7ecebeda32affa62cdca3fa37e8c0a98c3f2db5a8f5da3b2a3e9c4e"

func webhookTestKeys(n int) string {
	return strings.TrimSuffix(strings.Repeat(webhookTestKey+",", n), ",")
}

func TestValidateAndMutateParams_WebhookSigningKeyFormat(t *testing.T) {
	placeholder := strings.Repeat("0", 64)

	tests := []struct {
		name    string
		value   string
		force   bool
		wantErr string
	}{
		{"one key", webhookTestKey, false, ""},
		{"rotation pair", webhookTestKeys(2), false, ""},
		{"four keys", webhookTestKeys(4), false, ""},
		{"spaces around the comma", webhookTestKey + " , " + webhookTestKey, false, ""},
		{"placeholder", placeholder, false, "known placeholder"},
		{"placeholder with force", placeholder, true, "known placeholder"},
		{"too short", "deadbeefcafe", false, "too short"},
		{"uppercase", strings.ToUpper(webhookTestKey), false, "non-hex character"},
		{"five keys", webhookTestKeys(5), false, "at most 4 keys"},
		{"trailing comma", webhookTestKey + ",", false, "empty key in list"},
		{"blank", " ", false, "requires an explicit value"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := map[string]string{"webhook_signing_key": tt.value}
			err := validateAndMutateParams(params, "aws", map[string]string{}, tt.force)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("expected %q to be accepted, got: %v", tt.value, err)
				}
				if params["webhook_signing_key"] != tt.value {
					t.Errorf("value changed to %q", params["webhook_signing_key"])
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tt.wantErr, err)
			}
		})
	}

	for _, provider := range []string{"aws", "gcp", "azure", "do", "metal", "local"} {
		t.Run("refused on "+provider, func(t *testing.T) {
			params := map[string]string{"webhook_signing_key": placeholder}
			if err := validateAndMutateParams(params, provider, map[string]string{}, false); err == nil {
				t.Fatal("expected the placeholder key to be refused")
			}
		})
	}

	t.Run("stored key not checked", func(t *testing.T) {
		params := map[string]string{"rotate_api_password": "true"}
		current := map[string]string{"webhook_signing_key": "deadbeefcafe"}
		if err := validateAndMutateParams(params, "aws", current, false); err != nil {
			t.Fatalf("expected a call without the key to pass, got: %v", err)
		}
	})
}
