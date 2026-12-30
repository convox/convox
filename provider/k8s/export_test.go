package k8s

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/convox/convox/pkg/billing"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/pkg/validator"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// SkopeoExecForTest exposes the skopeo binary launcher for unit tests in
// build-import-image flows (added in PR #1018). Tests substitute a stub
// command-runner; production code paths must NOT touch this hook.
var SkopeoExecForTest = &skopeoExec

var SkopeoForTest = (*Provider).skopeo

var BuildKeepaliveForTest = &buildKeepalive

var WithKeepaliveForTest = withKeepalive

// MaxConcurrentImportsForTest exposes the import-limiter cap for tests that
// verify the 409 backpressure path. Tests must call ResetImportSlotsForTest
// after mutating this value to rebuild the slot channel at the new capacity;
// otherwise the channel size baked in by the first production use wins.
// Test-only; production callers reference maxConcurrentImports directly.
var MaxConcurrentImportsForTest = &maxConcurrentImports

// ResetImportSlotsForTest re-creates the limiter channel sized to the current
// maxConcurrentImports and clears the lazy-init guard. Tests must call this
// AFTER mutating MaxConcurrentImportsForTest and again on cleanup to leave a
// fresh channel for the next test in the suite. Holds importSlotsMu so a
// concurrent acquire/release in a still-running goroutine sees a stable
// snapshot. Test-only.
func ResetImportSlotsForTest() {
	importSlotsMu.Lock()
	defer importSlotsMu.Unlock()
	importSlots = make(chan struct{}, maxConcurrentImports)
	importSlotsOnce = sync.Once{}
	importSlotsOnce.Do(func() {})
}

// AccumulateBudgetAppForTest is a test-only hook exposing the per-app
// accumulator tick without the leader-election + polling scaffolding. A
// variadic `now` lets tests inject a deterministic clock; omit it to use
// time.Now().UTC(). Internally threads context.Background() so the existing
// 30+ tests that do not exercise cancellation continue to compile against
// the unexported accumulator path's ctx-aware signature. Tests that want to
// drive cancellation must use AccumulateBudgetAppCtxForTest instead.
// Production callers must use the leader-election entry point
// (runBudgetAccumulator) instead.
func AccumulateBudgetAppForTest(p *Provider, app string, now ...time.Time) error {
	t := time.Now().UTC()
	if len(now) > 0 {
		t = now[0]
	}
	return p.accumulateBudgetApp(context.Background(), app, t)
}

// AccumulateBudgetAppCtxForTest is the ctx-aware test hook: it mirrors
// AccumulateBudgetAppForTest but lets a caller supply a cancellable ctx so
// shutdown-cancellation behavior on the namespace Get/Update RPCs can be
// asserted. Pass context.Background() if the test does not exercise
// cancellation. Test-only; production callers must use the leader-election
// entry point.
func AccumulateBudgetAppCtxForTest(p *Provider, ctx context.Context, app string, now time.Time) error {
	return p.accumulateBudgetApp(ctx, app, now)
}

// RunBudgetAccumulatorForTest exposes the unexported accumulator entry
// point so deterministic shutdown-lifecycle tests can drive a controlled
// ctx without standing up the leader-election scaffolding. Production
// callers MUST NOT use this -- the only correct entry point in production
// is RunUsingLeaderElection -> p.runBudgetAccumulator. Test-only.
func RunBudgetAccumulatorForTest(p *Provider, ctx context.Context) {
	p.runBudgetAccumulator(ctx)
}

// AccumulateBudgetTickForTest exposes the per-tick walk so the per-app
// cancellation test can assert the ctx.Err() check at the top of the
// for-loop short-circuits remaining apps mid-walk. Test-only.
func AccumulateBudgetTickForTest(p *Provider, ctx context.Context) error {
	return p.accumulateBudgetTick(ctx)
}

// BudgetTickShutdownGraceForTest exposes the shutdown-grace constant for
// lifecycle tests that need to assert wait timing relative to the
// production grace window. Test-only.
func BudgetTickShutdownGraceForTest() time.Duration {
	return budgetTickShutdownGrace
}

// DominantResourceFractionForTest exposes the dominant-resource attribution
// formula for unit tests. Kept a thin wrapper — the production function
// signature must stay internal because it couples to v1.Pod/v1.Node
// pointers we do not want leaking into the package's public surface.
// Test-only; production code calls dominantResourceFraction directly.
func DominantResourceFractionForTest(pod *v1.Pod, node *v1.Node, price billing.InstancePrice) float64 {
	return dominantResourceFraction(pod, node, price)
}

