package k8s

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	atomv1 "github.com/convox/convox/pkg/atom/pkg/apis/atom/v1"
	av "github.com/convox/convox/pkg/atom/pkg/client/clientset/versioned"
	ic "github.com/convox/convox/pkg/atom/pkg/client/informers/externalversions/atom/v1"
	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/kctl"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	convoxv1 "github.com/convox/convox/provider/k8s/pkg/apis/convox/v1"
	"github.com/convox/logger"
	"github.com/pkg/errors"
	ac "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

type AtomController struct {
	provider   *Provider
	controller *kctl.Controller

	atom                av.Interface
	logger              *logger.Logger
	start               time.Time
	dependencyProcessor *sync.Map
	atomClient          *av.Clientset
}

func NewAtomController(p *Provider) (*AtomController, error) {
	atom, err := av.NewForConfig(p.Config)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	ac := &AtomController{
		atom:                atom,
		dependencyProcessor: &sync.Map{},
		provider:            p,
		logger:              logger.New("ns=atom-controller"),
		start:               time.Now().UTC(),
	}

	c, err := kctl.NewController(p.Namespace, "convox-atom-controller", ac)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	ac.controller = c

	return ac, nil
}

func (c *AtomController) Client() kubernetes.Interface {
	return c.provider.Cluster
}

func (c *AtomController) Informer() cache.SharedInformer {
	return ic.NewFilteredAtomInformer(c.atom, ac.NamespaceAll, 0, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc}, c.ListOptions)
}

func (c *AtomController) ListOptions(opts *am.ListOptions) {}

func (c *AtomController) Run() {
	ch := make(chan error)

	go c.controller.Run(ch)

	go c.runMarker()

	go c.runReleaseBuildCleanup()

	go common.Tick(time.Minute, c.syncAll)

	for err := range ch {
		fmt.Printf("err = %+v\n", err)
	}
}

func (a *AtomController) Start() error {
	return nil
}

func (a *AtomController) Stop() error {
	return nil
}

func (a *AtomController) Add(obj interface{}) error {
	d, err := assertAtom(obj)
	if err != nil {
		return errors.WithStack(err)
	}

	a.logger.Logf("atom add: %s/%s\n", d.Namespace, d.Name)

	return a.syncAtom(d)
}

func (a *AtomController) Delete(obj interface{}) error {
	d, err := assertAtom(obj)
	if err != nil {
		return errors.WithStack(err)
	}

	a.logger.Logf("atom delete: %s/%s\n", d.Namespace, d.Name)

	return nil
}

func (a *AtomController) Update(prev, cur interface{}) error {
	d, err := assertAtom(cur)
	if err != nil {
		return errors.WithStack(err)
	}

	a.logger.Logf("atom update: %s/%s\n", d.Namespace, d.Name)

	return a.syncAtom(d)
}

func (a *AtomController) syncAtom(obj *atomv1.Atom) error {
	a.logger.Logf("syncing atoms...")

	go a.updateNamespace(obj)

	a.provider.kickNetworkPolicy(obj.Namespace)

	a.startDependency(obj)

	return nil
}

func (a *AtomController) syncAll() error {
	if !a.controller.IsLeader.Load() {
		return nil
	}

	listResp, err := a.atom.AtomV1().Atoms(v1.NamespaceAll).List(a.provider.ctx, v1.ListOptions{})
	if err != nil {
		return errors.WithStack(err)
	}

	for i := range listResp.Items {
		a.startDependency(&listResp.Items[i])
	}

	return nil
}

func (a *AtomController) startDependency(obj *atomv1.Atom) {
	if obj.Status != "Pending" || len(obj.Spec.Dependencies) == 0 {
		return
	}

	if _, running := a.dependencyProcessor.LoadOrStore(dependencyKey(obj), true); !running {
		go a.processDependency(obj)
	}
}

func dependencyKey(obj *atomv1.Atom) string {
	return obj.Namespace + "/" + obj.Spec.CurrentVersion
}

