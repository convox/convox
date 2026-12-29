package atom

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	aa "github.com/convox/convox/pkg/atom/pkg/apis/atom/v1"
	av "github.com/convox/convox/pkg/atom/pkg/client/clientset/versioned"
	atomTmpl "github.com/convox/convox/pkg/atom/templates"
	"github.com/convox/convox/pkg/templater"
	"github.com/pkg/errors"
	yaml "gopkg.in/yaml.v2"
	ac "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
)

var (
	templates = templater.New(atomTmpl.TemplatesFS)

	httpRouteDocument = regexp.MustCompile(`(?m)^apiVersion: http\.keda\.sh/`)

	errSuperseded = errors.New("superseded by a newer version or status")
)

type Client struct {
	Atom   av.Interface
	config *rest.Config
	k8s    kubernetes.Interface
	ctx    context.Context
}

func New(cfg *rest.Config) (*Client, error) {
	ac, err := av.NewForConfig(cfg)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	kc, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	c := &Client{
		Atom:   ac,
		config: cfg,
		k8s:    kc,
		ctx:    context.Background(),
	}

	return c, nil
}

type ApplyConfig struct {
	Release      string
	Template     []byte
	Timeout      int32
	Dependencies []string
}

func Initialize() error {
	data, err := templates.Render("crd.yml.tmpl", nil, templateHelpers())
	if err != nil {
		return errors.WithStack(err)
	}

	if out, err := kubectlApply(data); err != nil {
		return fmt.Errorf("could not initialize:\n%s", string(out))
	}

	return nil
}

func (c *Client) Apply(ns, name string, cfg *ApplyConfig) error {
	if _, err := c.k8s.CoreV1().Namespaces().Get(context.Background(), ns, am.GetOptions{}); ae.IsNotFound(err) {
		if err := c.createNamespace(ns); err != nil {
			return errors.WithStack(err)
		}
	}

	v, err := c.Atom.AtomV1().AtomVersions(ns).Create(c.ctx, &aa.AtomVersion{
		ObjectMeta: am.ObjectMeta{
			Name: fmt.Sprintf("%s-%d", name, time.Now().UTC().UnixNano()),
		},
		Spec: aa.AtomVersionSpec{
			Release:  cfg.Release,
			Template: cfg.Template,
		},
	}, am.CreateOptions{})
	if err != nil {
		return errors.WithStack(err)
	}

	a, err := c.Atom.AtomV1().Atoms(ns).Get(c.ctx, name, am.GetOptions{})
	switch {
	case ae.IsNotFound(err):
		a, err = c.Atom.AtomV1().Atoms(ns).Create(c.ctx, &aa.Atom{
			ObjectMeta: am.ObjectMeta{
				Name: name,
			},
		}, am.CreateOptions{})
		if err != nil {
			return errors.WithStack(err)
		}
	case err != nil:
		return errors.WithStack(err)
	case a.Status == "Pending":
	case a.Spec.PreviousVersion != "" && (a.Status == "Cancelled" || a.Status == "Deadline" || a.Status == "Error"):
		// not rolled back yet, so PreviousVersion is still the version to return to
	default:
		a.Spec.PreviousVersion = a.Spec.CurrentVersion
	}

	a.Spec.CurrentVersion = v.Name
	a.Spec.ProgressDeadlineSeconds = cfg.Timeout
	a.Spec.Dependencies = cfg.Dependencies
	a.Spec.ReleaseCache = GenAtomReleaseCache(v.Name, v.Spec.Release)
	a.Started = am.Now()
	a.Status = "Pending"

	if _, err := c.Atom.AtomV1().Atoms(ns).Update(c.ctx, a, am.UpdateOptions{}); err != nil {
		return errors.WithStack(err)
	}

	return nil
}

func (c *Client) Cancel(ns, name string) error {
	a, err := c.Atom.AtomV1().Atoms(ns).Get(c.ctx, name, am.GetOptions{})
	if err != nil {
		return errors.WithStack(err)
	}

	switch a.Status {
	case "Rollback":
		a.Status = "Failure"
	case "Pending", "Updating":
		a.Status = "Cancelled"
	default:
		return errors.WithStack(fmt.Errorf("not currently updating"))
	}

	if _, err := c.Atom.AtomV1().Atoms(ns).Update(c.ctx, a, am.UpdateOptions{}); err != nil {
		return errors.WithStack(err)
	}

	return nil
}