// NodeInstanceTypeForTest exposes the node-label priority helper for tests
// that exercise node-label fallback logic
// (`node.kubernetes.io/instance-type` → `beta.kubernetes.io/instance-type`).
// Test-only; production callers use nodeInstanceType directly.
func NodeInstanceTypeForTest(n *v1.Node) string {
	return nodeInstanceType(n)
}

// NodeCapacityTypeForTest exposes the dual-signal capacity-type reader for
// tests that exercise the karpenter.sh/capacity-type label vs
// eks.amazonaws.com/capacityType annotation precedence + nil-safety.
// Test-only; production callers use nodeCapacityType directly.
func NodeCapacityTypeForTest(n *v1.Node) string {
	return nodeCapacityType(n)
}

// SanitizeAckByForTest exposes the ack_by audit-string sanitizer for tests.
// The sanitizer caps length at 256 runes and strips control characters to
// guard against annotation-size DoS and webhook/log injection. Test-only;
// production callers use sanitizeAckBy directly.
func SanitizeAckByForTest(s string) string {
	return sanitizeAckBy(s)
}

// TriggersCRDChoiceForTest exposes the internal triggersCRDChoice CRD
// dispatcher for blackbox tests in package k8s_test. Returns "keda" when
// any trigger is gpuUtilization or queueDepth; "hpa" otherwise.
func TriggersCRDChoiceForTest(triggers []structs.TriggerSpec) string {
	return triggersCRDChoice(triggers)
}

var ScaledObjectDeleteWaitForTest = &scaledObjectDeleteWait

// RedactedParamsForTest exposes the comma-joined redactedParams string so the
// alphabetical-order regression test in telemetry_test.go can validate ordering
// without leaking the package-private symbol into production callers. Test-only;
// production code must not reference this hook.
var RedactedParamsForTest = &redactedParams

// SetWebhookClientTimeoutForTest overrides the default webhook timeout so
// unit tests can install a sub-second deadline without waiting 30s real
// time. Returns a restore function that the test must defer to reinstate
// the production 30s timeout. Test-only; production code paths must NOT
// touch this hook.
func SetWebhookClientTimeoutForTest(d time.Duration) func() {
	prev := webhookClientTimeout
	webhookClientTimeout = d
	return func() { webhookClientTimeout = prev }
}

var checkedWebhookTransport, checkedPrometheusTransport = webhookClient.Transport, prometheusTransport

// SetDialCheckForTest turns the dial-time address check of the webhook and Prometheus clients on or off. Returns a restore function.
func SetDialCheckForTest(on bool) func() {
	prevClient, prevProm := webhookClient, prometheusTransport
	c := *webhookClient
	c.Transport, prometheusTransport = nil, nil
	if on {
		c.Transport, prometheusTransport = checkedWebhookTransport, checkedPrometheusTransport
	}
	webhookClient = &c
	return func() { webhookClient, prometheusTransport = prevClient, prevProm }
}

// SetWebhooksForTest installs a webhook URL slice on the provider so unit
// tests can drive EventSend's dispatch loop without booting the
// controller_webhook informer. Test-only.
func SetWebhooksForTest(p *Provider, urls []string) {
	if p.webhookState == nil {
		p.webhookState = &webhookState{}
	}
	p.webhookState.mu.Lock()
	p.webhookState.urls = urls
	p.webhookState.populated = true
	p.webhookState.mu.Unlock()
}

// SetWebhookReceiversForTest pre-populates the receivers cache directly
// with parsed (url + per-URL timeout) entries. EventSend prefers
// receivers when populated; this lets per-URL timeout tests bypass the
// urls-string-to-entry parse path and assert dispatch behavior with a
// per-URL timeout. Test-only.
func SetWebhookReceiversForTest(p *Provider, entries []WebhookEntryForTest) {
	if p.webhookState == nil {
		p.webhookState = &webhookState{}
	}
	internal := make([]webhookEntry, 0, len(entries))
	for _, e := range entries {
		internal = append(internal, webhookEntry(e))
	}
	p.webhookState.mu.Lock()
	p.webhookState.receivers = internal
	p.webhookState.populated = true
	p.webhookState.mu.Unlock()
}

// WebhookEntryForTest is the test-facing alias of the package-private
// webhookEntry struct. Mirrors the same shape; callers do not need to
// import the unexported type. Test-only.
type WebhookEntryForTest struct {
	Name    string
	URL     string
	Timeout time.Duration
}

// ParseWebhookEntryForTest exposes the package-private parser so unit tests
// can assert the JSON / plain-URL / empty-URL branch table directly. The
// (entry, skip) tuple matches the production helper's contract.
// Test-only.
func ParseWebhookEntryForTest(name, raw string) (WebhookEntryForTest, bool) {
	entry, skip := parseWebhookEntry(name, raw)
	return WebhookEntryForTest(entry), skip
}

