package cli

import (
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2/hclsyntax"
)

func TestProxyProtocolWiredToResolver(t *testing.T) {
	const param = "proxy_protocol"

	vars := "../../terraform/resolver/aws/variables.tf"
	found := false
	for _, block := range parseHCLBody(t, vars).Blocks {
		if block.Type != "variable" || len(block.Labels) != 1 || block.Labels[0] != param {
			continue
		}
		found = true
		def, ok := block.Body.Attributes["default"]
		if !ok {
			t.Errorf("%s: %s declares no default", vars, param)
			continue
		}
		if src := strings.TrimSpace(string(def.Expr.Range().SliceBytes(mustReadFile(t, vars)))); src != "false" {
			t.Errorf("%s: %s default is %s; want false", vars, param, src)
		}
	}
	if !found {
		t.Errorf("%s: no variable %s", vars, param)
	}

	assertFluentdParamPassed(t, "../../terraform/rack/aws/main.tf", "resolver", param)

	path := "../../terraform/resolver/aws/main.tf"
	src := mustReadFile(t, path)
	text := func(e hclsyntax.Expression) string {
		return strings.TrimSpace(string(e.Range().SliceBytes(src)))
	}

	for _, block := range parseHCLBody(t, path).Blocks {
		if block.Type != "module" || len(block.Labels) != 1 || block.Labels[0] != "k8s" {
			continue
		}
		attr, ok := block.Body.Attributes["env"]
		if !ok {
			t.Fatalf("%s: module k8s has no env", path)
		}
		cond, ok := attr.Expr.(*hclsyntax.ConditionalExpr)
		if !ok {
			t.Fatalf("%s: module k8s env is %q; want a conditional", path, text(attr.Expr))
		}
		if got := text(cond.Condition); got != "var."+param {
			t.Errorf("%s: env condition is %q; want var.%s", path, got, param)
		}
		on, ok := cond.TrueResult.(*hclsyntax.ObjectConsExpr)
		if !ok || len(on.Items) != 1 || text(on.Items[0].KeyExpr) != "PROXY_PROTOCOL" || text(on.Items[0].ValueExpr) != `"true"` {
			t.Errorf("%s: env when set is %q; want { PROXY_PROTOCOL = \"true\" }", path, text(cond.TrueResult))
		}
		off, ok := cond.FalseResult.(*hclsyntax.ObjectConsExpr)
		if !ok || len(off.Items) != 0 {
			t.Errorf("%s: env when unset is %q; want {}", path, text(cond.FalseResult))
		}
		return
	}
	t.Errorf("%s: no module k8s", path)
}