func (c *Client) updateReleaseCache(a *aa.Atom) {
	atomVersion, _ := ParseAtomReleaseCache(a.Spec.ReleaseCache)
	if atomVersion == a.Spec.CurrentVersion {
		return
	}

	v, err := c.Atom.AtomV1().AtomVersions(a.Namespace).Get(c.ctx, a.Spec.CurrentVersion, am.GetOptions{})
	if err != nil {
		fmt.Printf("ns=atom at=updateReleaseCache ns=%q err=%q\n", a.Namespace, err)
		return
	}

	a.Spec.ReleaseCache = GenAtomReleaseCache(a.Spec.CurrentVersion, v.Spec.Release)

	// Create the patch data
	patch := map[string]interface{}{
		"spec": map[string]interface{}{
			"releaseCache": a.Spec.ReleaseCache,
		},
	}

	patchBytes, err := json.Marshal(patch)
	if err != nil {
		fmt.Printf("ns=atom at=updateReleaseCache ns=%q err=%q\n", a.Namespace, err)
		return
	}

	_, err = c.Atom.AtomV1().Atoms(a.Namespace).Patch(c.ctx, a.Name, types.MergePatchType, patchBytes, am.PatchOptions{})
	if err != nil {
		fmt.Printf("ns=atom at=updateReleaseCache ns=%q err=%q\n", a.Namespace, err)
		return
	}
}

func (c *Client) Status(ns, name string) (string, string, error) {
	a, err := c.Atom.AtomV1().Atoms(ns).Get(c.ctx, name, am.GetOptions{})
	if ae.IsNotFound(err) {
		return "", "", nil
	}
	if err != nil {
		return "", "", errors.WithStack(err)
	}

	atomVersion, release := ParseAtomReleaseCache(a.Spec.ReleaseCache)
	if atomVersion == a.Spec.CurrentVersion {
		return string(a.Status), release, nil
	}

	c.updateReleaseCache(a)

	_, release = ParseAtomReleaseCache(a.Spec.ReleaseCache)

	return string(a.Status), release, nil
}

type AtomStatusInfo struct {
	Namespace string
	Status    string
	Release   string
}

func (c *Client) StatusAll() ([]AtomStatusInfo, error) {
	aList, err := c.Atom.AtomV1().Atoms(am.NamespaceAll).List(c.ctx, am.ListOptions{
		FieldSelector: "metadata.name=app",
	})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	result := []AtomStatusInfo{}
	for i := range aList.Items {
		a := &aList.Items[i]
		c.updateReleaseCache(a)
		_, release := ParseAtomReleaseCache(a.Spec.ReleaseCache)
		result = append(result, AtomStatusInfo{
			Namespace: a.Namespace,
			Status:    string(a.Status),
			Release:   release,
		})
	}
	return result, err
}

func (c *Client) apply(a *aa.Atom) error {
	fmt.Printf("ns=atom at=apply atom=\"%s/%s\" version=%q\n", a.Namespace, a.Name, a.Spec.CurrentVersion)

	if a.Spec.CurrentVersion == "" {
		return nil
	}

	ua, err := c.update(a, func(ua *aa.Atom) {
		ua.Started = am.Now()
	})
	if err != nil {
		return err
	}

	av, err := c.Atom.AtomV1().AtomVersions(ua.Namespace).Get(c.ctx, ua.Spec.CurrentVersion, am.GetOptions{})
	if err != nil {
		return errors.WithStack(err)
	}

	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s.%s", ua.Namespace, ua.Name))))[0:60]

	if out, err := c.applyTemplate(a.Namespace, av.Spec.Template, fmt.Sprintf("atom=%s", hash)); err != nil {
		fmt.Println(string(redactObjects(out)))
		return errors.WithStack(err)
	}

	return nil
}