// DefaultWebhookTimeoutForTest returns the package-private
// defaultWebhookTimeout constant so unit tests can compare per-URL
// timeouts against the production default without a magic-number
// duplicate. Test-only.
func DefaultWebhookTimeoutForTest() time.Duration {
	return defaultWebhookTimeout
}

// DispatchWebhookForTest exposes the package-private dispatch entry point
// for unit tests that exercise transport, status, and timeout paths without
// going through EventSend's goroutine fan-out. Test-only.
func DispatchWebhookForTest(url string, body []byte) error {
	return dispatchWebhook(url, body)
}

// DispatchWebhookSafelyForTest exposes the panic-recovery wrapper for unit
// tests that need to assert recover() catches a deliberate panic. The
// signingKeys arg is variadic so existing unsigned call sites keep
// working with no source change. Test-only.
func DispatchWebhookSafelyForTest(url string, body []byte, signingKeys ...[]byte) {
	(&Provider{}).dispatchWebhookSafely(url, body, signingKeys, webhookClientTimeout)
}

// DispatchWebhookSafelyWithTimeoutForTest is the per-URL timeout entry
// point. Tests that exercise the JSON-encoded receiver config form pass
// an explicit timeout here. Test-only.
func DispatchWebhookSafelyWithTimeoutForTest(url string, body []byte, signingKeys [][]byte, timeout time.Duration) {
	(&Provider{}).dispatchWebhookSafely(url, body, signingKeys, timeout)
}

// RedactURLHostForTest exposes the host-only URL redactor so tests can
// assert query-string secrets never reach log output. Test-only.
func RedactURLHostForTest(raw string) string {
	return redactURLHost(raw)
}

// RedactedWebhookURLForTest exposes the scheme+host URL redactor used by
// :armed/:fired payload emit sites. Distinct from RedactURLHostForTest:
// returns an RFC 3986-valid URL so user webhook receivers parsing
// payload.webhook_url with new URL(...) don't throw.
func RedactedWebhookURLForTest(raw string) string {
	return redactedWebhookURL(raw)
}

// SetDispatchWebhookFnForTest swaps the inner dispatcher invoked from
// within dispatchWebhookSafely's recover scope so unit tests can install a
// stub that panics, returns a specific error, or counts invocations.
// Setting the hook also flips dispatchHookOverridden so the safely-wrapper
// routes through the (url, body) signature; this preserves legacy test
// stubs that don't know about signingKeys. Returns a restore function the
// test must defer to reinstate the production dispatcher. Test-only.
func SetDispatchWebhookFnForTest(fn func(url string, body []byte) error) func() {
	prev := dispatchWebhookFn
	prevOverride := dispatchHookOverridden
	dispatchWebhookFn = fn
	dispatchHookOverridden = true
	return func() {
		dispatchWebhookFn = prev
		dispatchHookOverridden = prevOverride
	}
}

// SetDispatchWebhookSignedFnForTest swaps the signed dispatcher so
// integration tests can intercept (url, body, signingKeys, timeout) calls
// and assert keys + timeout are threaded through correctly. Returns a
// restore function. Test-only; production callers MUST NOT touch this hook.
func SetDispatchWebhookSignedFnForTest(fn func(url string, body []byte, signingKeys [][]byte, timeout time.Duration) error) func() {
	prev := dispatchWebhookSignedFn
	dispatchWebhookSignedFn = func(url string, body []byte, keys [][]byte, timeout time.Duration, _ validator.AllowFunc) error {
		return fn(url, body, keys, timeout)
	}
	return func() { dispatchWebhookSignedFn = prev }
}

// SetWebhookSSRFValidatorForTest swaps the SSRF guard applied to webhook
// URLs at create AND dispatch time. Tests that use httptest.NewServer
// (loopback IPs) install a permissive stub via this hook; tests that
// explicitly verify SSRF rejection install a strict stub. Returns a
// restore function. Test-only; production callers MUST NOT touch this
// hook.
//
// The default validator ((*Provider).webhookURLAllowed) rejects RFC 1918,
// loopback, link-local (incl. IMDS), CGNAT, IPv6 ULA, unspecified, and the
// "localhost" reserved name, except an https name that resolves only to the
// router Service ClusterIP. The .svc.cluster.local suffix is allow-listed.
func SetWebhookSSRFValidatorForTest(fn func(url string) error) func() {
	prev := webhookSSRFValidator
	webhookSSRFValidator = func(_ *Provider, raw string) error { return fn(raw) }
	// Reset the per-URL log dedup so a new test doesn't observe a stale
	// "already logged" entry from a previous test in the same package.
	webhookSSRFLogged = sync.Map{}
	return func() {
		webhookSSRFValidator = prev
		webhookSSRFLogged = sync.Map{}
	}
}