func (a *AtomController) processDependency(obj *atomv1.Atom) {
	a.logger.Logf("start processing dependency for: %s", obj.Namespace)
	defer a.dependencyProcessor.Delete(dependencyKey(obj))
	for _, dep := range obj.Spec.Dependencies {
		rs := parseResourceSubstitutionId(dep)

		if rs.RType == podIdentityWaitType {
			if d := min(time.Until(time.UnixMilli(rs.Until)), podIdentityPropagation); d > 0 {
				_ = a.provider.systemLog(rs.Tid, rs.App, "state", time.Now(), fmt.Sprintf("Waiting %s for pod identity association to propagate", d.Round(time.Second)))
				time.Sleep(d)
			}
		}

		if strings.HasPrefix(rs.RType, "rds-") {
			if err := a.processRdsDependency(obj, dep); err != nil {
				a.logger.Logf("%s", err.Error())
				_ = a.provider.systemLog(rs.Tid, rs.App, "state", time.Now(), err.Error())
				return
			}
		}

		if strings.HasPrefix(rs.RType, "elasticache-") {
			if err := a.processElasticacheDependency(obj, dep); err != nil {
				a.logger.Logf("%s", err.Error())
				_ = a.provider.systemLog(rs.Tid, rs.App, "state", time.Now(), err.Error())
				return
			}
		}
	}
	if err := a.clearDependencies(obj); err != nil {
		a.logger.Logf("%s", err.Error())
		if len(obj.Spec.Dependencies) > 0 {
			rs := parseResourceSubstitutionId(obj.Spec.Dependencies[0])
			_ = a.provider.systemLog(rs.Tid, rs.App, "state", time.Now(), fmt.Sprintf("failed to patch atom dependency: %s", err))
		}
		return
	}
}

func (a *AtomController) processRdsDependency(obj *atomv1.Atom, dep string) error {
	rs := parseResourceSubstitutionId(dep)

	conn, err := a.provider.RdsProvisioner.GetConnectionInfo(a.provider.resourceSubstitutionStateId(rs))
	if err != nil {
		return fmt.Errorf("failed to get connection info for resource '%s': %s", rs.RName, err)
	}
	data, err := a.provider.releaseTemplateCustomResource(rs.Tid, &structs.App{
		Name: rs.App,
	}, nil, manifest.Resource{
		Type: rs.RType,
		Name: rs.RName,
	}, conn)
	if err != nil {
		return fmt.Errorf("failed to create resource '%s' connecton config: %s", rs.RName, err)
	}
	if err := a.resolveDependencyInAtomVersion(obj, dep, data); err != nil {
		return err
	}
	return nil
}

func (a *AtomController) processElasticacheDependency(obj *atomv1.Atom, dep string) error {
	rs := parseResourceSubstitutionId(dep)

	conn, err := a.provider.ElasticacheProvisioner.GetConnectionInfo(a.provider.resourceSubstitutionStateId(rs))
	if err != nil {
		return fmt.Errorf("failed to get connection info for resource '%s': %s", rs.RName, err)
	}
	data, err := a.provider.releaseTemplateCustomResource(rs.Tid, &structs.App{
		Name: rs.App,
	}, nil, manifest.Resource{
		Type: rs.RType,
		Name: rs.RName,
	}, conn)
	if err != nil {
		return fmt.Errorf("failed to create resource '%s' connecton config: %s", rs.RName, err)
	}
	if err := a.resolveDependencyInAtomVersion(obj, dep, data); err != nil {
		return err
	}
	return nil
}

func (a *AtomController) resolveDependencyInAtomVersion(obj *atomv1.Atom, dep string, data []byte) error {
	atomVersion, err := a.atom.AtomV1().AtomVersions(obj.Namespace).Get(a.provider.ctx, obj.Spec.CurrentVersion, v1.GetOptions{})
	if err != nil {
		return fmt.Errorf("failed to get atom version '%s': %s", obj.Spec.CurrentVersion, err)
	}

	atomVersion.Spec.Template = bytes.Replace(atomVersion.Spec.Template, []byte(dep), data, -1)

	_, err = a.atom.AtomV1().AtomVersions(atomVersion.Namespace).Update(a.provider.ctx, atomVersion, v1.UpdateOptions{})
	if err != nil {
		return fmt.Errorf("failed to patch atom version template '%s': %s", obj.Spec.CurrentVersion, err)
	}
	return err
}

func (a *AtomController) clearDependencies(obj *atomv1.Atom) error {
	for {
		live, err := a.atom.AtomV1().Atoms(obj.Namespace).Get(a.provider.ctx, obj.Name, v1.GetOptions{})
		if err != nil {
			return err
		}

		if live.Status != "Pending" || live.Spec.CurrentVersion != obj.Spec.CurrentVersion {
			return nil
		}

		live.Spec.Dependencies = nil

		if _, err := a.atom.AtomV1().Atoms(obj.Namespace).Update(a.provider.ctx, live, v1.UpdateOptions{}); !ae.IsConflict(err) {
			return err
		}
	}
}