func (c *Client) check(ns, version string) (bool, error) {
	fmt.Printf("ns=atom at=check ns=%q version=%q\n", ns, version)

	if version == "" {
		return true, nil
	}

	cfg := *c.config

	cfg.APIPath = "/apis"
	cfg.NegotiatedSerializer = serializer.WithoutConversionCodecFactory{CodecFactory: scheme.Codecs}

	v, err := c.Atom.AtomV1().AtomVersions(ns).Get(c.ctx, version, am.GetOptions{})
	if err != nil {
		return false, errors.WithStack(err)
	}

	cs, err := extractConditions(v.Spec.Template)
	if err != nil {
		return false, errors.WithStack(err)
	}

	for _, c := range cs {
		gv, err := schema.ParseGroupVersion(c.ApiVersion)
		if err != nil {
			return false, errors.WithStack(err)
		}

		cfg.GroupVersion = &gv

		rc, err := rest.RESTClientFor(&cfg)
		if err != nil {
			return false, errors.WithStack(err)
		}

		data, err := rc.Get().Namespace(c.Namespace).Name(c.Name).VersionedParams(&am.GetOptions{}, scheme.ParameterCodec).Resource(fmt.Sprintf("%ss", strings.ToLower(c.Kind))).Do(context.TODO()).Raw()
		if err != nil {
			return false, errors.WithStack(err)
		}

		if strings.EqualFold(c.Kind, "StatefulSet") {
			ready, err := statefulSetReady(data)
			if err != nil {
				return false, errors.WithStack(err)
			}
			if !ready {
				return false, nil
			}
			continue
		}

		var o struct {
			Status struct {
				Conditions []struct {
					Type   string
					Status string
					Reason string
				}
			}
		}

		if err := json.Unmarshal(data, &o); err != nil {
			return false, errors.WithStack(err)
		}

		css := map[string]string{}
		crs := map[string]string{}

		for _, c := range o.Status.Conditions {
			css[c.Type] = c.Status
			crs[c.Type] = c.Reason
		}

		for k, c := range c.Conditions {
			if c.Status != css[k] {
				return false, nil
			}
			if c.Reason != "" && c.Reason != crs[k] {
				return false, nil
			}
		}
	}

	return true, nil
}

func statefulSetReady(data []byte) (bool, error) {
	var o struct {
		Metadata struct {
			Generation int64 `json:"generation"`
		} `json:"metadata"`
		Spec struct {
			Replicas *int32 `json:"replicas"`
		} `json:"spec"`
		Status struct {
			AvailableReplicas  int32  `json:"availableReplicas"`
			CurrentRevision    string `json:"currentRevision"`
			ObservedGeneration int64  `json:"observedGeneration"`
			ReadyReplicas      int32  `json:"readyReplicas"`
			Replicas           int32  `json:"replicas"`
			UpdatedReplicas    int32  `json:"updatedReplicas"`
			UpdateRevision     string `json:"updateRevision"`
		} `json:"status"`
	}

	if err := json.Unmarshal(data, &o); err != nil {
		return false, err
	}

	desired := int32(1)
	if o.Spec.Replicas != nil {
		desired = *o.Spec.Replicas
	}
	if o.Status.ObservedGeneration < o.Metadata.Generation ||
		o.Status.Replicas != desired ||
		o.Status.ReadyReplicas != desired ||
		o.Status.AvailableReplicas != desired ||
		o.Status.UpdatedReplicas != desired {
		return false, nil
	}
	if desired == 0 {
		return true, nil
	}

	return o.Status.CurrentRevision != "" && o.Status.CurrentRevision == o.Status.UpdateRevision, nil
}

func (c *Client) createNamespace(ns string) error {
	_, err := c.k8s.CoreV1().Namespaces().Create(
		context.Background(),
		&ac.Namespace{
			ObjectMeta: am.ObjectMeta{
				Name: ns,
			},
		}, am.CreateOptions{})
	if err != nil {
		return errors.WithStack(err)
	}

	for {
		if ns, err := c.k8s.CoreV1().Namespaces().Get(context.Background(), ns, am.GetOptions{}); err == nil && ns != nil {
			break
		}

		time.Sleep(1 * time.Second)
	}

	return nil
}

// rollback returns the atom its caller has to write the resulting status with.
func (c *Client) rollback(a *aa.Atom) (*aa.Atom, error) {
	ua, err := c.update(a, func(ua *aa.Atom) {
		ua.Spec.CurrentVersion = a.Spec.PreviousVersion
		ua.Spec.PreviousVersion = ""
		ua.Spec.Dependencies = []string{}
	})
	if err != nil {
		return a, err
	}

	return ua, c.apply(ua)
}

// use a callback for updates so we can fetch a fresh atom and update
// immediately, unless it has moved on from the version and status of a
func (c *Client) update(a *aa.Atom, fn func(ua *aa.Atom)) (*aa.Atom, error) {
	ua, err := c.Atom.AtomV1().Atoms(a.Namespace).Get(c.ctx, a.Name, am.GetOptions{})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	if ua.Spec.CurrentVersion != a.Spec.CurrentVersion || ua.Status != a.Status {
		return nil, errSuperseded
	}

	fn(ua)

	fa, err := c.Atom.AtomV1().Atoms(a.Namespace).Update(c.ctx, ua, am.UpdateOptions{})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return fa, nil
}

