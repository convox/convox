// Package rackparams checks and normalizes a change to a rack's parameters.
package rackparams

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

const (
	LevelNotice  = "NOTICE"
	LevelWarning = "WARNING"
)

const (
	RuleControlPlaneSubnets     = "control_plane_subnets"
	RuleElasticsearchDiskShrink = "elasticsearch_disk_shrink"
	RuleFastImagePullThroughput = "fast_image_pull_throughput"
	RuleImdsPodIdentity         = "imds_pod_identity"
	RuleManaged                 = "managed"
	RuleNodePoolRemoval         = "node_pool_removal"
	RuleNodeTypeArm             = "node_type_arm"
	RuleUnknown                 = "unknown"
	RuleWhitelistClosed         = "whitelist_closed"

	RuleInstallOnly         = "install_only"
	RuleInvalidValue        = "invalid_value"
	RuleNeedsEarlierUpdate  = "needs_earlier_update"
	RuleNeedsOwnUpdate      = "needs_own_update"
	RuleNeedsParam          = "needs_param"
	RuleOneWay              = "one_way"
	RuleRemoved             = "removed"
	RuleSetTogether         = "set_together"
	RuleUnsupportedProvider = "unsupported_provider"
)

var forceableRules = []string{
	RuleControlPlaneSubnets,
	RuleElasticsearchDiskShrink,
	RuleFastImagePullThroughput,
	RuleImdsPodIdentity,
	RuleManaged,
	RuleNodePoolRemoval,
	RuleNodeTypeArm,
	RuleUnknown,
	RuleWhitelistClosed,
}

type Options struct {
	// Override holds the ids of rules to skip. Only ForceableRules can be skipped.
	Override []string
	// ReadFile reads a value given as a .json path. A nil ReadFile refuses one.
	ReadFile func(string) ([]byte, error)
}

type Result struct {
	// Params is the normalized request. It can hold names the request did not.
	Params   map[string]string
	Messages []Message
}

type Message struct {
	Level string
	// Rule is set when the message replaces the refusal of an overridden rule.
	Rule string
	// Params holds every parameter the condition reads, stored ones included.
	Params []string
	Text   string
}

// Error is the refusal of a request.
type Error struct {
	Rule   string
	Params []string
	// Needs holds what would satisfy the rule, with an empty value where the user supplies it.
	Needs map[string]string
	Text  string
}

func (e *Error) Error() string { return e.Text }

// Validate checks params against the values the rack stores, without changing either map.
// Every error it returns is an *Error, and Result.Messages is set with an error too.
func Validate(provider string, params, currentParams map[string]string, opts Options) (Result, error) {
	c := &checker{opts: opts}
	params = maps.Clone(params)

	if err := c.validate(params, provider, currentParams); err != nil {
		return Result{Messages: c.messages}, err
	}

	return Result{Params: params, Messages: c.messages}, nil
}

// KnownParams returns nil for a provider without a parameter list.
func KnownParams(provider string) map[string]bool { return maps.Clone(providerKnownParams[provider]) }

func BoolParams() map[string]bool        { return maps.Clone(boolParams) }
func ClearableParams() map[string]bool   { return maps.Clone(clearableParams) }
func InstallOnlyParams() map[string]bool { return maps.Clone(installOnlyParams) }
func ManagedParams() map[string]bool     { return maps.Clone(managedParams) }
func SensitiveParams() map[string]bool   { return maps.Clone(sensitiveParams) }

// ForceableRules returns the rules that --force skips.
func ForceableRules() []string { return slices.Clone(forceableRules) }

type checker struct {
	opts     Options
	messages []Message
}

func (c *checker) overrides(rule string) bool {
	return slices.Contains(c.opts.Override, rule)
}

func (c *checker) readFile(path string) ([]byte, error) {
	if c.opts.ReadFile == nil {
		return nil, errors.New("a file path is not accepted here")
	}
	return c.opts.ReadFile(path)
}

func (c *checker) warn(params []string, format string, args ...any) {
	c.warnOverridden("", params, format, args...)
}

func (c *checker) warnOverridden(rule string, params []string, format string, args ...any) {
	c.messages = append(c.messages, Message{Level: LevelWarning, Rule: rule, Params: params, Text: fmt.Sprintf(format, args...)})
}

func refuse(rule string, params []string, needs map[string]string, format string, args ...any) error {
	return &Error{Rule: rule, Params: params, Needs: needs, Text: fmt.Sprintf(format, args...)}
}

func invalid(param, format string, args ...any) error {
	return refuse(RuleInvalidValue, []string{param}, nil, format, args...)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
