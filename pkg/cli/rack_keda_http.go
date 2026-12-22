package cli

import (
	"fmt"
	"strings"

	"github.com/convox/convox/pkg/rack"
)

func paramAfterSet(params, currentParams map[string]string, key string) bool {
	v, ok := params[key]
	if !ok {
		v = currentParams[key]
	}
	return strings.EqualFold(v, "true")
}

func validateKedaHttpParams(params, currentParams map[string]string) error {
	if paramAfterSet(params, currentParams, "keda_enable") || !paramAfterSet(params, currentParams, "keda_http_enable") {
		return nil
	}

	if params["keda_http_enable"] == "true" {
		return fmt.Errorf("keda_http_enable=true requires keda_enable=true. Set both: convox rack params set keda_enable=true keda_http_enable=true")
	}

	if _, ok := params["keda_enable"]; ok {
		return fmt.Errorf("keda_enable=false also turns off the KEDA HTTP add-on. Set both: convox rack params set keda_enable=false keda_http_enable=false")
	}

	return nil
}

// checkKedaHttpInUse refuses to turn the add-on off while services route through it, since their hostnames would stop answering.
func checkKedaHttpInUse(r rack.Rack, params, currentParams map[string]string) error {
	if params["keda_http_enable"] != "false" || !strings.EqualFold(currentParams["keda_http_enable"], "true") {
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
		return fmt.Errorf("services still use scale.autoscale.http: %s\n  Without the add-on their hostnames stop answering. Remove the trigger and deploy each app first, or use --force to turn it off anyway", strings.Join(used, ", "))
	}

	return nil
}
