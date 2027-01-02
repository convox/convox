package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/convox/convox/pkg/rack"
)

// checkKedaHttpInUse refuses a change that stops requests from reaching the add-on while services scale on it.
func checkKedaHttpInUse(r rack.Rack, params, currentParams map[string]string) error {
	off := params["keda_http_enable"] == "false"
	contour := params["router_type"] == "contour" && currentParams["router_type"] != "contour"

	if on, _ := strconv.ParseBool(currentParams["keda_http_enable"]); !on || (!off && !contour) {
		return nil
	}

	client, err := r.Client()
	if err != nil {
		return err
	}

	as, err := client.AppList()
	if err != nil {
		return fmt.Errorf("could not check which services use scale.autoscale.http: %w. Use --force to skip the check", err)
	}

	used := []string{}

	for i := range as {
		ss, err := client.ServiceList(as[i].Name)
		if err != nil {
			return fmt.Errorf("could not check which services of %s use scale.autoscale.http: %w. Use --force to skip the check", as[i].Name, err)
		}

		for j := range ss {
			if a := ss[j].Autoscale; a != nil && (a.HttpConcurrency > 0 || a.HttpRequestRate > 0) {
				used = append(used, fmt.Sprintf("%s/%s", as[i].Name, ss[j].Name))
			}
		}
	}

	if len(used) > 0 {
		if !off {
			return fmt.Errorf("services still use scale.autoscale.http: %s\n  The trigger does not work with router_type=contour, which sends requests straight to the service. Remove it and deploy each app first, or use --force to change the router anyway", strings.Join(used, ", "))
		}
		return fmt.Errorf("services still use scale.autoscale.http: %s\n  Without the add-on their hostnames stop answering. Remove the trigger and deploy each app first, or use --force to turn it off anyway", strings.Join(used, ", "))
	}

	return nil
}
