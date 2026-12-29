package rackparams

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/convox/convox/pkg/structs"
)

var routerTypeValues = map[string][]string{
	"aws":   {"nginx", "contour", "envoy-gateway"},
	"gcp":   {"nginx", "envoy-gateway"},
	"azure": {"nginx", "envoy-gateway"},
	"do":    {"nginx"},
	"metal": {"nginx", "envoy-gateway"},
}

var routerMigrationValues = []string{"auto", "hold", "force", "complete"}

// RouterType is the router a stored router_type value selects.
func RouterType(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" || v == "null" {
		return "nginx"
	}
	return v
}

func routerBool(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "false"
	}
	if b, err := strconv.ParseBool(v); err == nil {
		return strconv.FormatBool(b)
	}
	return strings.ToLower(v)
}

func quotedChoices(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = "'" + v + "'"
	}
	if len(quoted) == 1 {
		return quoted[0]
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " or " + quoted[len(quoted)-1]
}

func (c *checker) validateRouterParams(params, currentParams map[string]string, provider string) error {
	types, ok := routerTypeValues[provider]
	if !ok {
		types = routerTypeValues["aws"]
	}

	if v, has := params["router_type"]; has {
		v = strings.ToLower(strings.TrimSpace(v))
		if provider == "do" && v == "envoy-gateway" {
			return refuse(RuleUnsupportedProvider, []string{"router_type"}, nil, "param 'router_type' value 'envoy-gateway' is not available on DigitalOcean racks")
		}
		if !slices.Contains(types, v) {
			return invalid("router_type", "param 'router_type' must be %s", quotedChoices(types))
		}
		params["router_type"] = v
	}

	if v, has := params["router_migration"]; has {
		v = strings.ToLower(strings.TrimSpace(v))
		if !slices.Contains(routerMigrationValues, v) {
			return invalid("router_migration", "param 'router_migration' must be %s", quotedChoices(routerMigrationValues))
		}
		params["router_migration"] = v
	}

	current := RouterType(currentParams["router_type"])

	effective := current
	if v, has := params["router_type"]; has {
		effective = v
	}

	if (current == "contour" && effective == "envoy-gateway") || (current == "envoy-gateway" && effective == "contour") {
		return refuse(RuleNeedsEarlierUpdate, []string{"router_type"}, map[string]string{"router_type": "nginx"}, "cannot change router_type from %s to %s directly.\n"+
			"  Set router_type=nginx first: convox rack params set router_type=nginx", current, effective)
	}

	if params["router_migration"] == "complete" && len(params) > 1 {
		return refuse(RuleNeedsOwnUpdate, []string{"router_migration"}, nil, "router_migration=complete must be set on its own: convox rack params set router_migration=complete")
	}

	if _, has := params["router_migration"]; !has && effective != current {
		stored := strings.ToLower(strings.TrimSpace(currentParams["router_migration"]))
		if stored != "" && stored != "null" && stored != "auto" {
			params["router_migration"] = "auto"
			c.messages = append(c.messages, Message{Level: LevelNotice, Params: []string{"router_type", "router_migration"}, Text: fmt.Sprintf("router_migration was %s, set to auto for this router_type change", stored)})
		}
	}

	if effective != "envoy-gateway" {
		return nil
	}

	nginxConfig, has := params["nginx_additional_config"]
	if !has {
		nginxConfig = currentParams["nginx_additional_config"]
	}
	if v := strings.TrimSpace(nginxConfig); v != "" && v != "null" {
		c.warn([]string{"router_type", "nginx_additional_config"}, "nginx_additional_config is not applied by envoy-gateway. Traffic does not switch while it is set, unless router_migration=force")
	}

	ciphers, has := params["ssl_ciphers"]
	if !has {
		ciphers = currentParams["ssl_ciphers"]
	}
	if _, unsupported := structs.EnvoyCiphers(ciphers); len(unsupported) > 0 {
		c.warn([]string{"router_type", "ssl_ciphers"}, "ssl_ciphers not supported by envoy-gateway are left out: %s. Traffic does not switch while any of them is set, unless router_migration=force", strings.Join(unsupported, ":"))
	}

	if v, has := params["proxy_protocol"]; has && routerBool(v) != routerBool(currentParams["proxy_protocol"]) {
		c.warn([]string{"router_type", "proxy_protocol"}, "Changing proxy_protocol while router_type=envoy-gateway interrupts new connections briefly: the load balancer and Envoy Gateway apply it at different moments. Plan this change during a maintenance window.")
	}

	return nil
}
