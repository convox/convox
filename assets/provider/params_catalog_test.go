package provider_test

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/convox/convox/pkg/rackparams"
)

const (
	leftOutAccess      = "written by the Console's cluster access setting"
	leftOutCredentials = "provider credentials, set at install"
	leftOutIdentity    = "rack identity and release"
	leftOutUndocd      = "has no docs page, CLI only"
	leftOutVersion     = "follows the rack version"
)

var leftOut = map[string]string{
	"access_id":                          leftOutCredentials,
	"api_feature_gates":                  leftOutUndocd,
	"aws_ebs_csi_driver_version":         leftOutVersion,
	"buildkit_enabled":                   "has no effect",
	"convox_rack_domain":                 leftOutUndocd,
	"coredns_version":                    leftOutVersion,
	"custom_provided_bucket":             leftOutUndocd,
	"deploy_extra_nlb":                   leftOutUndocd,
	"disable_public_access":              leftOutAccess,
	"efs_csi_driver_version":             leftOutVersion,
	"eks_api_server_public_access_cidrs": leftOutAccess,
	"enable_private_access":              leftOutAccess,
	"image":                              leftOutIdentity,
	"k8s_version":                        leftOutVersion,
	"kube_proxy_version":                 leftOutVersion,
	"name":                               leftOutIdentity,
	"nginx_image":                        leftOutVersion,
	"pod_identity_agent_version":         leftOutVersion,
	"private_eks_host":                   leftOutAccess,
	"private_eks_pass":                   leftOutAccess,
	"private_eks_user":                   leftOutAccess,
	"prometheus_url":                     "written by the Console's monitoring worker",
	"rack_name":                          leftOutIdentity,
	"release":                            leftOutIdentity,
	"secret_key":                         leftOutCredentials,
	"settings":                           leftOutIdentity,
	"telemetry":                          "CLI only",
	"token":                              leftOutCredentials,
	"vpc_cni_version":                    leftOutVersion,
	"webhook_signing_key":                "has its own Console flow",
	"whitelist":                          "CLI only",

	"aws/region":                  leftOutIdentity,
	"do/router_migration":         "only nginx works on do",
	"do/router_type":              "only nginx works on do",
	"do/terraform_update_timeout": "has no effect on do",
}

func terraformDefaults(t *testing.T, provider string) map[string]string {
	t.Helper()
	path := filepath.Join("..", "..", "terraform", "system", provider, "variables.tf")
	file, diags := hclparse.NewParser().ParseHCLFile(path)
	require.Falsef(t, diags.HasErrors(), "%s: %v", path, diags)
	body, ok := file.Body.(*hclsyntax.Body)
	require.True(t, ok)

	defaults := map[string]string{}
	for _, block := range body.Blocks {
		if block.Type != "variable" {
			continue
		}
		name := block.Labels[0]
		defaults[name] = ""

		attr, ok := block.Body.Attributes["default"]
		if !ok {
			continue
		}
		v, diags := attr.Expr.Value(nil)
		require.Falsef(t, diags.HasErrors(), "%s: %s default: %v", path, name, diags)
		v, err := convert.Convert(v, cty.String)
		require.NoErrorf(t, err, "%s: %s default", path, name)
		if !v.IsNull() {
			defaults[name] = v.AsString()
		}
	}
	require.NotEmpty(t, defaults)
	return defaults
}

func TestParamsCatalog_CoversTerraformVariables(t *testing.T) {
	used := map[string]bool{}

	for _, provider := range providers {
		t.Run(provider, func(t *testing.T) {
			listed := map[string]bool{}
			for _, g := range loadParams(t, provider).Groups {
				for _, p := range g.Params {
					listed[p.Name] = true
				}
			}

			variables := terraformDefaults(t, provider)
			for name := range variables {
				key := provider + "/" + name
				if _, ok := leftOut[key]; !ok {
					key = name
				}
				_, out := leftOut[key]
				used[key] = used[key] || out
				assert.NotEqualf(t, out, listed[name], "%s has to be in params.yaml or in leftOut, and not in both", name)
			}
			for name := range listed {
				assert.Containsf(t, variables, name, "%s is not a Terraform variable", name)
			}
		})
	}

	for key := range leftOut {
		assert.Truef(t, used[key], "leftOut names %s, which is not a Terraform variable", key)
	}
}

