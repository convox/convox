package manifest_test

import (
	"strings"
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/stretchr/testify/require"
)

func TestServiceAccountTokenLoad(t *testing.T) {
	m, err := manifest.Load([]byte(`services:
  web:
    volumeOptions:
      - serviceAccountToken:
          id: snowflake
          audience: ${AUDIENCE}
          expirationSeconds: 7200
          mountPath: /var/run/secrets/snowflake
`), map[string]string{"AUDIENCE": "snowflakecomputing.com"})
	require.NoError(t, err)
	require.NoError(t, m.Validate())
	require.Equal(t, []manifest.VolumeOption{{
		ServiceAccountToken: &manifest.VolumeServiceAccountToken{
			Id:                "snowflake",
			Audience:          "snowflakecomputing.com",
			ExpirationSeconds: 7200,
			MountPath:         "/var/run/secrets/snowflake",
		},
	}}, m.Services[0].VolumeOptions)
}

func TestServiceAccountTokenValidate(t *testing.T) {
	const reserved = "serviceAccountToken.mountPath can not be /run, /run/secrets or inside /var/run/secrets/kubernetes.io"

	valid := manifest.VolumeServiceAccountToken{Id: "snowflake", Audience: "snowflakecomputing.com", MountPath: "/var/run/secrets/snowflake"}

	tests := []struct {
		name    string
		change  func(v *manifest.VolumeServiceAccountToken)
		wantErr string
	}{
		{"defaults", func(v *manifest.VolumeServiceAccountToken) {}, ""},
		{"no id", func(v *manifest.VolumeServiceAccountToken) { v.Id = "" }, "serviceAccountToken.id is required"},
		{"uppercase id", func(v *manifest.VolumeServiceAccountToken) { v.Id = "Snow" }, "serviceAccountToken.id must match"},
		{"id ends with a dash", func(v *manifest.VolumeServiceAccountToken) { v.Id = "snow-" }, "serviceAccountToken.id must match"},
		{"longest id", func(v *manifest.VolumeServiceAccountToken) { v.Id = strings.Repeat("a", 59) }, ""},
		{"id too long", func(v *manifest.VolumeServiceAccountToken) { v.Id = strings.Repeat("a", 60) }, "serviceAccountToken.id must be 59 characters or fewer"},
		{"no audience", func(v *manifest.VolumeServiceAccountToken) { v.Audience = "" }, "serviceAccountToken.audience is required"},
		{"audience url", func(v *manifest.VolumeServiceAccountToken) { v.Audience = "https://vault.example.org:8200/v1?a=b" }, ""},
		{"audience with a newline", func(v *manifest.VolumeServiceAccountToken) { v.Audience = "example.org\n" }, "serviceAccountToken.audience must not contain whitespace"},
		{"shortest expiration", func(v *manifest.VolumeServiceAccountToken) { v.ExpirationSeconds = 600 }, ""},
		{"expiration too short", func(v *manifest.VolumeServiceAccountToken) { v.ExpirationSeconds = 599 }, "serviceAccountToken.expirationSeconds must be 600 or more"},
		{"negative expiration", func(v *manifest.VolumeServiceAccountToken) { v.ExpirationSeconds = -1 }, "serviceAccountToken.expirationSeconds must be 600 or more"},
		{"no mount path", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "" }, "serviceAccountToken.mountPath is required"},
		{"relative mount path", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "secrets/snowflake" }, "serviceAccountToken.mountPath must be an absolute path"},
		{"mount path with ..", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/secrets/../snowflake" }, "serviceAccountToken.mountPath must be an absolute path"},
		{"mount path with a trailing slash", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/snowflake/" }, ""},
		{"below /run/secrets", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/run/secrets/snowflake" }, ""},
		{"/var/run/secrets", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/var/run/secrets" }, ""},
		{"/var/run", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/var/run" }, ""},
		{"/run", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/run" }, reserved},
		{"/run/secrets", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/run/secrets" }, reserved},
		{"/run/secrets/", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/run/secrets/" }, reserved},
		{"kubernetes.io", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/var/run/secrets/kubernetes.io" }, reserved},
		{"default token directory", func(v *manifest.VolumeServiceAccountToken) {
			v.MountPath = "/var/run/secrets/kubernetes.io/serviceaccount/"
		}, reserved},
		{"default token directory through /run", func(v *manifest.VolumeServiceAccountToken) {
			v.MountPath = "/run/secrets/kubernetes.io/serviceaccount"
		}, reserved},
		{"kubernetes.io as a name prefix", func(v *manifest.VolumeServiceAccountToken) { v.MountPath = "/var/run/secrets/kubernetes.io-x" }, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := valid
			tt.change(&v)
			err := manifest.VolumeOption{ServiceAccountToken: &v}.Validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestServiceAccountTokenService(t *testing.T) {
	const token = `volumeOptions:
      - serviceAccountToken:
          id: snowflake
          audience: snowflakecomputing.com
          mountPath: /snowflake
`

	tests := []struct {
		name    string
		service string
		wantErr string
	}{
		{"entry is validated", "volumeOptions:\n      - serviceAccountToken:\n          id: snowflake\n          mountPath: /snowflake\n", "serviceAccountToken.audience is required"},
		{"two tokens", token + "      - serviceAccountToken:\n          id: vault\n          audience: vault\n          mountPath: /vault\n", ""},
		{"duplicate id", token + "      - serviceAccountToken:\n          id: snowflake\n          audience: vault\n          mountPath: /vault\n", "service web: duplicate serviceAccountToken id snowflake"},
		{"same id as another volume type", token + "      - emptyDir:\n          id: snowflake\n          mountPath: /tmp\n", ""},
		{"init container mounts a declared token", token + "    initContainer:\n      volumeOptions:\n        - serviceAccountToken:\n            id: snowflake\n            mountPath: /init\n", ""},
		{"init container token must be declared", token + "    initContainer:\n      volumeOptions:\n        - serviceAccountToken:\n            id: vault\n            mountPath: /init\n", "service web: initContainer serviceAccountToken id vault is not declared in volumeOptions"},
		{"init container mount path is required", token + "    initContainer:\n      volumeOptions:\n        - serviceAccountToken:\n            id: snowflake\n", "service web: initContainer serviceAccountToken.mountPath is required"},
		{"init container mount path is checked", token + "    initContainer:\n      volumeOptions:\n        - serviceAccountToken:\n            id: snowflake\n            mountPath: /run/secrets\n", "service web: initContainer serviceAccountToken.mountPath can not be /run"},
		{"two tokens in one directory", token + "      - serviceAccountToken:\n          id: vault\n          audience: vault\n          mountPath: /snowflake/\n", "service web: serviceAccountToken.mountPath /snowflake is used more than once"},
		{"two init container tokens in one directory", token + "      - serviceAccountToken:\n          id: vault\n          audience: vault\n          mountPath: /vault\n    initContainer:\n      volumeOptions:\n        - serviceAccountToken:\n            id: snowflake\n            mountPath: /init\n        - serviceAccountToken:\n            id: vault\n            mountPath: /init\n", "service web: initContainer serviceAccountToken.mountPath /init is used more than once"},
		{"config file in the token directory", token + "    configMounts:\n      - id: client\n        dir: /snowflake/conf\n        filename: config.toml\n", "service web: config mount client can not be inside serviceAccountToken.mountPath /snowflake"},
		{"init container config file in the token directory", token + "    initContainer:\n      volumeOptions:\n        - serviceAccountToken:\n            id: snowflake\n            mountPath: /init\n      configMounts:\n        - id: client\n          dir: /init\n          filename: config.toml\n", "service web: initContainer config mount client can not be inside serviceAccountToken.mountPath /init"},
		{"config file beside the token directory", token + "    configMounts:\n      - id: client\n        dir: /\n        filename: snowflake.toml\n", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := manifest.Load([]byte("configs:\n  - id: client\nservices:\n  web:\n    "+tt.service), map[string]string{})
			require.NoError(t, err)
			err = m.Validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