func (a *AtomController) updateNamespace(obj *atomv1.Atom) {
	a.logger.Logf("updating namespace for atom %s/%s", obj.Namespace, obj.Name)

	if a.provider.namespaceInformer != nil {
		ns, err := a.provider.GetNamespaceFromInformer(obj.Namespace)
		if err == nil {
			if ns.Annotations != nil && ns.Annotations["convox.com/app-status"] == string(obj.Status) &&
				ns.Annotations["convox.com/app-atom-cur-version"] == obj.Spec.CurrentVersion {
				a.logger.Logf("namespace %s/%s already up to date", obj.Namespace, obj.Name)
				return
			}
		}
	}

	// An app whose first deploy was cancelled has no version to read.
	if obj.Spec.CurrentVersion == "" {
		return
	}

	atomv, err := a.atom.AtomV1().AtomVersions(obj.Namespace).Get(a.provider.ctx, obj.Spec.CurrentVersion, v1.GetOptions{})
	if err != nil {
		a.logger.Errorf("failed to get atom version '%s': %s", obj.Spec.CurrentVersion, err)
		return
	}

	// Create the patch data
	patchBytes, err := patchBytes(map[string]interface{}{
		"metadata": map[string]interface{}{
			"annotations": map[string]string{
				"convox.com/app-status":           string(obj.Status),
				"convox.com/app-release":          atomv.Spec.Release,
				"convox.com/app-atom-cur-version": obj.Spec.CurrentVersion,
			},
		},
	})
	if err != nil {
		a.logger.Errorf("failed to create patch bytes err=%q\n", err)
		return
	}

	_, err = a.provider.Cluster.CoreV1().Namespaces().Patch(a.provider.ctx, obj.Namespace, types.MergePatchType, patchBytes, am.PatchOptions{})
	if err != nil {
		fmt.Printf("failed to patch namespace '%s' err=%q\n", obj.Namespace, err)
		return
	}
}

// markPromotePending shows an accepted promote on the namespace while the
// AtomController may have no leader. ns must be read before the atom is applied.
func (p *Provider) markPromotePending(ns *ac.Namespace, id string) error {
	// AppGet reads the atom itself when there is no release here, and a promote
	// of the current release (AppUpdate) has no stale release to correct
	if cur := ns.Annotations["convox.com/app-release"]; cur == "" || cur == id {
		return nil
	}

	patch, err := patchBytes(map[string]interface{}{
		"metadata": map[string]interface{}{
			"resourceVersion": ns.ResourceVersion,
			"annotations": map[string]string{
				"convox.com/app-status":  "Pending",
				"convox.com/app-release": id,
			},
		},
	})
	if err != nil {
		return errors.WithStack(err)
	}

	_, err = p.Cluster.CoreV1().Namespaces().Patch(context.TODO(), ns.Name, types.MergePatchType, patch, am.PatchOptions{})
	if ae.IsConflict(err) { // the AtomController wrote first
		return nil
	}

	return errors.WithStack(err)
}

func assertAtom(v interface{}) (*atomv1.Atom, error) {
	d, ok := v.(*atomv1.Atom)
	if !ok {
		return nil, errors.WithStack(fmt.Errorf("could not assert atom for type: %T", v))
	}

	return d, nil
}

func (a *AtomController) runMarker() {
	for {
		// to make sure only one marker is running
		time.Sleep(30 * time.Second)
		if a.controller.IsLeader.Load() {
			break
		}
	}

	for {
		a.SyncMarker()

		time.Sleep(6 * time.Hour)
	}
}

func (a *AtomController) runReleaseBuildCleanup() {
	if a.provider.ReleasesToRetainAfterActive < 1 {
		return
	}

	for {
		// to make sure only one marker is running
		time.Sleep(30 * time.Second)
		if a.controller.IsLeader.Load() {
			break
		}
	}

	releaseCleaner := &releaseCleaner{
		provider:                        a.provider,
		engine:                          a.provider.Engine,
		releasesToRetainAfterActive:     a.provider.ReleasesToRetainAfterActive,
		releaseBuildCleanupIntervalHour: a.provider.ReleasesToRetainTaskRunIntervalHour,
		ctx:                             a.provider.ctx,
		cluster:                         a.provider.Cluster,
		convox:                          a.provider.Convox,
		systemNamespace:                 a.provider.Namespace,
		logger:                          logger.New("ns=release-cleaner"),
	}

	for {
		if err := releaseCleaner.Run(); err != nil {
			a.logger.Logf("release cleanup error: %s", err)
		}
		time.Sleep(30 * time.Second)
	}
}

func (a *AtomController) SyncMarker() {
	a.markOldbuilds()
	a.markOldReleases()
}

