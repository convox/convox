package rack

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/sdk"
)

// EnvoyGatewayVersion is the first rack version that can serve traffic through Envoy Gateway.
const EnvoyGatewayVersion = "3.26.3"

var rackRouterTimeout = 30 * time.Second

// RouterDowngradeError refuses a move below EnvoyGatewayVersion while Envoy Gateway is wanted or serving, and while it is installed unless force is set.
func RouterDowngradeError(target, routerType string, router *structs.SystemRouter, force bool) error {
	if target == "" || !VersionLessThan(target, EnvoyGatewayVersion) {
		return nil
	}

	if strings.ToLower(strings.TrimSpace(routerType)) == "envoy-gateway" {
		return fmt.Errorf(
			"cannot downgrade to %s while router_type=envoy-gateway is set.\n"+
				"  Set router_type=nginx first: convox rack params set router_type=nginx",
			target)
	}

	if router != nil && router.Type != "" && router.Type != "contour" {
		if force && router.Type == "nginx" && router.ServingNginx() {
			return nil
		}

		return fmt.Errorf(
			"cannot downgrade to %s while Envoy Gateway is installed or serving.\n"+
				"  Set router_type=nginx and wait until convox rack no longer shows Router Type, about 15 minutes after traffic returns to nginx, "+
				"or pass --force once convox rack shows Router Type nginx (removing envoy-gateway)",
			target)
	}

	return nil
}

func rackRouter(endpoint string) (*structs.SystemRouter, error) {
	if strings.TrimSpace(endpoint) == "" {
		return nil, fmt.Errorf("the rack has no API endpoint")
	}

	c, err := sdk.New(endpoint)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), rackRouterTimeout)
	defer cancel()

	s, err := c.WithContext(ctx).SystemGet()
	if err != nil {
		return nil, err
	}

	if s == nil {
		return nil, nil
	}

	return s.Router, nil
}

func (t Terraform) reconcileRouterMigration(release string) (notice string, err error) {
	vars, err := t.vars()
	if err != nil {
		return "", err
	}

	if strings.ToLower(strings.TrimSpace(vars["router_migration"])) != "complete" || strings.ToLower(strings.TrimSpace(vars["router_type"])) != "envoy-gateway" {
		return "", nil
	}

	endpoint := t.endpoint
	if endpoint == "" {
		endpoint = t.stateAPIEndpoint()
	}

	var reason string

	if endpoint == "" {
		reason = "the rack has no API endpoint yet"
	} else if router, err := rackRouter(endpoint); err != nil {
		reason = "the rack API did not answer"
	} else if !router.ServingEnvoyGateway() {
		reason = "Envoy Gateway does not serve every router Service yet"
	} else {
		return "", nil
	}

	vars["router_migration"] = "auto"

	if err := t.update(release, vars); err != nil {
		return "", err
	}

	return fmt.Sprintf("NOTICE: router_migration=complete was applied as auto: %s. nginx stays installed; set router_migration=complete again once convox rack shows Router Type envoy-gateway (nginx standby)\n", reason), nil
}

func (t Terraform) stateAPIEndpoint() string {
	dir, err := t.settingsDirectory()
	if err != nil {
		return ""
	}

	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	defer func() { _ = os.Chdir(wd) }()

	if err := os.Chdir(dir); err != nil {
		return ""
	}

	data, err := t.ctx.Execute("terraform", "output", "-json")
	if err != nil {
		return ""
	}

	var output map[string]struct {
		Sensitive bool
		Type      string
		Value     string
	}

	if err := json.Unmarshal(data, &output); err != nil {
		return ""
	}

	return strings.TrimSpace(output["api"].Value)
}

func (t Terraform) checkRouterDowngrade(version string, force bool) error {
	router, err := rackRouter(t.endpoint)
	if err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: could not read the rack router before the downgrade: %v\n", err)
	} else if router != nil && router.Type == "" {
		fmt.Fprintf(os.Stderr, "WARNING: could not read the rack router before the downgrade: %s\n", router.Message)
	}

	routerType := ""
	if vars, err := t.vars(); err == nil {
		routerType = vars["router_type"]
	}

	return RouterDowngradeError(version, routerType, router, force)
}