// UseDefaultWebhookSSRFValidatorForTest reinstalls the production webhook
// guard over the permissive one TestMain sets. Returns a restore function.
func UseDefaultWebhookSSRFValidatorForTest() func() {
	prev := webhookSSRFValidator
	webhookSSRFValidator = (*Provider).webhookURLAllowed
	webhookSSRFLogged = sync.Map{}
	return func() {
		webhookSSRFValidator = prev
		webhookSSRFLogged = sync.Map{}
	}
}

// SetWebhookLookupIPForTest swaps the DNS lookup the default webhook guard
// uses. Returns a restore function.
func SetWebhookLookupIPForTest(fn func(host string) ([]net.IP, error)) func() {
	prev := webhookLookupIP
	webhookLookupIP = fn
	return func() { webhookLookupIP = prev }
}

// ResetWebhookSSRFLoggedForTest clears the per-URL "already-logged"
// dedup map without swapping the validator. Useful for tests that want
// to assert the dedup behavior itself (first call logs; second call
// silent). Test-only.
func ResetWebhookSSRFLoggedForTest() {
	webhookSSRFLogged = sync.Map{}
}

// DispatchWebhookSignedForTest exposes the signed dispatcher so unit tests
// can drive a single signed POST without going through EventSend's
// goroutine fan-out. Uses the package-default webhookClientTimeout to
// preserve existing unsigned test-stub semantics. Test-only.
func DispatchWebhookSignedForTest(url string, body []byte, signingKeys [][]byte) error {
	return dispatchWebhookSigned(url, body, signingKeys, webhookClientTimeout, nil)
}

// DispatchWebhookSignedWithTimeoutForTest is the per-URL timeout entry
// point for the signed dispatcher. Tests that assert the per-URL
// timeout value reaches the request use this form. Test-only.
func DispatchWebhookSignedWithTimeoutForTest(url string, body []byte, signingKeys [][]byte, timeout time.Duration) error {
	return dispatchWebhookSigned(url, body, signingKeys, timeout, nil)
}

// SetWebhookSigningKeyForTest installs a webhook signing key on a test
// Provider so EventSend's parse-and-sign path can be exercised without
// running FromEnv. Test-only; production callers MUST NOT touch.
func SetWebhookSigningKeyForTest(p *Provider, key string) {
	p.WebhookSigningKey = key
}

// SetWebhookClientTransportForTest swaps the http.RoundTripper used by
// the package-scoped webhook client. Used by header-collision tests to
// observe the request as it leaves the client. Returns a restore
// function the test must defer. Test-only.
func SetWebhookClientTransportForTest(rt http.RoundTripper) func() {
	prev := webhookClient
	c := *webhookClient
	c.Transport = rt
	webhookClient = &c
	return func() { webhookClient = prev }
}

// ShutdownServiceForTest exposes the per-service shutdown algorithm
// (Replicas=0 PATCH + paused-replicas annotation).
// Test-only; production callers go through accumulateBudgetTick.
func ShutdownServiceForTest(p *Provider, app, svc string) error {
	return p.shutdownService(context.Background(), app, svc)
}

// ApplyPausedReplicasAnnotationForTest exposes the KEDA paused-replicas
// annotation write path (idempotent).
func ApplyPausedReplicasAnnotationForTest(p *Provider, ns, name string) error {
	return p.applyPausedReplicasAnnotation(context.Background(), ns, name)
}

func ClearPausedReplicasAnnotationForTest(p *Provider, ns, name string) error {
	return p.clearPausedReplicasAnnotation(context.Background(), ns, name)
}

func StripAtomLabelFromOverrideCRDForTest(p *Provider, app, service string) {
	p.stripAtomLabelFromOverrideCRD(app, service, TriggersCRDKeda)
}

// WriteBudgetShutdownStateAnnotationForTest exposes the writer for tests
// that need to seed an annotation for restore/GC scenarios.
func WriteBudgetShutdownStateAnnotationForTest(p *Provider, app string, s *structs.AppBudgetShutdownState) error {
	return p.writeBudgetShutdownStateAnnotation(context.Background(), app, s, "")
}

// WriteFlapSuppressedUntilAnnotationForTest exposes the flap-suppressed
// annotation writer so tests can seed the cooldown carry-over state for
// :flap-suppressed lifecycle scenarios. Test-only.
func WriteFlapSuppressedUntilAnnotationForTest(p *Provider, app string, until time.Time) error {
	return p.writeFlapSuppressedUntilAnnotation(context.Background(), app, until)
}