func (c *Client) SyncReleaseCache() error {
	aList, err := c.Atom.AtomV1().Atoms(am.NamespaceAll).List(c.ctx, am.ListOptions{
		FieldSelector: "metadata.name=app",
	})
	if err != nil {
		return errors.WithStack(err)
	}

	for i := range aList.Items {
		c.updateReleaseCache(&aList.Items[i])
	}
	return nil
}

func applyLabels(data []byte, labels map[string]string) ([]byte, error) {
	var v map[string]interface{}

	if err := yaml.Unmarshal(data, &v); err != nil {
		return nil, errors.WithStack(err)
	}

	if len(v) == 0 {
		return data, nil
	}

	switch t := v["metadata"].(type) {
	case nil:
		v["metadata"] = map[string]interface{}{"labels": labels}
	case map[interface{}]interface{}:
		switch u := t["labels"].(type) {
		case nil:
			t["labels"] = labels
			v["metadata"] = t
		case map[interface{}]interface{}:
			for k, v := range labels {
				u[k] = v
			}
			t["labels"] = u
			v["metadata"] = t
		default:
			return nil, errors.WithStack(fmt.Errorf("unknown labels type: %T", u))
		}
	default:
		return nil, errors.WithStack(fmt.Errorf("unknown metadata type: %T", t))
	}

	pd, err := yaml.Marshal(v)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return pd, nil
}

// Kubernetes 1.36 rejects source ranges with host bits set, including those in templates stored by older releases.
func canonicalSourceRanges(data []byte) ([]byte, error) {
	var v map[string]interface{}

	if err := yaml.Unmarshal(data, &v); err != nil {
		return nil, errors.WithStack(err)
	}

	spec, ok := v["spec"].(map[interface{}]interface{})
	if !ok || v["kind"] != "Service" {
		return data, nil
	}

	ranges, ok := spec["loadBalancerSourceRanges"].([]interface{})
	if !ok {
		return data, nil
	}

	changed := false

	for i, r := range ranges {
		s, ok := r.(string)
		if !ok {
			continue
		}

		if _, n, err := net.ParseCIDR(s); err == nil && n.String() != s {
			ranges[i] = n.String()
			changed = true
		}
	}

	if !changed {
		return data, nil
	}

	pd, err := yaml.Marshal(v)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return pd, nil
}

func (c *Client) applyTemplate(namespace string, data []byte, filter string) ([]byte, error) {
	rs, err := templateResources(filter)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	labels := parseLabels(filter)

	parts := SplitDocuments(data)
	re := regexp.MustCompile(`^Kind: (extensions\/v1beta|networking\.k8s\.io\/v1beta1)`) // skipcq: GO-C4007

	serverSide := [][]byte{}

	for i := range parts {
		// skip previous atom version's deprecated resources
		if re.Match(parts[i]) {
			continue
		}

		// a rollback can hold a route from before the KEDA HTTP add-on and its CRDs were removed
		if httpRouteDocument.Match(parts[i]) {
			if _, err := c.k8s.Discovery().ServerResourcesForGroupVersion("http.keda.sh/v1beta1"); ae.IsNotFound(err) {
				parts[i] = nil
				continue
			}
		}

		dp, err := applyLabels(parts[i], labels)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		dp, err = canonicalSourceRanges(dp)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		parts[i] = dp

		ss, err := c.balancerNeedsServerSide(namespace, dp)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		if ss {
			serverSide = append(serverSide, dp)
		}
	}

	data = bytes.Join(parts, []byte("---\n"))

	if len(serverSide) > 0 {
		// no --field-manager: the apiserver refreshes last-applied-configuration, which --prune keys on, only for the manager named kubectl
		if out, err := kubectlApply(bytes.Join(serverSide, []byte("---\n")), "--server-side", "--force-conflicts", "--namespace", namespace); err != nil {
			return out, errors.WithStack(err)
		}
	}

	args := []string{"--prune", "-l", filter, "--namespace", namespace}

	for _, r := range rs {
		args = append(args, "--prune-allowlist", r)
	}

	out, err := kubectlApply(data, args...)
	if err != nil {
		if !isRecoverableApplyError(out) {
			return out, errors.WithStack(err)
		}

		fmt.Printf("ns=atom at=applyTemplate ns=%q force-recreate=true\n", namespace)

		out, err = kubectlApply(data, "--force")
		if err != nil {
			return out, errors.WithStack(err)
		}

		// --force ran without --prune, a failure here leaves removed resources to the next promote
		if pout, err := kubectlApply(data, args...); err != nil {
			fmt.Printf("ns=atom at=applyTemplate ns=%q prune=failed err=%q out=%q\n", namespace, err, redactObjects(pout))
		}
	}

	return out, nil
}