func TestParamsCatalog_DefaultsMatchTerraform(t *testing.T) {
	unset := func(v string) string {
		if v == "null" {
			return ""
		}
		return v
	}

	for _, provider := range providers {
		t.Run(provider, func(t *testing.T) {
			variables := terraformDefaults(t, provider)
			for _, g := range loadParams(t, provider).Groups {
				for _, p := range g.Params {
					// An install must not pin the chart version.
					if p.Name == "gpu_observability_chart_version" {
						assert.Equalf(t, "null", p.Default, "%s default", p.Name)
						continue
					}
					assert.Equalf(t, unset(variables[p.Name]), unset(p.Default), "%s default", p.Name)
				}
			}
		})
	}
}

func TestParamsCatalog_FlagsMatchValidator(t *testing.T) {
	installOnly := rackparams.InstallOnlyParams()
	clearable := rackparams.ClearableParams()
	sensitive := rackparams.SensitiveParams()
	managed := rackparams.ManagedParams()

	for _, provider := range providers {
		t.Run(provider, func(t *testing.T) {
			for _, g := range loadParams(t, provider).Groups {
				for _, p := range g.Params {
					assert.Equalf(t, installOnly[p.Name], p.InstallOnly, "%s installOnly", p.Name)
					assert.Equalf(t, clearable[p.Name], p.Clearable, "%s clearable", p.Name)
					assert.Equalf(t, sensitive[p.Name], p.Sensitive, "%s sensitive", p.Name)
					assert.Falsef(t, managed[p.Name], "%s is managed by Convox", p.Name)
				}
			}
		})
	}
}

func TestParamsCatalog_FieldValues(t *testing.T) {
	formats := []string{"", "json", "list", "keyValueList", "cidrList", "duration", "quantity", "cron", "url", "text"}
	impacts := []string{"", "none", "api", "system", "logging", "router", "nodesRoll", "nodesReplace", "outage"}
	changes := map[string][]string{
		"boolean": {"", "false", "true"},
		"integer": {"", "lowered", "raised", "set", "any"},
		"string":  {"", "lowered", "raised", "set", "any"},
	}
	sinceRe := regexp.MustCompile(`^(3\.\d+\.\d+)?$`)

	for _, provider := range providers {
		t.Run(provider, func(t *testing.T) {
			for _, g := range loadParams(t, provider).Groups {
				for _, p := range g.Params {
					assert.Containsf(t, formats, p.ValueFormat, "%s valueFormat", p.Name)
					assert.Containsf(t, impacts, p.Impact, "%s impact", p.Name)
					assert.Containsf(t, changes[p.Type], p.RemovesWhen, "%s removesWhen", p.Name)
					assert.Equalf(t, p.Removes == "", p.RemovesWhen == "", "%s needs both removes and removesWhen", p.Name)
					assert.Regexpf(t, sinceRe, p.Since, "%s since", p.Name)
					assert.NotContainsf(t, p.Removes+p.TakesEffect, "&", "%s removes and takesEffect are plain text", p.Name)
					if p.ValueFormat != "" {
						assert.Equalf(t, "string", p.Type, "%s has a valueFormat", p.Name)
					}
					if p.InstallOnly {
						assert.Emptyf(t, p.Impact, "%s cannot change after install", p.Name)
					}
				}
			}
		})
	}
}

// The patterns are those of replaceNestedPatterns in the Console's install form.
func TestParamsCatalog_DescriptionsRender(t *testing.T) {
	linkRe := regexp.MustCompile(`\((.*?)\)\[(https?://.*?)\]`)
	markerRes := []*regexp.Regexp{
		regexp.MustCompile(`&b\s([^&]+?)\s&b`),
		regexp.MustCompile(`&l\s([^&]+?)\s&l`),
		regexp.MustCompile(`&i\s([^&]+?)\s&i`),
	}

	for _, provider := range providers {
		t.Run(provider, func(t *testing.T) {
			for _, g := range loadParams(t, provider).Groups {
				for _, p := range g.Params {
					for _, m := range linkRe.FindAllStringSubmatch(p.Description, -1) {
						assert.NotContainsf(t, m[1], ")", "%s has a link that starts at an earlier parenthesis", p.Name)
					}

					text := linkRe.ReplaceAllString(p.Description, "$1")
					for prev := ""; prev != text; {
						prev = text
						for _, re := range markerRes {
							text = re.ReplaceAllString(text, "$1")
						}
					}
					assert.NotRegexpf(t, `&[bil]\b`, text, "%s has an unpaired marker", p.Name)
				}
			}
		})
	}
}
