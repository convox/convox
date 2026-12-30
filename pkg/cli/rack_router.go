package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/convox/convox/pkg/rack"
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

func routerTypeOf(v string) string {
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

const routerStatusMax = 20

func routerTypeLine(r *structs.SystemRouter) string {
	if r.Type == "" && r.Message != "" {
		return "unknown"
	}

	wanted := routerTypeOf(r.Type)

	if len(r.Gateways) == 0 {
		return wanted
	}

	serving := r.Gateways[0].Serving
	parts := make([]string, len(r.Gateways))
	mixed := false

	for i, g := range r.Gateways {
		parts[i] = g.Name + " " + g.Serving
		if g.Serving != serving || g.Serving == "mixed" {
			mixed = true
		}
	}

	if mixed {
		return fmt.Sprintf("mixed (%s)", strings.Join(parts, ", "))
	}

	migration := r.Migration
	if migration != "auto" && migration != "force" && migration != "complete" {
		migration = "hold"
	}

	switch {
	case wanted == "envoy-gateway" && serving == "nginx" && migration == "hold":
		return "nginx (envoy-gateway on hold)"
	case wanted == "envoy-gateway" && serving == "nginx":
		return "nginx (envoy-gateway building)"
	case wanted == "envoy-gateway" && serving == "envoy-gateway" && migration == "complete":
		return "envoy-gateway"
	case wanted == "envoy-gateway" && serving == "envoy-gateway":
		return "envoy-gateway (nginx standby)"
	case wanted == "nginx" && serving == "nginx":
		return "nginx (removing envoy-gateway)"
	case wanted == serving:
		return wanted
	default:
		return fmt.Sprintf("%s (switching to %s)", serving, wanted)
	}
}

func routerStatusLines(r *structs.SystemRouter) string {
	ready, total := 0, 0
	for _, g := range r.Gateways {
		ready += g.RoutesReady
		total += g.RoutesTotal
	}

	var summary []string

	if total > 0 {
		summary = append(summary, fmt.Sprintf("%d/%d routes ready", ready, total))
	}

	if n := len(r.Blocked); n > 0 {
		summary = append(summary, fmt.Sprintf("%d blocked", n))
	}

	if n := len(r.Warnings); n == 1 {
		summary = append(summary, "1 warning")
	} else if n > 1 {
		summary = append(summary, fmt.Sprintf("%d warnings", n))
	}

	var lines []string

	if len(summary) > 0 {
		lines = append(lines, strings.Join(summary, ", "))
	}

	if r.Message != "" {
		lines = append(lines, r.Message)
	}

	items := append([]string{}, r.Blocked...)
	for _, w := range r.Warnings {
		items = append(items, "warning: "+w)
	}
	for _, n := range r.Notes {
		items = append(items, "note: "+n)
	}

	if len(items) > routerStatusMax {
		lines = append(lines, items[:routerStatusMax]...)
		lines = append(lines, fmt.Sprintf("%d more, see convox api get /system", len(items)-routerStatusMax))
	} else {
		lines = append(lines, items...)
	}

	return strings.Join(lines, "\n")
}

type routerRequest struct{ Type, Migration string }

func newRouterRequest(params map[string]string) routerRequest {
	return routerRequest{
		Type:      strings.ToLower(strings.TrimSpace(params["router_type"])),
		Migration: strings.ToLower(strings.TrimSpace(params["router_migration"])),
	}
}

func (q routerRequest) needsRack() bool {
	return q.Type == "envoy-gateway" || q.Migration != ""
}

func (q routerRequest) subject() string {
	if q.Type == "envoy-gateway" {
		return "router_type=envoy-gateway"
	}
	return "router_migration"
}

func (q routerRequest) checkRack(s *structs.System) error {
	if s == nil {
		s = &structs.System{}
	}

	if rack.VersionLessThan(s.Version, rack.EnvoyGatewayVersion) {
		return fmt.Errorf("%s requires rack version %s or later; this rack runs %s", q.subject(), rack.EnvoyGatewayVersion, s.Version)
	}

	if q.Migration == "complete" && !s.Router.ServingEnvoyGateway() {
		return errors.New("router_migration=complete requires Envoy Gateway to serve every router Service.\n" +
			"  Run convox rack and wait for Router Type envoy-gateway (nginx standby)")
	}

	return nil
}

func routerOptInNotice(params, currentParams map[string]string) string {
	migration, has := params["router_migration"]
	if !has {
		migration = currentParams["router_migration"]
	}

	if strings.ToLower(strings.TrimSpace(migration)) == "hold" {
		return "NOTICE: Envoy Gateway installs beside nginx. Traffic stays on nginx while router_migration=hold. Run convox rack to follow progress"
	}

	return "NOTICE: Envoy Gateway installs beside nginx, and traffic moves to it once every route is ready. Run convox rack to follow progress"
}

func validateRouterParams(params, currentParams map[string]string, provider string) error {
	types, ok := routerTypeValues[provider]
	if !ok {
		types = routerTypeValues["aws"]
	}

	if v, has := params["router_type"]; has {
		v = strings.ToLower(strings.TrimSpace(v))
		if provider == "do" && v == "envoy-gateway" {
			return errors.New("param 'router_type' value 'envoy-gateway' is not available on DigitalOcean racks")
		}
		if !slices.Contains(types, v) {
			return fmt.Errorf("param 'router_type' must be %s", quotedChoices(types))
		}
		params["router_type"] = v
	}

	if v, has := params["router_migration"]; has {
		v = strings.ToLower(strings.TrimSpace(v))
		if !slices.Contains(routerMigrationValues, v) {
			return fmt.Errorf("param 'router_migration' must be %s", quotedChoices(routerMigrationValues))
		}
		params["router_migration"] = v
	}

	current := routerTypeOf(currentParams["router_type"])

	effective := current
	if v, has := params["router_type"]; has {
		effective = v
	}

	if (current == "contour" && effective == "envoy-gateway") || (current == "envoy-gateway" && effective == "contour") {
		return fmt.Errorf("cannot change router_type from %s to %s directly.\n"+
			"  Set router_type=nginx first: convox rack params set router_type=nginx", current, effective)
	}

	if params["router_migration"] == "complete" && len(params) > 1 {
		return errors.New("router_migration=complete must be set on its own: convox rack params set router_migration=complete")
	}

	if _, has := params["router_migration"]; !has && effective != current {
		stored := strings.ToLower(strings.TrimSpace(currentParams["router_migration"]))
		if stored != "" && stored != "null" && stored != "auto" {
			params["router_migration"] = "auto"
			fmt.Fprintf(os.Stderr, "NOTICE: router_migration was %s, set to auto for this router_type change\n", stored)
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
		fmt.Fprintf(os.Stderr, "WARNING: nginx_additional_config is not applied by envoy-gateway. Traffic does not switch while it is set, unless router_migration=force\n")
	}

	ciphers, has := params["ssl_ciphers"]
	if !has {
		ciphers = currentParams["ssl_ciphers"]
	}
	if _, unsupported := structs.EnvoyCiphers(ciphers); len(unsupported) > 0 {
		fmt.Fprintf(os.Stderr, "WARNING: ssl_ciphers not supported by envoy-gateway are left out: %s. Traffic does not switch while any of them is set, unless router_migration=force\n", strings.Join(unsupported, ":"))
	}

	if v, has := params["proxy_protocol"]; has && routerBool(v) != routerBool(currentParams["proxy_protocol"]) {
		fmt.Fprintf(os.Stderr, "WARNING: Changing proxy_protocol while router_type=envoy-gateway interrupts new connections briefly: the load balancer and Envoy Gateway apply it at different moments. Plan this change during a maintenance window.\n")
	}

	return nil
}
