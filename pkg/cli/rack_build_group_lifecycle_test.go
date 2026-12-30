package cli

import "testing"

func createBeforeDestroy(t *testing.T, path, kind, name string) bool {
	t.Helper()

	for _, block := range parseHCLBody(t, path).Blocks {
		if block.Type != "resource" || len(block.Labels) != 2 || block.Labels[0] != kind || block.Labels[1] != name {
			continue
		}
		for _, inner := range block.Body.Blocks {
			if attr, ok := inner.Body.Attributes["create_before_destroy"]; ok && inner.Type == "lifecycle" {
				v, diags := attr.Expr.Value(nil)
				return !diags.HasErrors() && v.True()
			}
		}
		return false
	}

	t.Fatalf("%s: no resource %s.%s", path, kind, name)
	return false
}

// Terraform 0.13 cycles on build_node_enabled=false when the group is create_before_destroy and its name's random_id is not.
func TestBuildNodeGroupNameSharesTheGroupsLifecycle(t *testing.T) {
	path := "../../terraform/cluster/aws/main.tf"

	if !createBeforeDestroy(t, path, "aws_eks_node_group", "cluster-build") {
		t.Skip("the build node group is no longer create_before_destroy")
	}
	if !createBeforeDestroy(t, path, "random_id", "build_node_group") {
		t.Errorf("random_id.build_node_group needs create_before_destroy")
	}
}

// Terraform 0.13 cycles the same way when a group is removed from additional_node_groups_config.
func TestAdditionalNodeGroupResourcesShareTheGroupsLifecycle(t *testing.T) {
	path := "../../terraform/cluster/aws/node_groups.tf"

	if !createBeforeDestroy(t, path, "aws_eks_node_group", "cluster_additional") {
		t.Skip("the additional node groups are no longer create_before_destroy")
	}
	for kind, name := range map[string]string{"random_id": "additional_node_groups", "aws_launch_template": "cluster_additional"} {
		if !createBeforeDestroy(t, path, kind, name) {
			t.Errorf("%s.%s needs create_before_destroy", kind, name)
		}
	}
}