func (a *AtomController) markOldbuilds() {
	a.logger.Logf("marking old builds...")

	bItemsByNamespace := make(map[string][]convoxv1.Build)

	listOpts := am.ListOptions{
		LabelSelector: "!convox.io/marked-as",
	}

	for {
		bList, err := a.provider.Convox.ConvoxV1().Builds(am.NamespaceAll).List(listOpts)
		if err != nil {
			a.logger.Logf("failed to list builds: %s", err)
			return
		}

		for _, b := range bList.Items {
			if _, ok := bItemsByNamespace[b.Namespace]; !ok {
				bItemsByNamespace[b.Namespace] = []convoxv1.Build{}
			}
			bItemsByNamespace[b.Namespace] = append(bItemsByNamespace[b.Namespace], b)
		}

		if bList.GetContinue() == "" {
			break
		}
		listOpts.Continue = bList.GetContinue()
	}

	a.logger.Logf("fetched builds")

	for _, bItems := range bItemsByNamespace {
		sort.Slice(bItems, func(i, j int) bool {
			startedI, err := time.Parse(common.SortableTime, bItems[i].Spec.Started)
			if err != nil {
				startedI = bItems[i].CreationTimestamp.UTC()
			}
			startedJ, err := time.Parse(common.SortableTime, bItems[j].Spec.Started)
			if err != nil {
				startedI = bItems[j].CreationTimestamp.UTC()
			}
			// sort by creation time, so that the newest release comes first
			return startedI.After(startedJ)
		})

		for i, b := range bItems {
			if i >= 60 {
				patchBytes, err := patchBytes(map[string]interface{}{
					"metadata": map[string]interface{}{
						"labels": map[string]string{
							"convox.io/marked-as": "old",
						},
					},
				})
				if err != nil {
					a.logger.Errorf("failed to create patch bytes err=%q\n", err)
					return
				}
				_, err = a.provider.Convox.ConvoxV1().Builds(b.Namespace).Patch(b.Name, types.MergePatchType, patchBytes)
				if err != nil {
					a.logger.Errorf("failed to mark build '%s/%s' err=%q\n", b.Namespace, b.Name, err)
				}
				time.Sleep(50 * time.Millisecond) // to avoid rate limit
			}
		}
	}

	a.logger.Logf("finished marking old builds")
}

func (a *AtomController) markOldReleases() {
	a.logger.Logf("marking old released...")

	rListByNamespace := make(map[string][]convoxv1.Release)
	listOpts := am.ListOptions{
		LabelSelector: "!convox.io/marked-as",
	}

	for {
		rList, err := a.provider.Convox.ConvoxV1().Releases(am.NamespaceAll).List(listOpts)
		if err != nil {
			a.logger.Logf("failed to list releases: %s", err)
			return
		}

		for _, r := range rList.Items {
			if _, ok := rListByNamespace[r.Namespace]; !ok {
				rListByNamespace[r.Namespace] = []convoxv1.Release{}
			}
			rListByNamespace[r.Namespace] = append(rListByNamespace[r.Namespace], r)
		}

		if rList.GetContinue() == "" {
			break
		}
		listOpts.Continue = rList.GetContinue()
	}

	a.logger.Logf("fetched releases")

	for _, rItems := range rListByNamespace {
		sort.Slice(rItems, func(i, j int) bool {
			startedI, err := time.Parse(common.SortableTime, rItems[i].Spec.Created)
			if err != nil {
				startedI = rItems[i].CreationTimestamp.UTC()
			}
			startedJ, err := time.Parse(common.SortableTime, rItems[j].Spec.Created)
			if err != nil {
				startedI = rItems[j].CreationTimestamp.UTC()
			}
			// sort by creation time, so that the newest release comes first
			return startedI.After(startedJ)
		})

		for i, r := range rItems {
			if i >= 60 {
				patchBytes, err := patchBytes(map[string]interface{}{
					"metadata": map[string]interface{}{
						"labels": map[string]string{
							"convox.io/marked-as": "old",
						},
					},
				})
				if err != nil {
					a.logger.Errorf("failed to create patch bytes err=%q\n", err)
					return
				}
				_, err = a.provider.Convox.ConvoxV1().Releases(r.Namespace).Patch(r.Name, types.MergePatchType, patchBytes)
				if err != nil {
					a.logger.Errorf("failed to mark release '%s/%s' err=%q\n", r.Namespace, r.Name, err)
				}
				time.Sleep(50 * time.Millisecond) // to avoid rate limit
			}
		}
	}

	a.logger.Logf("finished marking old releases")
}