// ReadBudgetShutdownStateAnnotationForTest exposes the parser for tests
// that need to assert the annotation parse error paths (corrupt JSON,
// future schema version, missing required fields).
func ReadBudgetShutdownStateAnnotationForTest(ann map[string]string) (*structs.AppBudgetShutdownState, error) {
	return readBudgetShutdownStateAnnotation(ann)
}

// RestoreFromAnnotationForTest exposes the restore loop for tests that
// drive the per-service restore + pre-flight check path.
func RestoreFromAnnotationForTest(p *Provider, app, ackBy string, state *structs.AppBudgetShutdownState, trigger string) error {
	return p.restoreFromAnnotation(context.Background(), app, ackBy, state, trigger)
}

// RunStaleAnnotationGCForTest exposes the unconditional-GC for tests
// that drive lifecycle-terminal-state cleanup scenarios.
func RunStaleAnnotationGCForTest(p *Provider, app string, tickInterval time.Duration) error {
	return p.runStaleAnnotationGC(context.Background(), app, tickInterval)
}

// GenerateShutdownTickIDForTest exposes the UUID-like generator for
// uniqueness assertions.
func GenerateShutdownTickIDForTest(now time.Time) string {
	return generateShutdownTickID(now)
}

// ShutdownPlanForTest is the test-friendly alias for the unexported
// shutdownPlan struct so the ordering helper can be exercised without
// the full plan-build path.
type ShutdownPlanForTest struct {
	Service     string
	Replicas    int32
	HasKeda     bool
	GraceSecs   int64
	Cost        float64
	LastUpdated time.Time
}

// OrderShutdownPlansForTest exposes the ordering helper.
func OrderShutdownPlansForTest(in []ShutdownPlanForTest, order string) []ShutdownPlanForTest {
	internal := make([]shutdownPlan, len(in))
	for i, p := range in {
		internal[i] = shutdownPlan(p)
	}
	out := orderShutdownPlans(internal, order)
	res := make([]ShutdownPlanForTest, len(out))
	for i, p := range out {
		res[i] = ShutdownPlanForTest(p)
	}
	return res
}

// ReconcileAutoShutdownWithManifestForTest exposes the post-manifest-load
// tail of reconcileAutoShutdown so the full lifecycle (armed → fired →
// restored, plus :expired / :flap-suppressed / :noop reasons) can be
// exercised end-to-end without standing up Atom + ReleaseGet mocking.
// The caller pre-builds the manifest, the namespace pointer (so the
// flap-suppressed and dedup annotation reads find the test fixture), the
// shutdown-state pointer (or nil for first-tick arming), and the budget
// state. Production code path is unaffected — production calls
// reconcileAutoShutdown which loads the manifest then forwards here.
// Test-only; production callers MUST go through accumulateBudgetApp.
func ReconcileAutoShutdownWithManifestForTest(p *Provider, ctx context.Context, app string, cfg *structs.AppBudget, baseState *structs.AppBudgetState, m *manifest.Manifest, now time.Time) {
	if cfg == nil || cfg.AtCapAction != structs.BudgetAtCapActionAutoShutdown {
		return
	}
	if !p.costTrackingEnabled() {
		return
	}
	nsName := p.AppNamespace(app)
	ns, err := p.Cluster.CoreV1().Namespaces().Get(ctx, nsName, am.GetOptions{})
	if err != nil {
		return
	}
	state, parseErr := readBudgetShutdownStateAnnotation(ns.Annotations)
	if parseErr != nil {
		// Mirror production: dedup gate + persist-then-emit ordering
		// from budget_auto_shutdown.go.
		if !p.stateCorruptDedupExpired(ns.Annotations, now) {
			return
		}
		if perr := p.patchNamespaceStringAnnotation(ctx, app, structs.BudgetShutdownStateCorruptFiredAtAnnotation, now.UTC().Format(time.RFC3339)); perr == nil {
			p.fireFailedEventStateCorrupt(app, cfg, baseState, now)
		}
		return
	}
	// Mirror production's clean-parse dedup-clear at
	// budget_auto_shutdown.go:79-82.
	if _, ok := ns.Annotations[structs.BudgetShutdownStateCorruptFiredAtAnnotation]; ok {
		_ = p.deleteNamespaceAnnotation(ctx, app, structs.BudgetShutdownStateCorruptFiredAtAnnotation)
	}
	// Mirror production's inline manual-detected armed-window branch
	// at budget_auto_shutdown.go:84-102 (delete-then-emit ordering).
	if state != nil && state.ArmedAt != nil && !state.ArmedAt.IsZero() &&
		(state.ShutdownAt == nil || state.ShutdownAt.IsZero()) {
		if p.armedWindowManuallyScaledUp(ctx, app, state.Services) {
			derr := p.deleteBudgetShutdownStateAnnotation(ctx, app)
			if derr == nil || ae.IsNotFound(derr) {
				p.fireCancelledEvent(app, cfg, baseState, state, "system", "manual-detected", 0, 0, "", now)
			}
			return
		}
	}
	// Branches (1) and (2) — :expired and manual-detected :restored —
	// run before the manifest is loaded in production. Mirror the order
	// here so tests can exercise them without supplying a manifest the
	// branch wouldn'\''t actually consult.
	if handled := p.reconcileAutoShutdownPreManifest(ctx, app, cfg, state, baseState, now); handled {
		return
	}
	if baseState == nil || baseState.AlertFiredAtCap.IsZero() {
		return
	}
	// Re-read ns so any persistShutdownState writes from the pre-manifest
	// branches are reflected (the production path does not need this
	// because pre-manifest branches return early on success).
	ns, err = p.Cluster.CoreV1().Namespaces().Get(ctx, nsName, am.GetOptions{})
	if err != nil {
		return
	}
	state, _ = readBudgetShutdownStateAnnotation(ns.Annotations)
	p.reconcileAutoShutdownWithManifest(ctx, app, cfg, baseState, ns, state, m, now)
}

