package cli

import "github.com/convox/convox/pkg/rackparams"

const nativeBuildParam = "karpenter_build_native_arch_enabled"

type (
	AdditionalNodeGroups            = rackparams.AdditionalNodeGroups
	KarpenterNodeOverlay            = rackparams.KarpenterNodeOverlay
	KarpenterNodeOverlayRequirement = rackparams.KarpenterNodeOverlayRequirement
	KarpenterNodeOverlays           = rackparams.KarpenterNodeOverlays
	KarpenterNodePoolConfigParam    = rackparams.KarpenterNodePoolConfigParam
	KarpenterNodePools              = rackparams.KarpenterNodePools
	NodeGroupConfigParam            = rackparams.NodeGroupConfigParam
)

var (
	awsKnownParams   = rackparams.KnownParams("aws")
	azureKnownParams = rackparams.KnownParams("azure")
	gcpKnownParams   = rackparams.KnownParams("gcp")
	localKnownParams = rackparams.KnownParams("local")

	providerKnownParams = map[string]map[string]bool{
		"aws":   awsKnownParams,
		"azure": azureKnownParams,
		"do":    rackparams.KnownParams("do"),
		"gcp":   gcpKnownParams,
		"local": localKnownParams,
		"metal": rackparams.KnownParams("metal"),
	}

	boolParams      = rackparams.BoolParams()
	clearableParams = rackparams.ClearableParams()
	sensitiveParams = rackparams.SensitiveParams()
)