// Client-side apply keys Service ports on the port number alone, so it cannot edit a balancer
// that serves TCP and UDP on one number. Those go through server-side apply first.
func (c *Client) balancerNeedsServerSide(namespace string, data []byte) (bool, error) {
	var o struct {
		Kind     string
		Metadata struct {
			Labels map[string]interface{}
			Name   string
		}
	}

	if err := yaml.Unmarshal(data, &o); err != nil {
		return false, errors.WithStack(err)
	}

	if o.Kind != "Service" || o.Metadata.Name == "" || fmt.Sprintf("%v", o.Metadata.Labels["type"]) != "balancer" {
		return false, nil
	}

	paired, clientSideOnly, err := documentPorts(data)
	if err != nil {
		return false, errors.WithStack(err)
	}

	s, err := c.k8s.CoreV1().Services(namespace).Get(c.ctx, o.Metadata.Name, am.GetOptions{})
	if ae.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, errors.WithStack(err)
	}

	return servicePortsPaired(s.Spec.Ports) || (paired && !clientSideOnly), nil
}

func documentPorts(data []byte) (paired, clientSideOnly bool, err error) {
	var o struct {
		Spec struct {
			Ports []struct {
				Name     string
				Port     int
				Protocol string
			}
		}
	}

	if err := yaml.Unmarshal(data, &o); err != nil {
		return false, false, errors.WithStack(err)
	}

	names := map[string]bool{}
	entries := map[string]bool{}
	protocols := map[int]string{}

	for _, p := range o.Spec.Ports {
		entry := fmt.Sprintf("%d/%s", p.Port, p.Protocol)

		if p.Protocol == "" || names[p.Name] || entries[entry] {
			return false, true, nil
		}

		names[p.Name] = true
		entries[entry] = true

		if protocol, ok := protocols[p.Port]; ok && protocol != p.Protocol {
			paired = true
		}

		protocols[p.Port] = p.Protocol
	}

	return paired, false, nil
}

func servicePortsPaired(ports []ac.ServicePort) bool {
	protocols := map[int32]string{}

	for _, p := range ports {
		if protocol, ok := protocols[p.Port]; ok && protocol != string(p.Protocol) {
			return true
		}

		protocols[p.Port] = string(p.Protocol)
	}

	return false
}

// kubectl prints the objects it failed to patch as one-line JSON, Secret data included
func redactObjects(out []byte) []byte {
	lines := bytes.Split(out, []byte("\n"))

	for i := range lines {
		if l := bytes.TrimSpace(lines[i]); bytes.HasPrefix(l, []byte("{")) || bytes.HasPrefix(l, []byte("&{")) {
			lines[i] = []byte("[redacted]")
		}
	}

	return bytes.Join(lines, []byte("\n"))
}

// isRecoverableApplyError reports whether a failed kubectl apply can be retried with --force
// (delete + recreate): an immutable-field change, or a strategic-merge patch that deletes a
// required field because last-applied-configuration was written by an older rack (kubernetes #105610).
func isRecoverableApplyError(out []byte) bool {
	s := string(out)
	if strings.Contains(s, "is immutable") {
		return true
	}
	return strings.Contains(s, "error when applying patch") && strings.Contains(s, `"$patch":"delete"`)
}