// PatchDeploymentWithRetryForTest exposes patchDeploymentWithRetry for
// unit-testing the retry + classification helper without needing a fully
// initialized Provider.
func PatchDeploymentWithRetryForTest(ctx context.Context, client kubernetes.Interface, ns, name string, pt types.PatchType, data []byte) (string, error) {
	return patchDeploymentWithRetry(ctx, client, ns, name, pt, data)
}

// SetPatchRetryBackoffsForTest installs a faster backoff schedule for
// the patch-retry helper so tests do not sleep for 5 real seconds.
// Returns a restore function.
func SetPatchRetryBackoffsForTest(backoffs []time.Duration) func() {
	prev := patchWithRetryBackoffsForTest
	patchWithRetryBackoffsForTest = backoffs
	return func() { patchWithRetryBackoffsForTest = prev }
}

// SetPatchAttemptTimeoutForTest overrides the per-attempt timeout used
// by patchAttemptContext. Pass 0 to disable the timeout entirely. Returns
// a restore function.
func SetPatchAttemptTimeoutForTest(d time.Duration) func() {
	prev := patchAttemptTimeoutForTest
	patchAttemptTimeoutForTest = d
	return func() { patchAttemptTimeoutForTest = prev }
}

// PatchAttemptContextForTest exposes patchAttemptContext for unit-testing
// the per-attempt deadline behavior without needing a fully initialized
// Provider.
func PatchAttemptContextForTest(parent context.Context) (context.Context, context.CancelFunc) {
	return patchAttemptContext(parent)
}

// AppBudgetLockMapHasForTest reports whether appBudgetLockMap currently
// holds an entry for the given app name. Used by tests that verify
// AppDelete drops the per-app mutex so the map doesn't grow unbounded.
func AppBudgetLockMapHasForTest(app string) bool {
	appBudgetLockMapMu.Lock()
	defer appBudgetLockMapMu.Unlock()
	_, ok := appBudgetLockMap[app]
	return ok
}

// AcquireAppBudgetLockForTest is a no-op-on-fast-path helper that ensures
// an appBudgetLockMap entry exists for `app`. Tests use it to seed the map
// before exercising RemoveAppLock. Test-only.
func AcquireAppBudgetLockForTest(app string) {
	_ = appBudgetLock(app)
}

// RunReleasePromoteWatcherForTest exposes the watcher state machine so unit
// tests can drive a single watcher goroutine to its terminal emit without
// going through ReleasePromote's request entry point. The test must seed
// the namespace's `convox.com/app-status` and `convox.com/app-release`
// annotations to drive the state transitions. Test-only.
func RunReleasePromoteWatcherForTest(p *Provider, ctx context.Context, app string, state *structs.ReleasePromoteWatchState) {
	// Acquire slot (mirror production flow); the watcher's defer releases it.
	_, release := tryAcquireWatchSlot(app, state.ReleaseID)
	p.runReleasePromoteWatcher(ctx, p.AppNamespace(app), app, state, release)
}

// LaunchReleasePromoteWatcherForTest exposes the promote-path launch so tests
// can assert the watcher outlives the request context it was started from.
// Test-only.
func LaunchReleasePromoteWatcherForTest(p *Provider, app string, state *structs.ReleasePromoteWatchState) {
	p.launchReleasePromoteWatcher(app, state)
}

