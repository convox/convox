package k8s

import (
	"fmt"
	"strings"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/structs"
	ac "k8s.io/api/core/v1"
)

const (
	SandboxLabel   = structs.SandboxLabel
	SandboxIDLabel = "convox.com/sandbox-id"

	gvisorDefaultMemoryLimit = "1Gi"
)

func (p *Provider) runtimeClassAllowed(name string) bool {
	for _, rc := range p.SandboxRuntimeClasses {
		if rc == name {
			return true
		}
	}
	return false
}

func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// Raw sockets allow packet crafting and spoofing on the node's network.
var sandboxDroppedCapabilities = []ac.Capability{"NET_RAW"}

// Privilege escalation stays allowed: the sandbox images rely on sudo.
func hardenSandboxPod(s *ac.PodSpec) {
	off := false
	s.AutomountServiceAccountToken = &off
	if s.SecurityContext == nil {
		s.SecurityContext = &ac.PodSecurityContext{}
	}
	s.SecurityContext.SeccompProfile = &ac.SeccompProfile{Type: ac.SeccompProfileTypeRuntimeDefault}
	for i := range s.Containers {
		c := &s.Containers[i]
		if c.SecurityContext == nil {
			c.SecurityContext = &ac.SecurityContext{}
		}
		if c.SecurityContext.Capabilities == nil {
			c.SecurityContext.Capabilities = &ac.Capabilities{}
		}
		for _, cap := range sandboxDroppedCapabilities {
			if !hasCapability(c.SecurityContext.Capabilities.Drop, cap) {
				c.SecurityContext.Capabilities.Drop = append(c.SecurityContext.Capabilities.Drop, cap)
			}
		}
	}
}

func hasCapability(list []ac.Capability, c ac.Capability) bool {
	for _, x := range list {
		if x == c {
			return true
		}
	}
	return false
}

// The API server cuts a generateName at this length before it adds its suffix.
const maxGenerateName = 58

// The AWS network policy agent applies one rule set to all pods whose names match up to the last dash, so each sandbox pod gets a segment of its own.
func sandboxPodGenerateName(service string) (string, error) {
	id, err := common.RandomString(12)
	if err != nil {
		return "", err
	}
	if limit := maxGenerateName - len(id) - 2; len(service) > limit {
		service = strings.TrimRight(service[:limit], ".")
	}
	return fmt.Sprintf("%s-%s-", service, id), nil
}
