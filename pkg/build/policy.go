package build

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/convox/convox/pkg/common"
)

type policySelector struct {
	Identifier string `json:"identifier"`
	MatchType  string `json:"match_type"`
}

type policyRule struct {
	Action   string         `json:"action"`
	Selector policySelector `json:"selector"`
}

// writeSourcePolicy writes a BuildKit policy that refuses images of the rack registry outside repository. The last matching rule wins.
func writeSourcePolicy(repository string) (string, error) {
	rack, own := common.AppRepositoryRules(repository)

	data, err := json.Marshal(map[string][]policyRule{"rules": {
		{Action: "DENY", Selector: policySelector{Identifier: rack, MatchType: "REGEX"}},
		{Action: "ALLOW", Selector: policySelector{Identifier: own, MatchType: "REGEX"}},
	}})
	if err != nil {
		return "", err
	}

	f, err := os.CreateTemp("", "source-policy-*.json")
	if err != nil {
		return "", err
	}

	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}

	return f.Name(), f.Close()
}

func (bk *BuildKit) policyError(bb *Build, err error) error {
	if len(bk.policy) == 0 || !strings.Contains(bb.logs.String(), "denied by policy") {
		return err
	}

	return fmt.Errorf("an image in this build belongs to another app, which is not allowed while build_registry_scope=app: use an image of %s or one outside the rack registry", bb.App)
}
