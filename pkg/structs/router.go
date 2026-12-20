package structs

import "strings"

var envoyCipherNames = map[string]bool{
	"ECDHE-ECDSA-AES128-GCM-SHA256": true,
	"ECDHE-RSA-AES128-GCM-SHA256":   true,
	"ECDHE-ECDSA-AES256-GCM-SHA384": true,
	"ECDHE-RSA-AES256-GCM-SHA384":   true,
	"ECDHE-ECDSA-CHACHA20-POLY1305": true,
	"ECDHE-RSA-CHACHA20-POLY1305":   true,
	"ECDHE-ECDSA-AES128-SHA":        true,
	"ECDHE-RSA-AES128-SHA":          true,
	"AES128-GCM-SHA256":             true,
	"AES128-SHA":                    true,
	"ECDHE-ECDSA-AES256-SHA":        true,
	"ECDHE-RSA-AES256-SHA":          true,
	"AES256-GCM-SHA384":             true,
	"AES256-SHA":                    true,
}

// EnvoyCiphers splits an ssl_ciphers value into the names Envoy Gateway accepts and the names it does not.
func EnvoyCiphers(ciphers string) (supported, unsupported []string) {
	if strings.TrimSpace(ciphers) == "null" {
		return nil, nil
	}

	seen := map[string]bool{}

	for _, name := range strings.Split(ciphers, ":") {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true

		if envoyCipherNames[name] {
			supported = append(supported, name)
		} else {
			unsupported = append(unsupported, name)
		}
	}

	return supported, unsupported
}
