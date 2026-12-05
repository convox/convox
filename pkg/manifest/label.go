package manifest

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/validate/content"
)

type Labels map[string]string

func (m *Manifest) ValidateLabels() error {
	errs := m.validateLabels()
	if len(errs) == 0 {
		return nil
	}

	messages := []string{}
	for _, err := range errs {
		messages = append(messages, err.Error())
	}

	return fmt.Errorf("validation errors:\n%s", strings.Join(messages, "\n"))
}

func (m *Manifest) validateLabels() []error {
	errs := invalidLabels("", m.Labels, nil)

	for i := range m.Services {
		s := &m.Services[i]
		errs = append(errs, invalidLabels(fmt.Sprintf("service %s: ", s.Name), s.Labels, m.Labels)...)
	}

	return errs
}

func invalidLabels(prefix string, labels, inherited Labels) []error {
	errs := []error{}

	for _, k := range slices.Sorted(maps.Keys(labels)) {
		v := labels[k]
		if iv, ok := inherited[k]; ok && iv == v {
			continue
		}

		// yamlScalar in provider/k8s trims these from a key when it renders it
		key := strings.TrimRight(k, " \t\r\n\u0085\u2028\u2029")

		if reasons := content.IsLabelKey(key); len(reasons) > 0 {
			errs = append(errs, fmt.Errorf("%slabel key %q is not a valid Kubernetes label key: %s", prefix, k, strings.Join(reasons, "; ")))
		}

		if reasons := content.IsLabelValue(v); len(reasons) > 0 {
			errs = append(errs, fmt.Errorf("%slabel %s value %q is not a valid Kubernetes label value: %s", prefix, key, v, strings.Join(reasons, "; ")))
		}
	}

	return errs
}