// WithContextForTest returns the request-scoped provider copy as a concrete
// *Provider so tests can drive request-path code. Test-only.
func WithContextForTest(p *Provider, ctx context.Context) *Provider {
	pp, _ := p.WithContext(ctx).(*Provider)
	return pp
}

// ReleaseTemplateServicesForTest exposes the unexported releaseTemplateServices
// helper so unit tests can drive the override-honor path without the full
// ReleasePromote / Atom.Apply / template-render scaffolding. Test-only;
// production callers must go through ReleasePromote which wraps this helper.
func ReleaseTemplateServicesForTest(p *Provider, a *structs.App, e structs.Environment, r *structs.Release, ss manifest.Services, opts structs.ReleasePromoteOptions) ([]byte, error) {
	return p.releaseTemplateServices(a, e, r, ss, opts)
}

// ScanReleasePromoteAnnotationsForTest exposes the cold-start GC scan so
// tests can drive recovery scenarios deterministically (single tick;
// no 15s warmup wait). Test-only.
func ScanReleasePromoteAnnotationsForTest(p *Provider, ctx context.Context) {
	p.scanReleasePromoteAnnotations(ctx)
}

// WriteReleasePromoteWatchAnnotationForTest exposes the writer so tests can
// seed annotations without going through ReleasePromote. Test-only.
func WriteReleasePromoteWatchAnnotationForTest(p *Provider, ctx context.Context, app string, state *structs.ReleasePromoteWatchState) error {
	return p.writeReleasePromoteWatchAnnotation(ctx, app, state)
}

// DeleteReleasePromoteWatchAnnotationForTest exposes the delete path so
// tests can clean up between scenarios. Test-only.
func DeleteReleasePromoteWatchAnnotationForTest(p *Provider, ctx context.Context, app string) error {
	return p.deleteReleasePromoteWatchAnnotation(ctx, p.AppNamespace(app))
}

// EmitReleasePromoteResultForTest exposes the emitter so tests can pin
// the action-name-from-status mapping (success -> app:promote:completed,
// error -> app:promote:errored, cancelled -> app:promote:cancelled).
// Test-only.
func EmitReleasePromoteResultForTest(p *Provider, app string, state *structs.ReleasePromoteWatchState, status, errMsg, bailReason string) {
	p.emitReleasePromoteResult(app, state, status, errMsg, bailReason)
}

// TryAcquireReleasePromoteWatchSlotForTest exposes the per-(app, release-id)
// watch-slot acquisition primitive so unit tests can pin the no-double-launch
// invariant. Test-only.
func TryAcquireReleasePromoteWatchSlotForTest(app, releaseID string) (bool, func()) {
	return tryAcquireWatchSlot(app, releaseID)
}

// ReleasePromoteWatchSlotHeldForTest reports whether a watch slot is
// currently held for a given (app, release-id) pair. Used to assert
// per-promote slot teardown after watcher exit. Test-only.
func ReleasePromoteWatchSlotHeldForTest(app, releaseID string) bool {
	return releasePromoteWatchSlotHeldForTest(app, releaseID)
}

// ReleasePromoteWatchPollIntervalForTest exposes the polling cadence
// constant so tests can choose timing windows aligned with production.
// Test-only.
func ReleasePromoteWatchPollIntervalForTest() time.Duration {
	return releasePromoteWatchPollInterval
}

// ReleasePromoteWatchGracePeriodForTest exposes the grace-period constant
// for tests that pin the deadline + 30s grace timing. Test-only.
func ReleasePromoteWatchGracePeriodForTest() time.Duration {
	return releasePromoteWatchGracePeriod
}

// SetReleasePromoteWatchPollIntervalForTest overrides the watcher's tick
// cadence so unit tests don't sleep 3 real seconds per state transition.
// Returns a restore function the test must defer to reinstate production
// timing. Test-only; production callers MUST NOT touch.
func SetReleasePromoteWatchPollIntervalForTest(d time.Duration) func() {
	prev := releasePromoteWatchPollInterval
	releasePromoteWatchPollInterval = d
	return func() { releasePromoteWatchPollInterval = prev }
}

// SetReleasePromoteWatchGracePeriodForTest overrides the deadline grace
// period so tests can assert the timeout behavior without 30s sleeps.
// Returns a restore function. Test-only.
func SetReleasePromoteWatchGracePeriodForTest(d time.Duration) func() {
	prev := releasePromoteWatchGracePeriod
	releasePromoteWatchGracePeriod = d
	return func() { releasePromoteWatchGracePeriod = prev }
}