func extractConditions(data []byte) ([]aa.AtomCondition, error) {
	cs := []aa.AtomCondition{}

	parts := SplitDocuments(data)

	for _, p := range parts {
		var o struct {
			ApiVersion string `yaml:"apiVersion"`
			Kind       string
			Metadata   struct {
				Annotations map[string]string
				Name        string
				Namespace   string
			}
		}

		if err := yaml.Unmarshal(p, &o); err != nil {
			return nil, errors.WithStack(err)
		}

		if ac, ok := o.Metadata.Annotations["atom.conditions"]; ok {
			acps := strings.Split(ac, ",")

			acs := map[string]aa.AtomConditionMatch{}

			for _, acp := range acps {
				if acpps := strings.SplitN(acp, "=", 2); len(acpps) == 2 {
					if vps := strings.SplitN(acpps[1], "/", 2); len(vps) == 2 {
						acs[acpps[0]] = aa.AtomConditionMatch{Status: vps[0], Reason: vps[1]}
					} else {
						acs[acpps[0]] = aa.AtomConditionMatch{Status: vps[0]}
					}
				}
			}

			cs = append(cs, aa.AtomCondition{
				ApiVersion: o.ApiVersion,
				Conditions: acs,
				Kind:       o.Kind,
				Name:       o.Metadata.Name,
				Namespace:  o.Metadata.Namespace,
			})
		}
	}

	return cs, nil
}

var kubectlApply = func(data []byte, args ...string) ([]byte, error) {
	ka := append([]string{"apply", "-f", "-"}, args...)

	cmd := exec.Command("kubectl", ka...)

	cmd.Stdin = bytes.NewReader(data)

	return cmd.CombinedOutput()
}

func kubectlCreate(data []byte, args ...string) ([]byte, error) {
	ka := append([]string{"create", "-f", "-"}, args...)

	cmd := exec.Command("kubectl", ka...)

	cmd.Stdin = bytes.NewReader(data)

	return cmd.CombinedOutput()
}

func kubectlApplyTemplate(template string, params map[string]interface{}) error {
	data, err := templates.Render(template, params, templateHelpers())
	if err != nil {
		return errors.WithStack(err)
	}

	if out, err := kubectlApply(data); err != nil {
		return errors.WithStack(errors.New(strings.TrimSpace(string(out))))
	}

	return nil
}

func parseLabels(labels string) map[string]string {
	ls := map[string]string{}

	for _, part := range strings.Split(labels, ",") {
		ps := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(ps) == 2 {
			ls[ps[0]] = ps[1]
		}
	}

	return ls
}

var templateResources = func(filter string) ([]string, error) {
	data, err := exec.Command("kubectl", "api-resources", "--verbs=list", "--namespaced", "-o", "name").Output()
	if err != nil {
		return []string{}, nil
	}

	ars := strings.Split(strings.TrimSpace(string(data)), "\n")

	rsh := map[string]bool{}

	data, err = exec.Command("kubectl", "get", "-l", filter, "--all-namespaces", "-o", "json", strings.Join(ars, ",")).Output()
	if err != nil {
		return []string{}, nil
	}

	if strings.TrimSpace(string(data)) == "" {
		return []string{}, nil
	}

	var res struct {
		Items []struct {
			ApiVersion string `json:"apiVersion"`
			Kind       string `json:"kind"`
		}
	}

	if err := json.Unmarshal(data, &res); err != nil {
		return nil, errors.WithStack(err)
	}

	for _, i := range res.Items {
		av := i.ApiVersion

		if !strings.Contains(av, "/") {
			av = fmt.Sprintf("core/%s", av)
		}

		rsh[fmt.Sprintf("%s/%s", av, i.Kind)] = true
	}

	rs := []string{}

	for r := range rsh {
		rs = append(rs, r)
	}

	sort.Strings(rs)

	return rs, nil
}

func templateHelpers() map[string]interface{} {
	return map[string]interface{}{
		"safe": func(s string) template.HTML {
			return template.HTML(fmt.Sprintf("%q", s))
		},
	}
}

func GenAtomReleaseCache(atomVersion, release string) string {
	return fmt.Sprintf("%s|%s", atomVersion, release)
}

func ParseAtomReleaseCache(cache string) (atomVerion string, relese string) {
	parts := strings.Split(cache, "|")
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "", ""
}

// SplitDocuments splits a release stream at its document boundaries: a line that is exactly "---", or "---" ending a line that starts with "#".
func SplitDocuments(data []byte) [][]byte {
	parts := [][]byte{}
	start, lineStart := 0, 0

	for i := range data {
		if data[i] != '\n' {
			continue
		}

		line := data[lineStart : i+1]

		switch {
		case bytes.Equal(line, []byte("---\n")):
			parts = append(parts, data[start:lineStart])
			start = i + 1
		case len(line) > 4 && line[0] == '#' && bytes.HasSuffix(line, []byte("---\n")):
			parts = append(parts, data[start:i-3])
			start = i + 1
		}

		lineStart = i + 1
	}

	return append(parts, data[start:])
}