// SetReleasePromoteWatcherPanicHookForTest installs an injectable panic
// trigger that fires from within the watcher's polling tick. Used by
// the panic-recovery unit test to validate the outer-defer recover()
// emits app:promote:errored AND that the LIFO bare-defer release()
// drops the slot even when the cleanup defer also panics. Returns a
// restore function the test must defer to clear the hook. Test-only;
// production code paths must NOT touch this hook.
func SetReleasePromoteWatcherPanicHookForTest(hook func(app, releaseID string)) func() {
	prev := releasePromoteWatcherPanicHookForTest
	releasePromoteWatcherPanicHookForTest = hook
	return func() { releasePromoteWatcherPanicHookForTest = prev }
}

// SetReleasePromoteCleanupDeferPanicHookForTest installs an injectable
// panic trigger that fires from inside the cleanup defer (after the
// inner recover() but before the LIFO bare-defer release() runs). Used
// by the cleanup-defer-panic test to validate the redundant safety
// guarantee that release() is always invoked even when the cleanup
// defer itself panics. Returns a restore function. Test-only.
func SetReleasePromoteCleanupDeferPanicHookForTest(hook func(app, releaseID string)) func() {
	prev := releasePromoteCleanupDeferPanicHookForTest
	releasePromoteCleanupDeferPanicHookForTest = hook
	return func() { releasePromoteCleanupDeferPanicHookForTest = prev }
}

// DeleteReleasePromoteWatchAnnotationIfMatchesForTest exposes the
// supersession-aware delete variant so unit tests can assert the
// read-before-delete invariant directly without driving the full
// watcher lifecycle. Test-only.
func DeleteReleasePromoteWatchAnnotationIfMatchesForTest(p *Provider, ctx context.Context, app, expectedReleaseID string) (bool, error) {
	return p.deleteReleasePromoteWatchAnnotationIfMatches(ctx, p.AppNamespace(app), expectedReleaseID)
}

// EffectiveProgressDeadlineForTest and its siblings expose the fast-fail
// resolution chain so tests can pin precedence without a full promote.
// Test-only.
func EffectiveProgressDeadlineForTest(s *manifest.Service, rackDefault int) int {
	return clampProgressDeadline(effectiveProgressDeadline(s, rackDefault))
}

func EffectiveCrashRestartLimitForTest(s *manifest.Service, rackDefault int) int {
	return effectiveCrashRestartLimit(s, rackDefault)
}

func FastFailStateForPromoteForTest(p *Provider, ss manifest.Services) (map[string]int, map[string]int, int) {
	return p.fastFailStateForPromote(ss)
}

func DeadlineExceededServiceForTest(deps []appsv1.Deployment, opted map[string]int, startedAt time.Time) string {
	return deadlineExceededService(deps, opted, startedAt)
}

func CrashRestartExceededForTest(pods []v1.Pod, limits map[string]int, startedAt time.Time) (string, int, int) {
	return crashRestartExceeded(pods, limits, startedAt)
}

func MapAppStatusToWatchResultForTest(atomStatus string) (string, string, bool) {
	return mapAppStatusToWatchResult(atomStatus)
}

func IsRollbackStatusForTest(atomStatus string) bool {
	return isRollbackStatus(atomStatus)
}

func BailReasonOverridesErrorForTest(errMsg string) bool {
	return bailReasonOverridesError(errMsg)
}

// HashParamValueForTest exposes the per-Provider hashParamValue method so
// telemetry_test.go can assert the salting invariant (same rack = same hash,
// different rack UIDs = different hash). Test-only; production code must not
// reference this hook.
func HashParamValueForTest(p *Provider, value string) string {
	return p.hashParamValue(value)
}

// ResetRackUIDCacheForTest clears the rackUIDByNamespace sync.Map entry for
// the given namespace. Allows tests to simulate a fresh startup or different
// UID for the same namespace name without process restart.
func ResetRackUIDCacheForTest(namespace string) {
	rackUIDByNamespace.Delete(namespace)
}

// ProcessBuildNamespaceForTest exposes processBuildNamespace so external tests
// can assert the build-pod namespace routing under Pod Security Admission.
func (p *Provider) ProcessBuildNamespaceForTest(app string) string {
	return p.processBuildNamespace(app)
}

// EnsureBuildNamespaceForTest exposes ensureBuildNamespace so external tests can
// assert the dedicated build namespace is created unlabeled by PSA and without an
// app label (which would double-count the budget accumulator).
func (p *Provider) EnsureBuildNamespaceForTest(app string) error {
	return p.ensureBuildNamespace(app)
}

// BuildLogsNamespaceForTest exposes buildLogsNamespace so external tests can
// assert log streaming follows the build pod's actual namespace.
func (p *Provider) BuildLogsNamespaceForTest(app, process string) string {
	return p.buildLogsNamespace(app, process)
}
