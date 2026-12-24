package k8s

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

type labTarget struct {
	Addr   string
	Host   string
	Scheme string
	Path   string
	Expect int
}

func (tg *labTarget) accepts(status int) bool {
	want := tg.Expect
	if want == 0 {
		want = http.StatusOK
	}

	return status == want
}

type labRequest struct {
	Start    time.Duration
	Latency  time.Duration
	Wall     time.Time
	Target   int
	Class    string
	Status   int
	Router   string
	Local    string
	Cert     string
	ALPN     string
	Location string
	Err      string
}

type labLoadResult struct {
	T0       time.Time
	Targets  []labTarget
	Requests []labRequest
}

var (
	labNginxRequestID = regexp.MustCompile(`^[0-9a-f]{32}$`)
	labEnvoyRequestID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func requestRouter(body []byte) string {
	var echo struct {
		Headers map[string][]string `json:"headers"`
	}

	if err := json.Unmarshal(body, &echo); err != nil {
		return ""
	}

	ids := echo.Headers["X-Request-Id"]
	if len(ids) == 0 {
		return ""
	}

	switch id := strings.ToLower(ids[0]); {
	case labNginxRequestID.MatchString(id):
		return routerTypeNginx
	case labEnvoyRequestID.MatchString(id):
		return routerTypeEnvoy
	}

	return ""
}

func labClassify(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return "reset"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "eof"
	case errors.Is(err, context.DeadlineExceeded), os.IsTimeout(err):
		return "timeout"
	}

	s := err.Error()

	switch {
	case strings.Contains(s, "connection refused"):
		return "refused"
	case strings.Contains(s, "connection reset"), strings.Contains(s, "broken pipe"):
		return "reset"
	case strings.Contains(s, "EOF"):
		return "eof"
	case strings.Contains(s, "timeout"), strings.Contains(s, "deadline"):
		return "timeout"
	case strings.Contains(s, "tls:"), strings.Contains(s, "remote error"):
		return "tls"
	}

	return "other"
}

func (r labLoadResult) failed(q *labRequest) bool {
	tg := r.target(q.Target)
	return q.Class != "ok" || !tg.accepts(q.Status)
}

func (r labLoadResult) Failed() []labRequest {
	out := []labRequest{}

	for i := range r.Requests {
		if r.failed(&r.Requests[i]) {
			out = append(out, r.Requests[i])
		}
	}

	return out
}

func (r labLoadResult) expect(target int) int {
	if target < 0 || target >= len(r.Targets) || r.Targets[target].Expect == 0 {
		return http.StatusOK
	}

	return r.Targets[target].Expect
}

func (r labLoadResult) target(i int) labTarget {
	if i < 0 || i >= len(r.Targets) {
		return labTarget{}
	}

	return r.Targets[i]
}

func (r labLoadResult) RouterShare(from time.Duration) map[string]float64 {
	counts := map[string]int{}
	total := 0

	for i := range r.Requests {
		q := &r.Requests[i]
		if q.Start < from || q.Router == "" {
			continue
		}
		counts[q.Router]++
		total++
	}

	out := map[string]float64{}
	for k, v := range counts {
		out[k] = float64(v) / float64(total)
	}

	return out
}

func (r labLoadResult) LongestGap() time.Duration {
	reqs := append([]labRequest(nil), r.Requests...)
	sort.SliceStable(reqs, func(i, j int) bool { return reqs[i].Start < reqs[j].Start })

	var longest, lastOK time.Duration
	pending := false

	for i := range reqs {
		q := &reqs[i]
		if r.failed(q) {
			pending = true
			continue
		}
		if pending {
			longest = max(longest, q.Start-lastOK)
		}
		pending = false
		lastOK = q.Start
	}

	if pending {
		longest = max(longest, reqs[len(reqs)-1].Start-lastOK)
	}

	return longest
}

func (r labLoadResult) Summary() string {
	classes := map[string]int{}
	routers := map[string]int{}
	schemes := map[string]int{}

	for i := range r.Requests {
		q := &r.Requests[i]
		classes[q.Class]++
		router := q.Router
		if router == "" {
			router = "none"
		}
		routers[router]++
		schemes[r.target(q.Target).Scheme]++
	}

	failed := r.Failed()

	var sb strings.Builder

	fmt.Fprintf(&sb, "requests=%d failed=%d longest_gap=%s", len(r.Requests), len(failed), r.LongestGap().Round(time.Millisecond))
	fmt.Fprintf(&sb, " schemes=%s classes=%s routers=%s", labCounts(schemes), labCounts(classes), labCounts(routers))

	for i := range failed {
		if i == 10 {
			fmt.Fprintf(&sb, "\n  ... %d more", len(failed)-10)
			break
		}
		q := &failed[i]
		tg := r.target(q.Target)
		fmt.Fprintf(&sb, "\n  at=%s %s://%s%s via %s class=%s status=%d expect=%d err=%q", q.Start.Round(time.Millisecond), tg.Scheme, tg.Host, tg.Path, tg.Addr, q.Class, q.Status, r.expect(q.Target), q.Err)
	}

	return sb.String()
}

func labCounts(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s:%d", k, m[k]))
	}

	return "[" + strings.Join(parts, " ") + "]"
}

type labDialKey struct{}

func labDialer(timeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: timeout}

	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if target, ok := ctx.Value(labDialKey{}).(string); ok && target != "" {
			addr = target
		}
		return d.DialContext(ctx, network, addr)
	}
}

func labTransport() *http.Transport {
	return &http.Transport{
		DialContext:         labDialer(5 * time.Second),
		DisableKeepAlives:   true,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // lab certificates are self-signed
		TLSHandshakeTimeout: 5 * time.Second,
		MaxIdleConnsPerHost: -1,
	}
}

func labDo(tr *http.Transport, tg *labTarget, t0 time.Time) labRequest {
	path := tg.Path
	if path == "" {
		path = "/"
	}

	local := ""
	trace := &httptrace.ClientTrace{GotConn: func(ci httptrace.GotConnInfo) { local = ci.Conn.LocalAddr().String() }}

	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), labDialKey{}, tg.Addr), 5*time.Second)
	defer cancel()

	ctx = httptrace.WithClientTrace(ctx, trace)

	q := labRequest{Wall: time.Now()}
	q.Start = q.Wall.Sub(t0)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tg.Scheme+"://"+tg.Host+path, nil) //nolint:gosec // the lab chooses its own targets
	if err == nil {
		var res *http.Response
		res, err = tr.RoundTrip(req)
		if err == nil {
			var body []byte
			body, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
			res.Body.Close()
			q.Status = res.StatusCode
			q.Router = requestRouter(body)
			q.Location = res.Header.Get("Location")
			if res.TLS != nil {
				q.ALPN = res.TLS.NegotiatedProtocol
				if len(res.TLS.PeerCertificates) > 0 {
					q.Cert = res.TLS.PeerCertificates[0].SerialNumber.Text(16)
				}
			}
		}
	}

	q.Latency = time.Since(q.Wall)
	q.Local = local
	q.Class = labClassify(err)

	switch {
	case err != nil:
		q.Err = err.Error()
	case !tg.accepts(q.Status):
		q.Class = "status"
	case q.Status == http.StatusPermanentRedirect && !strings.HasPrefix(q.Location, "https://"+tg.Host):
		q.Class = "status"
		q.Err = "location " + q.Location
	}

	return q
}

func startLabLoad(t *testing.T, targets []labTarget, rps int) (t0 time.Time, stop func() labLoadResult) {
	t.Helper()

	require.NotEmpty(t, targets)
	require.Positive(t, rps)

	bySchemes := map[string][]int{}
	for i, tg := range targets {
		bySchemes[tg.Scheme] = append(bySchemes[tg.Scheme], i)
	}

	tr := labTransport()
	quit := make(chan struct{})
	results := make(chan labRequest, 4096)
	collected := make(chan []labRequest)

	go func() {
		all := []labRequest{}
		for q := range results {
			all = append(all, q)
		}
		collected <- all
	}()

	var schedulers, inflight sync.WaitGroup

	t0 = time.Now()
	interval := time.Second / time.Duration(rps)

	for _, indexes := range bySchemes {
		schedulers.Add(1)

		go func(indexes []int) {
			defer schedulers.Done()

			for i := 0; ; i++ {
				next := t0.Add(time.Duration(i) * interval)
				if d := time.Until(next); d > 0 {
					timer := time.NewTimer(d)
					select {
					case <-quit:
						timer.Stop()
						return
					case <-timer.C:
					}
				}

				select {
				case <-quit:
					return
				default:
				}

				idx := indexes[i%len(indexes)]
				inflight.Add(1)

				go func(idx int) {
					defer inflight.Done()
					q := labDo(tr, &targets[idx], t0)
					q.Target = idx
					results <- q
				}(idx)
			}
		}(indexes)
	}

	var once sync.Once
	var res labLoadResult

	stop = func() labLoadResult {
		once.Do(func() {
			close(quit)
			schedulers.Wait()
			inflight.Wait()
			close(results)

			reqs := <-collected
			sort.SliceStable(reqs, func(i, j int) bool { return reqs[i].Start < reqs[j].Start })

			res = labLoadResult{T0: t0, Targets: append([]labTarget(nil), targets...), Requests: reqs}
		})

		return res
	}

	t.Cleanup(func() { stop() })

	return t0, stop
}

func writeLabCSV(t *testing.T, name string, r labLoadResult) {
	t.Helper()

	dir := os.Getenv("ROUTER_GATEWAY_LAB_OUT")
	if dir == "" {
		return
	}

	require.NoError(t, os.MkdirAll(dir, 0o750)) //nolint:gosec // the output directory is chosen by whoever runs the lab

	var buf bytes.Buffer

	buf.WriteString("rel_ms,start_ms,lat_ms,scheme,node,host,local,class,status,via,peer,cert,alpn,err\n")

	for i := range r.Requests {
		q := &r.Requests[i]
		tg := r.target(q.Target)
		node, _, _ := net.SplitHostPort(tg.Addr)
		e := strings.ReplaceAll(strings.ReplaceAll(q.Err, ",", ";"), "\n", " ")
		fmt.Fprintf(&buf, "%d,%d,%d,%s,%s,%s,%s,%s,%d,%s,,%s,%s,%s\n", q.Start.Milliseconds(), q.Wall.UnixMilli(), q.Latency.Milliseconds(),
			tg.Scheme, node, tg.Host+tg.Path, q.Local, q.Class, q.Status, q.Router, q.Cert, q.ALPN, e)
	}

	require.NoError(t, os.WriteFile(filepath.Join(dir, name+".csv"), buf.Bytes(), 0o600)) //nolint:gosec // the output directory is chosen by whoever runs the lab
}

type labStream struct {
	Requests int
	Errors   int
	Conns    int
	Routers  map[string]int
	Protos   map[string]int
	Samples  []string
}

type labWebsocket struct {
	Conns   int
	Sent    int
	Echoes  int
	Errors  int
	Samples []string
}

type labDownload struct {
	Status int
	Lines  int
	Done   bool
	Err    string
}

type labHeldResult struct {
	H1       labStream
	H2       labStream
	WS       labWebsocket
	Download labDownload
}

func (r labHeldResult) String() string {
	return fmt.Sprintf("h1 requests=%d errors=%d conns=%d routers=%s; h2 requests=%d errors=%d conns=%d routers=%s protos=%s; ws conns=%d sent=%d echoes=%d errors=%d; download status=%d lines=%d done=%t err=%q; samples h1=%q h2=%q ws=%q",
		r.H1.Requests, r.H1.Errors, r.H1.Conns, labCounts(r.H1.Routers), r.H2.Requests, r.H2.Errors, r.H2.Conns, labCounts(r.H2.Routers), labCounts(r.H2.Protos),
		r.WS.Conns, r.WS.Sent, r.WS.Echoes, r.WS.Errors, r.Download.Status, r.Download.Lines, r.Download.Done, r.Download.Err,
		r.H1.Samples, r.H2.Samples, r.WS.Samples)
}

type labHeld struct {
	mu     sync.Mutex
	res    labHeldResult
	locals map[string]map[string]bool
	quit   chan struct{}
}

func (h *labHeld) sample(list *[]string, s string) {
	if len(*list) < 5 {
		*list = append(*list, s)
	}
}

func (h *labHeld) snapshot() labHeldResult {
	h.mu.Lock()
	defer h.mu.Unlock()

	r := h.res

	copyMap := func(m map[string]int) map[string]int {
		out := map[string]int{}
		for k, v := range m {
			out[k] = v
		}
		return out
	}

	r.H1.Routers, r.H1.Protos = copyMap(h.res.H1.Routers), copyMap(h.res.H1.Protos)
	r.H2.Routers, r.H2.Protos = copyMap(h.res.H2.Routers), copyMap(h.res.H2.Protos)
	r.H1.Samples = append([]string(nil), h.res.H1.Samples...)
	r.H2.Samples = append([]string(nil), h.res.H2.Samples...)
	r.WS.Samples = append([]string(nil), h.res.WS.Samples...)
	r.H1.Conns = len(h.locals["h1"])
	r.H2.Conns = len(h.locals["h2"])

	return r
}

func (h *labHeld) stream(kind string) *labStream {
	if kind == "h2" {
		return &h.res.H2
	}

	return &h.res.H1
}

func (h *labHeld) httpLoop(kind, host string, tr *http.Transport) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	for {
		h.httpOnce(kind, host, tr)

		select {
		case <-h.quit:
			tr.CloseIdleConnections()
			return
		case <-tick.C:
		}
	}
}

func (h *labHeld) httpOnce(kind, host string, tr *http.Transport) {
	local := ""
	trace := &httptrace.ClientTrace{GotConn: func(ci httptrace.GotConnInfo) { local = ci.Conn.LocalAddr().String() }}

	ctx, cancel := context.WithTimeout(httptrace.WithClientTrace(context.Background(), trace), 5*time.Second)
	defer cancel()

	status, proto, router := 0, "", ""

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil) //nolint:gosec // the lab chooses the host it holds connections to
	if err == nil {
		var res *http.Response
		res, err = tr.RoundTrip(req)
		if err == nil {
			var body []byte
			body, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
			res.Body.Close()
			status, proto, router = res.StatusCode, res.Proto, requestRouter(body)
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	s := h.stream(kind)
	s.Requests++

	if local != "" {
		h.locals[kind][local] = true
	}

	switch {
	case err != nil:
		s.Errors++
		h.sample(&s.Samples, err.Error())
		return
	case status != http.StatusOK:
		s.Errors++
		h.sample(&s.Samples, fmt.Sprintf("status %d", status))
	}

	s.Protos[proto]++
	if router == "" {
		router = "none"
	}
	s.Routers[router]++
}

func (h *labHeld) websocketLoop(dial func(ctx context.Context, network, addr string) (net.Conn, error), host string) {
	d := websocket.Dialer{
		NetDialContext:   dial,
		TLSClientConfig:  &tls.Config{InsecureSkipVerify: true, ServerName: host}, //nolint:gosec // lab certificates are self-signed
		HandshakeTimeout: 5 * time.Second,
	}

	fail := func(msg string) bool {
		h.mu.Lock()
		h.res.WS.Errors++
		h.sample(&h.res.WS.Samples, msg)
		h.mu.Unlock()

		select {
		case <-h.quit:
			return false
		case <-time.After(time.Second):
			return true
		}
	}

	for i := 0; ; {
		select {
		case <-h.quit:
			return
		default:
		}

		c, res, err := d.Dial("wss://"+host+"/ws", nil)
		if res != nil && res.Body != nil {
			res.Body.Close()
		}
		if err != nil {
			if !fail("dial: " + err.Error()) {
				return
			}
			continue
		}

		h.mu.Lock()
		h.res.WS.Conns++
		h.mu.Unlock()

		open := true
		for open {
			payload := fmt.Sprintf("m%d", i)
			i++

			_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := c.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
				c.Close()
				if !fail("write: " + err.Error()) {
					return
				}
				break
			}

			h.mu.Lock()
			h.res.WS.Sent++
			h.mu.Unlock()

			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, msg, err := c.ReadMessage()
			if err != nil {
				c.Close()
				if !fail("read: " + err.Error()) {
					return
				}
				break
			}

			h.mu.Lock()
			if strings.HasSuffix(string(msg), payload) {
				h.res.WS.Echoes++
			} else {
				h.res.WS.Errors++
				h.sample(&h.res.WS.Samples, "unexpected echo: "+string(msg))
			}
			h.mu.Unlock()

			select {
			case <-h.quit:
				_ = c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
				c.Close()
				return
			case <-time.After(time.Second):
			}
		}
	}
}

func (h *labHeld) downloadOnce(tr *http.Transport, host string, download time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), download+15*time.Second)
	defer cancel()

	secs := max(int(download.Round(time.Second)/time.Second), 1)

	record := func(f func(d *labDownload)) {
		h.mu.Lock()
		f(&h.res.Download)
		h.mu.Unlock()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://%s/slow?secs=%d&interval=1", host, secs), nil) //nolint:gosec // the lab chooses the host it holds connections to
	if err != nil {
		record(func(d *labDownload) { d.Err = err.Error() })
		return
	}

	res, err := tr.RoundTrip(req)
	if err != nil {
		record(func(d *labDownload) { d.Err = err.Error() })
		return
	}
	defer res.Body.Close()

	record(func(d *labDownload) { d.Status = res.StatusCode })

	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		record(func(d *labDownload) {
			d.Lines++
			if strings.HasSuffix(line, " done") {
				d.Done = true
			}
		})
	}

	if err := sc.Err(); err != nil {
		record(func(d *labDownload) { d.Err = err.Error() })
	}
}

func startLabHeld(t *testing.T, addr, host string, download time.Duration) (snapshot, stop func() labHeldResult) {
	t.Helper()

	h := &labHeld{
		quit:   make(chan struct{}),
		locals: map[string]map[string]bool{"h1": {}, "h2": {}},
		res: labHeldResult{
			H1: labStream{Routers: map[string]int{}, Protos: map[string]int{}},
			H2: labStream{Routers: map[string]int{}, Protos: map[string]int{}},
		},
	}

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, addr)
	}

	h1 := &http.Transport{
		DialContext:     dial,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: host, NextProtos: []string{"http/1.1"}}, //nolint:gosec // lab certificates are self-signed
		TLSNextProto:    map[string]func(string, *tls.Conn) http.RoundTripper{},
		MaxConnsPerHost: 1,
		IdleConnTimeout: time.Hour,
	}

	h2 := &http.Transport{
		DialContext:       dial,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true, ServerName: host, NextProtos: []string{"h2"}}, //nolint:gosec // lab certificates are self-signed
		ForceAttemptHTTP2: true,
		MaxConnsPerHost:   1,
		IdleConnTimeout:   time.Hour,
	}

	slow := &http.Transport{
		DialContext:     dial,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: host, NextProtos: []string{"http/1.1"}}, //nolint:gosec // lab certificates are self-signed
		TLSNextProto:    map[string]func(string, *tls.Conn) http.RoundTripper{},
	}

	var streams sync.WaitGroup
	downloaded := make(chan struct{})

	streams.Add(3)
	go func() { defer streams.Done(); h.httpLoop("h1", host, h1) }()
	go func() { defer streams.Done(); h.httpLoop("h2", host, h2) }()
	go func() { defer streams.Done(); h.websocketLoop(dial, host) }()
	go func() { defer close(downloaded); h.downloadOnce(slow, host, download) }()

	var once sync.Once
	var res labHeldResult

	stop = func() labHeldResult {
		once.Do(func() {
			close(h.quit)
			streams.Wait()
			<-downloaded
			slow.CloseIdleConnections()
			res = h.snapshot()
		})

		return res
	}

	t.Cleanup(func() { stop() })

	return h.snapshot, stop
}

func (r labLoadResult) TargetSummary(scheme, host string) string {
	statuses := map[string]int{}
	requests, failed := 0, 0

	for i := range r.Requests {
		q := &r.Requests[i]
		if tg := r.target(q.Target); tg.Scheme != scheme || tg.Host != host {
			continue
		}
		requests++
		statuses[strconv.Itoa(q.Status)]++
		if r.failed(q) {
			failed++
		}
	}

	return fmt.Sprintf("%s://%s requests=%d failed=%d statuses=%s", scheme, host, requests, failed, labCounts(statuses))
}

func rawHTTP1(t *testing.T, addr, head string) (status int, body string) {
	t.Helper()

	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err)
	defer c.Close()

	return rawHTTP1Conn(t, c, head)
}

func rawHTTP1TLS(t *testing.T, addr, host, head string) (status int, body string) {
	t.Helper()

	d := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 5 * time.Second},
		Config:    &tls.Config{InsecureSkipVerify: true, ServerName: host, NextProtos: []string{"http/1.1"}}, //nolint:gosec // lab certificates are self-signed
	}

	c, err := d.Dial("tcp", addr)
	require.NoError(t, err)
	defer c.Close()

	return rawHTTP1Conn(t, c, head)
}

func rawHTTP1Conn(t *testing.T, c net.Conn, head string) (status int, body string) {
	t.Helper()

	require.NoError(t, c.SetDeadline(time.Now().Add(15*time.Second)))

	_, err := io.WriteString(c, head)
	require.NoError(t, err)

	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	require.NoError(t, err)
	defer res.Body.Close()

	data, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	return res.StatusCode, string(data)
}

type labHostRoundTripper struct {
	rt   http.RoundTripper
	host string
}

func (h labHostRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	c := req.Clone(req.Context())
	c.Host = h.host

	return h.rt.RoundTrip(c)
}

func labExec(ctx context.Context, addr, apiHost, namespace, pod, container string, command ...string) (string, error) {
	cfg := &rest.Config{
		Host:            "https://" + addr + "/kubernetes",
		TLSClientConfig: rest.TLSClientConfig{Insecure: true, ServerName: apiHost},
		WrapTransport: func(rt http.RoundTripper) http.RoundTripper {
			return labHostRoundTripper{rt: rt, host: apiHost}
		},
	}

	q := url.Values{}
	q.Set("container", container)
	q.Set("stdout", "true")
	q.Set("stderr", "true")
	for _, c := range command {
		q.Add("command", c)
	}

	u := &url.URL{
		Scheme:   "https",
		Host:     addr,
		Path:     fmt.Sprintf("/kubernetes/api/v1/namespaces/%s/pods/%s/exec", namespace, pod),
		RawQuery: q.Encode(),
	}

	exec, err := remotecommand.NewSPDYExecutor(cfg, http.MethodPost, u)
	if err != nil {
		return "", err
	}

	var stdout, stderr bytes.Buffer

	err = exec.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: &stdout, Stderr: &stderr})

	return stdout.String() + stderr.String(), err
}

type labBurstResult struct {
	Requests int
	Conns    int
	Spread   time.Duration
	Longest  time.Duration
	Statuses map[string]int
	Classes  map[string]int
	Routers  map[string]int
	Samples  []string
}

func (b labBurstResult) String() string {
	return fmt.Sprintf("requests=%d conns=%d started_within=%s longest=%s statuses=%s classes=%s routers=%s samples=%q",
		b.Requests, b.Conns, b.Spread.Round(time.Millisecond), b.Longest.Round(time.Millisecond), labCounts(b.Statuses), labCounts(b.Classes), labCounts(b.Routers), b.Samples)
}

func labBurst(tg labTarget, n int, within, timeout time.Duration) labBurstResult {
	tr := &http.Transport{
		DialContext:         labDialer(timeout),
		DisableKeepAlives:   true,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // lab certificates are self-signed
		TLSHandshakeTimeout: timeout,
	}
	defer tr.CloseIdleConnections()

	var mu sync.Mutex
	var wg sync.WaitGroup
	var first, last time.Time

	res := labBurstResult{Statuses: map[string]int{}, Classes: map[string]int{}, Routers: map[string]int{}}
	locals := map[string]bool{}
	t0 := time.Now()

	for i := range n {
		wg.Add(1)

		go func(at time.Time) {
			defer wg.Done()

			time.Sleep(time.Until(at))

			local := ""
			trace := &httptrace.ClientTrace{GotConn: func(ci httptrace.GotConnInfo) { local = ci.Conn.LocalAddr().String() }}

			ctx, cancel := context.WithTimeout(httptrace.WithClientTrace(context.WithValue(context.Background(), labDialKey{}, tg.Addr), trace), timeout)
			defer cancel()

			start := time.Now()
			status, router := 0, ""

			req, err := http.NewRequestWithContext(ctx, http.MethodGet, tg.Scheme+"://"+tg.Host+tg.Path, nil) //nolint:gosec // the lab chooses its own targets
			if err == nil {
				var r *http.Response
				r, err = tr.RoundTrip(req)
				if err == nil {
					var body []byte
					body, err = io.ReadAll(io.LimitReader(r.Body, 1<<20))
					r.Body.Close()
					status, router = r.StatusCode, requestRouter(body)
				}
			}

			took := time.Since(start)

			mu.Lock()
			defer mu.Unlock()

			res.Requests++
			res.Classes[labClassify(err)]++
			res.Statuses[strconv.Itoa(status)]++
			if router == "" {
				router = "none"
			}
			res.Routers[router]++
			if local != "" {
				locals[local] = true
			}
			if first.IsZero() || start.Before(first) {
				first = start
			}
			if start.After(last) {
				last = start
			}
			res.Longest = max(res.Longest, took)
			if err != nil && len(res.Samples) < 5 {
				res.Samples = append(res.Samples, err.Error())
			}
		}(t0.Add(time.Duration(i) * within / time.Duration(n)))
	}

	wg.Wait()

	res.Conns = len(locals)
	res.Spread = last.Sub(first)

	return res
}

type labGRPCResult struct {
	Status     int
	Proto      string
	Body       []byte
	GRPCStatus string
	Pod        string
	Err        string
}

func (g labGRPCResult) String() string {
	return fmt.Sprintf("status=%d proto=%s body=%q grpc-status=%q pod=%q err=%q", g.Status, g.Proto, g.Body, g.GRPCStatus, g.Pod, g.Err)
}

func (g *labGRPCResult) serving() bool {
	return g.Err == "" && g.Status == 200 && g.Proto == "HTTP/2.0" && bytes.Equal(g.Body, []byte{0, 0, 0, 0, 2, 8, 1}) && g.GRPCStatus == "0"
}

func labGRPCHealth(addr, host string) labGRPCResult {
	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true, ServerName: host}, //nolint:gosec // lab certificates are self-signed
		ForceAttemptHTTP2: true,
	}

	return labGRPCCall(tr, addr, "https://"+host)
}

func labGRPCCleartext(addr, host string) labGRPCResult {
	protocols := &http.Protocols{}
	protocols.SetUnencryptedHTTP2(true)

	return labGRPCCall(&http.Transport{Protocols: protocols}, addr, "http://"+host)
}

func labGRPCCall(tr *http.Transport, addr, base string) labGRPCResult {
	dialer := &net.Dialer{Timeout: 5 * time.Second}

	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, addr)
	}
	defer tr.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out := labGRPCResult{}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/grpc.health.v1.Health/Check", bytes.NewReader([]byte{0, 0, 0, 0, 0}))
	if err != nil {
		out.Err = err.Error()
		return out
	}

	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("Te", "trailers")

	res, err := tr.RoundTrip(req)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	defer res.Body.Close()

	out.Status, out.Proto, out.Pod = res.StatusCode, res.Proto, res.Header.Get("X-Pod")

	out.Body, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		out.Err = err.Error()
	}

	out.GRPCStatus = res.Trailer.Get("Grpc-Status")

	return out
}

type labTLSResult struct {
	Leaf   *x509.Certificate
	Status int
	Body   string
	Err    string
}

func (q labTLSResult) String() string {
	cert := "none"
	if q.Leaf != nil {
		cert = fmt.Sprintf("CN=%s serial=%s", q.Leaf.Subject.CommonName, q.Leaf.SerialNumber.Text(16))
	}

	return fmt.Sprintf("status=%d certificate %s router=%s err=%q", q.Status, cert, requestRouter([]byte(q.Body)), q.Err)
}

func (q labTLSResult) presents(certPEM []byte) bool {
	b, _ := pem.Decode(certPEM)
	return q.Leaf != nil && b != nil && bytes.Equal(q.Leaf.Raw, b.Bytes)
}

func labTLSGet(addr, sni, host, path string) labTLSResult {
	return labTLSGetConfig(addr, &tls.Config{InsecureSkipVerify: true, ServerName: sni, NextProtos: []string{"http/1.1"}}, host, path) //nolint:gosec // lab certificates are self-signed
}

func labTLSGetConfig(addr string, cfg *tls.Config, host, path string) labTLSResult {
	out := labTLSResult{}

	c, err := net.DialTimeout("tcp", addr, 5*time.Second) //nolint:gosec // the lab chooses its own targets
	if err != nil {
		out.Err = err.Error()
		return out
	}
	defer c.Close()

	if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		out.Err = err.Error()
		return out
	}

	tc := tls.Client(c, cfg)
	if err := tc.Handshake(); err != nil {
		out.Err = err.Error()
		return out
	}

	if certs := tc.ConnectionState().PeerCertificates; len(certs) > 0 {
		out.Leaf = certs[0]
	}

	if _, err := fmt.Fprintf(tc, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", path, host); err != nil {
		out.Err = err.Error()
		return out
	}

	res, err := http.ReadResponse(bufio.NewReader(tc), nil)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	defer res.Body.Close()

	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		out.Err = err.Error()
	}

	out.Status, out.Body = res.StatusCode, string(data)

	return out
}

func labHandshake(addr, sni string, protos []string) (leaf *x509.Certificate, proto string, err error) {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, "", err
	}
	defer c.Close()

	if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return nil, "", err
	}

	tc := tls.Client(c, &tls.Config{InsecureSkipVerify: true, ServerName: sni, NextProtos: protos}) //nolint:gosec // lab certificates are self-signed
	if err := tc.Handshake(); err != nil {
		return nil, "", err
	}

	state := tc.ConnectionState()
	if len(state.PeerCertificates) > 0 {
		leaf = state.PeerCertificates[0]
	}

	return leaf, state.NegotiatedProtocol, nil
}

func labLeaf(certPEM []byte) *x509.Certificate {
	b, _ := pem.Decode(certPEM)
	if b == nil {
		return nil
	}

	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		return nil
	}

	return c
}

func labLeafString(c *x509.Certificate) string {
	if c == nil {
		return "none"
	}

	return fmt.Sprintf("CN=%s serial=%s", c.Subject.CommonName, c.SerialNumber.Text(16))
}

func labLogLine(logs, id string) map[string]json.RawMessage {
	for _, line := range strings.Split(logs, "\n") {
		if !strings.Contains(line, id) {
			continue
		}

		i := strings.Index(line, "{")
		if i < 0 {
			continue
		}

		m := map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(line[i:]), &m); err == nil {
			return m
		}
	}

	return nil
}

func labLiveRequests(logs, host, remote string, since time.Time) []string {
	out := []string{}

	for _, line := range strings.Split(logs, "\n") {
		if !strings.Contains(line, host) || !strings.Contains(line, remote) {
			continue
		}

		m := map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			continue
		}

		at, err := time.Parse(time.RFC3339, labLogField(m, "time"))
		if err != nil || at.Before(since.Truncate(time.Second)) {
			continue
		}

		if labLogField(m, "vhost") == host && labLogField(m, "path") == "/check" && labLogField(m, "remote_addr") == remote {
			out = append(out, labLogField(m, "status"))
		}
	}

	return out
}

func labLogField(m map[string]json.RawMessage, key string) string {
	var s string
	if err := json.Unmarshal(m[key], &s); err != nil {
		return string(m[key])
	}

	return s
}

func labProxyRequest(addr, host, scheme, path string, src *net.TCPAddr) (status int, header http.Header, body string, err error) {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return 0, nil, "", err
	}
	defer c.Close()

	if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return 0, nil, "", err
	}

	if src != nil {
		dst, ok := c.RemoteAddr().(*net.TCPAddr)
		if !ok {
			return 0, nil, "", fmt.Errorf("remote address %s is not tcp", c.RemoteAddr())
		}
		if _, err := c.Write(proxyV2Header(src, dst)); err != nil {
			return 0, nil, "", err
		}
	}

	conn := c

	if scheme == "https" {
		tc := tls.Client(c, &tls.Config{InsecureSkipVerify: true, ServerName: host, NextProtos: []string{"http/1.1"}}) //nolint:gosec // lab certificates are self-signed
		if err := tc.Handshake(); err != nil {
			return 0, nil, "", err
		}
		conn = tc
	}

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, scheme+"://"+host+path, nil) //nolint:gosec // the lab chooses its own targets
	if err != nil {
		return 0, nil, "", err
	}
	req.Close = true

	if err := req.Write(conn); err != nil {
		return 0, nil, "", err
	}

	res, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return 0, nil, "", err
	}
	defer res.Body.Close()

	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))

	return res.StatusCode, res.Header, string(data), err
}

type labKeepalive struct {
	Requests int
	Statuses map[int]int
	Routers  map[string]int
	Conns    []int
	Ends     []string
	Err      string
}

func (k labKeepalive) String() string {
	statuses := map[string]int{}
	for s, n := range k.Statuses {
		statuses[strconv.Itoa(s)] = n
	}

	return fmt.Sprintf("requests=%d statuses=%s routers=%s requests_per_connection=%v ends=%q err=%q", k.Requests, labCounts(statuses), labCounts(k.Routers), k.Conns, k.Ends, k.Err)
}

func (k *labKeepalive) record(status int, router string) {
	k.Requests++
	k.Statuses[status]++
	if router == "" {
		router = "none"
	}
	k.Routers[router]++
}

func labKeepaliveH1(addr, host string, n int) labKeepalive {
	out := labKeepalive{Statuses: map[int]int{}, Routers: map[string]int{}}

	var c net.Conn
	var br *bufio.Reader
	served := 0

	end := func(how string) {
		if c != nil {
			c.Close()
			c = nil
		}
		out.Conns = append(out.Conns, served)
		out.Ends = append(out.Ends, how)
		served = 0
	}

	for i := 0; i < n; i++ {
		if c == nil {
			d := &tls.Dialer{
				NetDialer: &net.Dialer{Timeout: 5 * time.Second},
				Config:    &tls.Config{InsecureSkipVerify: true, ServerName: host, NextProtos: []string{"http/1.1"}}, //nolint:gosec // lab certificates are self-signed
			}
			conn, err := d.Dial("tcp", addr)
			if err != nil {
				out.Err = fmt.Sprintf("request %d: %v", i+1, err)
				return out
			}
			c, br = conn, bufio.NewReader(conn)
		}

		if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
			out.Err = err.Error()
			return out
		}

		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://"+host+"/", nil)
		if err != nil {
			out.Err = err.Error()
			return out
		}

		var res *http.Response
		if err = req.Write(c); err == nil {
			res, err = http.ReadResponse(br, req)
		}
		if err != nil {
			if served == 0 {
				out.Err = fmt.Sprintf("request %d on a new connection: %v", i+1, err)
				return out
			}
			end("closed without Connection: close: " + labClassify(err))
			i--
			continue
		}

		body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		if err != nil {
			out.Err = fmt.Sprintf("request %d body: %v", i+1, err)
			return out
		}

		served++
		out.record(res.StatusCode, requestRouter(body))

		if res.Close {
			end("Connection: close")
		}
	}

	if c != nil {
		end("open")
	}

	return out
}

func labKeepaliveH2(addr, host string, n int) labKeepalive {
	out := labKeepalive{Statuses: map[int]int{}, Routers: map[string]int{}}

	dialer := &net.Dialer{Timeout: 5 * time.Second}

	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true, ServerName: host, NextProtos: []string{"h2"}}, //nolint:gosec // lab certificates are self-signed
		ForceAttemptHTTP2: true,
	}
	defer tr.CloseIdleConnections()

	current := ""
	served := 0

	for i := 0; i < n; i++ {
		local := ""
		trace := &httptrace.ClientTrace{GotConn: func(ci httptrace.GotConnInfo) { local = ci.Conn.LocalAddr().String() }}

		ctx, cancel := context.WithTimeout(httptrace.WithClientTrace(context.Background(), trace), 10*time.Second)

		status, router := 0, ""

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil) //nolint:gosec // the lab chooses its own targets
		if err == nil {
			var res *http.Response
			res, err = tr.RoundTrip(req)
			if err == nil {
				var body []byte
				body, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
				res.Body.Close()
				if res.ProtoMajor != 2 && err == nil {
					err = fmt.Errorf("protocol %s", res.Proto)
				}
				status, router = res.StatusCode, requestRouter(body)
			}
		}

		cancel()

		if err != nil {
			out.Err = fmt.Sprintf("request %d: %v", i+1, err)
			break
		}

		if local != current && current != "" {
			out.Conns = append(out.Conns, served)
			out.Ends = append(out.Ends, "not reused")
			served = 0
		}

		current = local
		served++
		out.record(status, router)
	}

	if current != "" {
		out.Conns = append(out.Conns, served)
		out.Ends = append(out.Ends, "open")
	}

	return out
}

func labRawExchange(addr, sni, head string) (status int, body string, err error) {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return 0, "", err
	}
	defer c.Close()

	if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return 0, "", err
	}

	conn := c

	if sni != "" {
		tc := tls.Client(c, &tls.Config{InsecureSkipVerify: true, ServerName: sni, NextProtos: []string{"http/1.1"}}) //nolint:gosec // lab certificates are self-signed
		if err := tc.Handshake(); err != nil {
			return 0, "", err
		}
		conn = tc
	}

	if _, err := io.WriteString(conn, head); err != nil {
		return 0, "", err
	}

	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()

	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))

	return res.StatusCode, string(data), err
}

func labHeadValues(head, name string) []string {
	out := []string{}

	for _, line := range strings.Split(head, "\r\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), name) {
			out = append(out, strings.TrimSpace(v))
		}
	}

	return out
}

func labHeadRouter(head string) string {
	ids := labHeadValues(head, "X-Request-ID")
	if len(ids) != 1 {
		return ""
	}

	switch id := strings.ToLower(ids[0]); {
	case labNginxRequestID.MatchString(id):
		return routerTypeNginx
	case labEnvoyRequestID.MatchString(id):
		return routerTypeEnvoy
	}

	return ""
}

func labEchoHandler(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		headers := map[string][]string{}
		for k, v := range r.Header {
			headers[k] = v
		}
		if id != "" {
			headers["X-Request-Id"] = []string{id}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"headers": headers, "proto": r.Proto})
	}
}

type labConnHost struct {
	Label string
	Host  string
	GRPC  bool
}

type labConnEvent struct {
	At     time.Duration
	Host   string
	Kind   string
	Conn   string
	New    bool
	OK     bool
	Status string
	Cert   string
	ALPN   string
	Proto  string
	Close  bool
	Err    string
}

func (e *labConnEvent) String() string {
	return fmt.Sprintf("at=%s host=%s kind=%s conn=%s new=%t ok=%t status=%s cert=%s alpn=%s proto=%s close=%t err=%q", e.At.Round(time.Millisecond), e.Host, e.Kind, e.Conn, e.New, e.OK, e.Status, e.Cert, e.ALPN, e.Proto, e.Close, e.Err)
}

func labConnHTTP1(kind string) bool {
	return kind == "h1" || kind == "h1idle"
}

func labConnFresh(kind string) bool {
	return kind == "tls" || kind == "grpcnew"
}

func labGRPCStatus(res *http.Response) string {
	if s := res.Trailer.Get("Grpc-Status"); s != "" {
		return s
	}

	return res.Header.Get("Grpc-Status")
}

func labConnTransport(addr, host string, h2 bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 3 * time.Second}

	protos := []string{"http/1.1"}
	if h2 {
		protos = []string{"h2", "http/1.1"}
	}

	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true, ServerName: host, NextProtos: protos}, //nolint:gosec // lab certificates are self-signed
		ForceAttemptHTTP2:   h2,
		MaxConnsPerHost:     1,
		IdleConnTimeout:     time.Hour,
		TLSHandshakeTimeout: 3 * time.Second,
	}

	if !h2 {
		tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	}

	return tr
}

func labConnRequest(tr *http.Transport, host string, grpc bool, router string, cert func(*x509.Certificate) string) labConnEvent {
	var mu sync.Mutex
	var info httptrace.GotConnInfo

	trace := &httptrace.ClientTrace{GotConn: func(ci httptrace.GotConnInfo) { mu.Lock(); info = ci; mu.Unlock() }}

	ctx, cancel := context.WithTimeout(httptrace.WithClientTrace(context.Background(), trace), 3*time.Second)
	defer cancel()

	method, path := http.MethodGet, "/"
	var body io.Reader
	if grpc {
		method, path, body = http.MethodPost, "/grpc.health.v1.Health/Check", bytes.NewReader([]byte{0, 0, 0, 0, 0})
	}

	e := labConnEvent{}

	req, err := http.NewRequestWithContext(ctx, method, "https://"+host+path, body) //nolint:gosec // the lab chooses its own targets
	if err == nil {
		if grpc {
			req.Header.Set("Content-Type", "application/grpc")
			req.Header.Set("Te", "trailers")
		}

		var res *http.Response
		res, err = tr.RoundTrip(req)
		if err == nil {
			var data []byte
			data, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
			res.Body.Close()

			e.Status, e.Proto, e.Close = strconv.Itoa(res.StatusCode), res.Proto, res.Close

			switch {
			case err != nil:
			case grpc:
				g := labGRPCResult{Status: res.StatusCode, Proto: res.Proto, Body: data, GRPCStatus: labGRPCStatus(res)}
				e.Status = fmt.Sprintf("%d grpc-status=%s", res.StatusCode, g.GRPCStatus)
				e.OK = g.serving()
			default:
				e.OK = res.StatusCode == http.StatusOK && requestRouter(data) == router
			}
		}
	}

	if err != nil {
		e.Err = err.Error()
		if len(e.Err) > 200 {
			e.Err = e.Err[:200]
		}
	}

	mu.Lock()
	ci := info
	mu.Unlock()

	if ci.Conn != nil {
		e.Conn = ci.Conn.LocalAddr().String()
		e.New = !ci.Reused

		if tc, ok := ci.Conn.(*tls.Conn); ok {
			st := tc.ConnectionState()
			e.ALPN = st.NegotiatedProtocol
			if e.ALPN == "" {
				e.ALPN = "none"
			}
			if len(st.PeerCertificates) > 0 {
				e.Cert = cert(st.PeerCertificates[0])
			}
		}
	}

	return e
}

type labConnLoad struct {
	t0     time.Time
	addr   string
	router string
	cert   func(*x509.Certificate) string
	quit   chan struct{}
	pokes  []chan struct{}
	wg     sync.WaitGroup
	once   sync.Once
	mu     sync.Mutex
	events []labConnEvent
}

func startLabConnLoad(t *testing.T, addr, router string, hosts []labConnHost, cert func(*x509.Certificate) string) *labConnLoad {
	t.Helper()

	l := &labConnLoad{t0: time.Now(), addr: addr, router: router, cert: cert, quit: make(chan struct{})}

	for _, h := range hosts {
		kinds := []string{"h1", "h2", "tls", "h1idle", "h2idle"}
		if h.GRPC {
			kinds = []string{"grpc", "grpcnew", "grpcidle"}
		}

		for _, kind := range kinds {
			l.wg.Add(1)

			if !strings.HasSuffix(kind, "idle") {
				go func() {
					defer l.wg.Done()
					l.loop(h, kind)
				}()
				continue
			}

			poke := make(chan struct{}, 1)
			l.pokes = append(l.pokes, poke)

			go func() {
				defer l.wg.Done()
				l.idle(h, kind, poke)
			}()
		}
	}

	t.Cleanup(func() { l.stop() })

	return l
}

func (l *labConnLoad) since() time.Duration {
	return time.Since(l.t0)
}

func (l *labConnLoad) poke() {
	for _, p := range l.pokes {
		select {
		case p <- struct{}{}:
		default:
		}
	}
}

func labPokeAt(l *labConnLoad, at ...time.Duration) {
	for _, d := range at {
		time.Sleep(time.Until(l.t0.Add(d)))
		l.poke()
	}
}

func (l *labConnLoad) record(h labConnHost, kind string, tr *http.Transport) {
	at := l.since()

	e := labConnRequest(tr, h.Host, h.GRPC, l.router, l.cert)
	e.At, e.Host, e.Kind = at, h.Label, kind

	l.mu.Lock()
	l.events = append(l.events, e)
	l.mu.Unlock()
}

func (l *labConnLoad) idle(h labConnHost, kind string, poke chan struct{}) {
	tr := labConnTransport(l.addr, h.Host, !labConnHTTP1(kind))
	defer tr.CloseIdleConnections()

	for {
		l.record(h, kind, tr)

		select {
		case <-l.quit:
			return
		case <-poke:
		}
	}
}

func (l *labConnLoad) loop(h labConnHost, kind string) {
	fresh := labConnFresh(kind)

	var tr *http.Transport
	if !fresh {
		tr = labConnTransport(l.addr, h.Host, !labConnHTTP1(kind))
		defer tr.CloseIdleConnections()
	}

	for {
		cur := tr
		if fresh {
			cur = labConnTransport(l.addr, h.Host, true)
		}

		l.record(h, kind, cur)

		if fresh {
			cur.CloseIdleConnections()
		}

		select {
		case <-l.quit:
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (l *labConnLoad) stop() []labConnEvent {
	l.once.Do(func() {
		close(l.quit)
		l.wg.Wait()
	})

	l.mu.Lock()
	defer l.mu.Unlock()

	out := append([]labConnEvent(nil), l.events...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })

	return out
}

type labConnStats struct {
	Label      string
	Sent       int
	Failed     []labConnEvent
	New        int
	Wrong      []labConnEvent
	NotH2      []labConnEvent
	ALPN       map[string]int
	Certs      map[string]int
	Conns      map[string]int
	Reconnects map[string]int
	Closes     map[string]int
	Idle       int
	IdleReused int
	First      map[string]time.Duration
	Last       map[string]time.Duration
}

func labConnAnalyze(events []labConnEvent, label string, from, to time.Duration, want ...string) labConnStats {
	s := labConnStats{Label: label, ALPN: map[string]int{}, Certs: map[string]int{}, Conns: map[string]int{}, Reconnects: map[string]int{}, Closes: map[string]int{}, First: map[string]time.Duration{}, Last: map[string]time.Duration{}}

	for i := range events {
		e := &events[i]
		if e.Host != label || e.At < from || e.At >= to {
			continue
		}

		s.Sent++

		if !e.OK {
			s.Failed = append(s.Failed, *e)
		}

		if strings.HasSuffix(e.Kind, "idle") {
			s.Idle++
			if !e.New && e.Conn != "" {
				s.IdleReused++
			}
		}

		if !labConnFresh(e.Kind) {
			if e.New {
				s.Reconnects[e.Kind]++
			}
			if e.Close {
				s.Closes[e.Kind]++
			}
		}

		if !e.New || e.Cert == "" {
			continue
		}

		s.New++
		s.Conns[e.Kind]++
		s.ALPN[e.ALPN]++
		s.Certs[e.Cert]++

		if _, ok := s.First[e.Cert]; !ok {
			s.First[e.Cert] = e.At
		}
		s.Last[e.Cert] = e.At

		if !slices.Contains(want, e.Cert) {
			s.Wrong = append(s.Wrong, *e)
		}

		if !labConnHTTP1(e.Kind) && e.ALPN != "h2" {
			s.NotH2 = append(s.NotH2, *e)
		}
	}

	return s
}

func (s *labConnStats) closed() int {
	n := 0
	for _, c := range s.Reconnects {
		n += c
	}
	for _, c := range s.Closes {
		n += c
	}

	return n
}

func (s *labConnStats) String() string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s: sent %d (idle %d, %d on a connection opened earlier), failed %d, new connections %d %s, reconnects %s, Connection: close %s, certificates %s, ALPN %s, wrong certificate %d, not h2 %d", s.Label, s.Sent, s.Idle, s.IdleReused, len(s.Failed), s.New, labCounts(s.Conns), labCounts(s.Reconnects), labCounts(s.Closes), labCounts(s.Certs), labCounts(s.ALPN), len(s.Wrong), len(s.NotH2))

	all := slices.Concat(s.Failed, s.Wrong, s.NotH2)
	for i := range all {
		if i == 10 {
			b.WriteString("; ...")
			break
		}
		fmt.Fprintf(&b, "; %s", all[i].String())
	}

	return b.String()
}

func writeLabConnCSV(t *testing.T, name string, events []labConnEvent) {
	t.Helper()

	dir := os.Getenv("ROUTER_GATEWAY_LAB_OUT")
	if dir == "" {
		return
	}

	var buf bytes.Buffer

	buf.WriteString("ms,host,kind,conn,new,ok,status,cert,alpn,proto,close,err\n")

	for i := range events {
		e := &events[i]
		fmt.Fprintf(&buf, "%d,%s,%s,%s,%t,%t,%s,%s,%s,%s,%t,%q\n", e.At.Milliseconds(), e.Host, e.Kind, e.Conn, e.New, e.OK, e.Status, e.Cert, e.ALPN, e.Proto, e.Close, e.Err)
	}

	require.NoError(t, os.WriteFile(filepath.Join(dir, name+".csv"), buf.Bytes(), 0o600)) //nolint:gosec // the output directory is chosen by whoever runs the lab
}

type labH2Result struct {
	Leaf   *x509.Certificate
	ALPN   string
	Proto  string
	Status int
	Router string
	GRPC   labGRPCResult
	Err    string
}

func (h *labH2Result) String() string {
	if h.GRPC.Status != 0 {
		return fmt.Sprintf("ALPN %q proto %s certificate %s grpc %s err %q", h.ALPN, h.Proto, labLeafString(h.Leaf), h.GRPC, h.Err)
	}

	return fmt.Sprintf("ALPN %q proto %s status %d router %s certificate %s err %q", h.ALPN, h.Proto, h.Status, h.Router, labLeafString(h.Leaf), h.Err)
}

func (h *labH2Result) ok(router string, grpc bool) bool {
	if h.Err != "" || h.ALPN != "h2" || h.Proto != "HTTP/2.0" {
		return false
	}

	if grpc {
		return h.GRPC.serving()
	}

	return h.Status == http.StatusOK && h.Router == router
}

func labH2Check(addr, host string, grpc bool) labH2Result {
	tr := labConnTransport(addr, host, true)
	defer tr.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out := labH2Result{}

	method, path := http.MethodGet, "/"
	var body io.Reader
	if grpc {
		method, path, body = http.MethodPost, "/grpc.health.v1.Health/Check", bytes.NewReader([]byte{0, 0, 0, 0, 0})
	}

	req, err := http.NewRequestWithContext(ctx, method, "https://"+host+path, body) //nolint:gosec // the lab chooses its own targets
	if err != nil {
		out.Err = err.Error()
		return out
	}

	if grpc {
		req.Header.Set("Content-Type", "application/grpc")
		req.Header.Set("Te", "trailers")
	}

	res, err := tr.RoundTrip(req)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	defer res.Body.Close()

	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		out.Err = err.Error()
	}

	out.Status, out.Proto = res.StatusCode, res.Proto

	if res.TLS != nil {
		out.ALPN = res.TLS.NegotiatedProtocol
		if len(res.TLS.PeerCertificates) > 0 {
			out.Leaf = res.TLS.PeerCertificates[0]
		}
	}

	if grpc {
		out.GRPC = labGRPCResult{Status: res.StatusCode, Proto: res.Proto, Body: data, GRPCStatus: labGRPCStatus(res), Pod: res.Header.Get("X-Pod")}
	} else {
		out.Router = requestRouter(data)
	}

	return out
}

func TestRequestRouter(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"nginx", `{"headers":{"X-Request-Id":["0f8c3d0e2a5b4c6d8e9f0a1b2c3d4e5f"]}}`, "nginx"},
		{"envoy", `{"headers":{"X-Request-Id":["8a3c9a2e-4b1d-4f6e-9c2a-7d5e1f0b3c4a"]}}`, "envoy-gateway"},
		{"no header", `{"headers":{"Accept":["*/*"]}}`, ""},
		{"not json", `<html>308 Permanent Redirect</html>`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, requestRouter([]byte(tc.body)))
		})
	}
}

func TestLabTargetAccepts(t *testing.T) {
	plain := &labTarget{}
	require.True(t, plain.accepts(200))
	require.False(t, plain.accepts(308))

	redirect := &labTarget{Expect: 308}
	require.True(t, redirect.accepts(308))
	require.False(t, redirect.accepts(200))
}

func TestLabLoadCountsEveryFailure(t *testing.T) {
	t.Parallel()

	ok := httptest.NewTLSServer(labEchoHandler("8a3c9a2e-4b1d-4f6e-9c2a-7d5e1f0b3c4a"))
	defer ok.Close()

	unavailable := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer unavailable.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	closed := ln.Addr().String()
	require.NoError(t, ln.Close())

	targets := []labTarget{
		{Addr: ok.Listener.Addr().String(), Host: "a.example.com", Scheme: "https", Path: "/", Expect: 200},
		{Addr: unavailable.Listener.Addr().String(), Host: "b.example.com", Scheme: "https", Path: "/", Expect: 200},
		{Addr: closed, Host: "c.example.com", Scheme: "https", Path: "/", Expect: 200},
	}

	_, stop := startLabLoad(t, targets, 20)
	time.Sleep(2 * time.Second)
	res := stop()

	count := map[int]int{}

	for _, q := range res.Requests {
		count[q.Target]++

		switch q.Target {
		case 0:
			require.Equal(t, "ok", q.Class, q.Err)
			require.Equal(t, "envoy-gateway", q.Router)
		case 1:
			require.Equal(t, "status", q.Class)
			require.Equal(t, 503, q.Status)
		case 2:
			require.Equal(t, "refused", q.Class, q.Err)
		}
	}

	require.Len(t, res.Failed(), count[1]+count[2])
	require.InDelta(t, 40, len(res.Requests), 6)
	require.Positive(t, count[0])
	require.Positive(t, count[1])
	require.Positive(t, count[2])
	require.Equal(t, map[string]float64{"envoy-gateway": 1}, res.RouterShare(0))
	require.Contains(t, res.Summary(), fmt.Sprintf("requests=%d failed=%d", len(res.Requests), count[1]+count[2]))

	for i := 1; i < len(res.Requests); i++ {
		require.LessOrEqual(t, res.Requests[i-1].Start, res.Requests[i].Start)
	}
}

func TestWriteLabCSV(t *testing.T) {
	res := labLoadResult{
		Targets: []labTarget{{Addr: "192.0.2.1:30443", Host: "web.example.com", Scheme: "https", Path: "/", Expect: 200}},
		Requests: []labRequest{
			{Start: 5 * time.Millisecond, Class: "ok", Status: 200, Router: routerTypeEnvoy},
			{Start: 10 * time.Millisecond, Class: "reset", Err: "read: connection reset, by peer\nagain"},
		},
	}

	t.Setenv("ROUTER_GATEWAY_LAB_OUT", "")
	writeLabCSV(t, "none", res)

	dir := t.TempDir()
	t.Setenv("ROUTER_GATEWAY_LAB_OUT", dir)
	writeLabCSV(t, "load", res)

	data, err := os.ReadFile(filepath.Join(dir, "load.csv"))
	require.NoError(t, err)

	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.Len(t, lines, 3)
	require.Equal(t, "rel_ms,start_ms,lat_ms,scheme,node,host,local,class,status,via,peer,cert,alpn,err", lines[0])
	require.True(t, strings.HasPrefix(lines[1], "5,"), lines[1])
	require.Contains(t, lines[1], ",https,192.0.2.1,web.example.com/,,ok,200,envoy-gateway,,")
	require.True(t, strings.HasSuffix(lines[2], ",reset,0,,,,,read: connection reset; by peer again"), lines[2])

	_, err = os.Stat(filepath.Join(dir, "none.csv"))
	require.True(t, os.IsNotExist(err))
}

func TestRawHTTP1ReturnsServerBody(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	const reply = "GET /normalized HTTP/1.1"

	received := make(chan string, 1)

	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()

		r := bufio.NewReader(c)
		head := ""
		for {
			line, err := r.ReadString('\n')
			head += line
			if err != nil || line == "\r\n" {
				break
			}
		}
		received <- head

		_, _ = fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(reply), reply)
	}()

	head := "GET /a//b HTTP/1.1\r\nHost: x\r\n\r\n"

	status, body := rawHTTP1(t, ln.Addr().String(), head)
	require.Equal(t, 200, status)
	require.Equal(t, reply, body)
	require.Equal(t, head, <-received)
}

func TestLabExecRequest(t *testing.T) {
	type seen struct {
		method, path, host, sni, upgrade string
		query                            url.Values
	}

	got := make(chan seen, 1)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sni := ""
		if r.TLS != nil {
			sni = r.TLS.ServerName
		}
		select {
		case got <- seen{method: r.Method, path: r.URL.Path, host: r.Host, sni: sni, upgrade: r.Header.Get("Upgrade"), query: r.URL.Query()}:
		default:
		}
		http.Error(w, "refused", http.StatusForbidden)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := labExec(ctx, srv.Listener.Addr().String(), "api.rack.example.com", "rack-system", "api-0", "kubernetes", "/kubectl", "version", "--client")
	require.Error(t, err)

	s := <-got
	require.Equal(t, http.MethodPost, s.method)
	require.Equal(t, "/kubernetes/api/v1/namespaces/rack-system/pods/api-0/exec", s.path)
	require.Equal(t, "api.rack.example.com", s.host)
	require.Equal(t, "api.rack.example.com", s.sni)
	require.Equal(t, "SPDY/3.1", s.upgrade)
	require.Equal(t, []string{"/kubectl", "version", "--client"}, s.query["command"])
	require.Equal(t, "kubernetes", s.query.Get("container"))
	require.Equal(t, "true", s.query.Get("stdout"))
	require.Equal(t, "true", s.query.Get("stderr"))
}

func TestLabDoRedirectLocation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/secure":
			w.Header().Set("Location", "https://web.example.com/")
		case "/plain":
			w.Header().Set("Location", "http://web.example.com/")
		}
		w.WriteHeader(http.StatusPermanentRedirect)
	}))
	defer srv.Close()

	tr := labTransport()
	defer tr.CloseIdleConnections()

	secure := labDo(tr, &labTarget{Addr: srv.Listener.Addr().String(), Host: "web.example.com", Scheme: "http", Path: "/secure", Expect: 308}, time.Now())
	require.Equal(t, "ok", secure.Class, secure.Err)
	require.Equal(t, "https://web.example.com/", secure.Location)

	plain := labDo(tr, &labTarget{Addr: srv.Listener.Addr().String(), Host: "web.example.com", Scheme: "http", Path: "/plain", Expect: 308}, time.Now())
	require.Equal(t, "status", plain.Class)
	require.Equal(t, "location http://web.example.com/", plain.Err)

	res := labLoadResult{
		Targets:  []labTarget{{Host: "web.example.com", Scheme: "http", Expect: 308}, {Host: "web.example.com", Scheme: "https"}},
		Requests: []labRequest{{Target: 0, Class: "ok", Status: 308}, {Target: 0, Class: "status", Status: 308}, {Target: 1, Class: "ok", Status: 200}},
	}
	require.Equal(t, "http://web.example.com requests=2 failed=1 statuses=[308:2]", res.TargetSummary("http", "web.example.com"))
}

func TestRawHTTP1TLSReturnsServerBody(t *testing.T) {
	certPEM, keyPEM, err := labCertificate("web.example.com")
	require.NoError(t, err)

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	require.NoError(t, err)
	defer ln.Close()

	const reply = "GET /a%2Fb HTTP/1.1"

	sni := make(chan string, 1)

	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()

		tc, ok := c.(*tls.Conn)
		if !ok || tc.Handshake() != nil {
			return
		}
		sni <- tc.ConnectionState().ServerName

		r := bufio.NewReader(c)
		for {
			line, err := r.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
		}

		_, _ = fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(reply), reply)
	}()

	status, body := rawHTTP1TLS(t, ln.Addr().String(), "web.example.com", "GET /a//b HTTP/1.1\r\nHost: web.example.com\r\n\r\n")
	require.Equal(t, 200, status)
	require.Equal(t, reply, body)
	require.Equal(t, "web.example.com", <-sni)
}

func TestLabBurstOneConnectionEach(t *testing.T) {
	t.Parallel()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		labEchoHandler("8a3c9a2e-4b1d-4f6e-9c2a-7d5e1f0b3c4a")(w, r)
	}))
	defer srv.Close()

	res := labBurst(labTarget{Addr: srv.Listener.Addr().String(), Host: "web.example.com", Scheme: "https", Path: "/"}, 60, 500*time.Millisecond, 10*time.Second)

	require.Equal(t, 60, res.Requests, res.String())
	require.Equal(t, 60, res.Conns, res.String())
	require.Equal(t, map[string]int{"200": 60}, res.Statuses, res.String())
	require.Equal(t, map[string]int{"ok": 60}, res.Classes, res.String())
	require.Equal(t, map[string]int{"envoy-gateway": 60}, res.Routers, res.String())
	require.Less(t, res.Spread, 2*time.Second, res.String())
	require.GreaterOrEqual(t, res.Longest, 300*time.Millisecond, res.String())

	refused := labBurst(labTarget{Addr: "127.0.0.1:1", Host: "web.example.com", Scheme: "https", Path: "/"}, 3, 0, time.Second)
	require.Equal(t, map[string]int{"refused": 3}, refused.Classes, refused.String())
	require.Equal(t, map[string]int{"0": 3}, refused.Statuses, refused.String())
}

func TestLabGRPCHealth(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/grpc.health.v1.Health/Check" || r.Header.Get("Content-Type") != "application/grpc" || r.Header.Get("Te") != "trailers" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(body, []byte{0, 0, 0, 0, 0}) {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		w.Header().Set("Trailer", "Grpc-Status")
		w.Header().Set("Content-Type", "application/grpc")
		_, _ = w.Write([]byte{0, 0, 0, 0, 2, 8, 1})
		w.Header().Set("Grpc-Status", "0")
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	res := labGRPCHealth(srv.Listener.Addr().String(), "web.example.com")
	require.Empty(t, res.Err)
	require.Equal(t, 200, res.Status, res.String())
	require.Equal(t, "HTTP/2.0", res.Proto, res.String())
	require.Equal(t, []byte{0, 0, 0, 0, 2, 8, 1}, res.Body, res.String())
	require.Equal(t, "0", res.GRPCStatus, res.String())
}

func TestLabGRPCCleartext(t *testing.T) {
	protocols := &http.Protocols{}
	protocols.SetUnencryptedHTTP2(true)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.TLS != nil || r.Host != "web.example.com" || r.URL.Path != "/grpc.health.v1.Health/Check" || r.Header.Get("Content-Type") != "application/grpc" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Trailer", "Grpc-Status")
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("X-Pod", "web-0")
		_, _ = w.Write([]byte{0, 0, 0, 0, 2, 8, 1})
		w.Header().Set("Grpc-Status", "0")
	}))
	srv.Config.Protocols = protocols
	srv.Start()
	defer srv.Close()

	res := labGRPCCleartext(srv.Listener.Addr().String(), "web.example.com")
	require.True(t, res.serving(), res.String())
	require.Equal(t, "web-0", res.Pod)

	encrypted := labGRPCHealth(srv.Listener.Addr().String(), "web.example.com")
	require.False(t, encrypted.serving(), encrypted.String())
	require.NotEmpty(t, encrypted.Err)
}

func TestLabTLSGet(t *testing.T) {
	certPEM, keyPEM, err := labCertificate("web.example.com")
	require.NoError(t, err)

	otherPEM, _, err := labCertificate("web.example.com")
	require.NoError(t, err)

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)

	seen := make(chan [3]string, 2)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- [3]string{r.TLS.ServerName, r.Host, r.URL.Path}
		_, _ = io.WriteString(w, "served")
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()

	res := labTLSGet(srv.Listener.Addr().String(), "web.example.com", "web.example.com", "/p")
	require.Empty(t, res.Err)
	require.Equal(t, 200, res.Status)
	require.Equal(t, "served", res.Body)
	require.True(t, res.presents(certPEM), res.String())
	require.False(t, res.presents(otherPEM), res.String())
	require.Equal(t, [3]string{"web.example.com", "web.example.com", "/p"}, <-seen)

	res = labTLSGet(srv.Listener.Addr().String(), "", "web.example.com", "/")
	require.Equal(t, 200, res.Status, res.String())
	require.Equal(t, [3]string{"", "web.example.com", "/"}, <-seen)

	refused := labTLSGet("127.0.0.1:1", "web.example.com", "web.example.com", "/")
	require.NotEmpty(t, refused.Err)
	require.False(t, refused.presents(certPEM))
}

func TestLabHandshake(t *testing.T) {
	certPEM, keyPEM, err := labCertificate("web.example.com")
	require.NoError(t, err)

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "served")
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2", "http/1.1"}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()

	addr := srv.Listener.Addr().String()

	leaf, proto, err := labHandshake(addr, "web.example.com", []string{"h2", "http/1.1"})
	require.NoError(t, err)
	require.Equal(t, "h2", proto)
	require.Equal(t, labLeaf(certPEM).Raw, leaf.Raw)
	require.Equal(t, "CN=web.example.com serial="+leaf.SerialNumber.Text(16), labLeafString(leaf))

	_, proto, err = labHandshake(addr, "web.example.com", []string{"http/1.1"})
	require.NoError(t, err)
	require.Equal(t, "http/1.1", proto)

	_, _, err = labHandshake("127.0.0.1:1", "web.example.com", nil)
	require.Error(t, err)

	require.Nil(t, labLeaf([]byte("not a certificate")))
	require.Equal(t, "none", labLeafString(nil))
}

func TestLabCertificateWindow(t *testing.T) {
	notBefore := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	notAfter := time.Now().Add(90 * time.Second).Truncate(time.Second)

	certPEM, keyPEM, err := labCertificateWindow(notBefore, notAfter, "a.example.com", "b.example.com")
	require.NoError(t, err)

	leaf := labLeaf(certPEM)
	require.NotNil(t, leaf)
	require.True(t, notBefore.Equal(leaf.NotBefore), leaf.NotBefore)
	require.True(t, notAfter.Equal(leaf.NotAfter), leaf.NotAfter)
	require.Equal(t, []string{"a.example.com", "b.example.com"}, leaf.DNSNames)

	_, err = tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)
}

func TestLabChainCertificate(t *testing.T) {
	chain, key, root, err := labChainCertificate("chain.example.com")
	require.NoError(t, err)

	pair, err := tls.X509KeyPair(chain, key)
	require.NoError(t, err)
	require.Len(t, pair.Certificate, 2)

	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	require.NoError(t, err)
	intermediate, err := x509.ParseCertificate(pair.Certificate[1])
	require.NoError(t, err)

	require.True(t, time.Now().After(intermediate.NotAfter))
	require.True(t, intermediate.IsCA)

	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(root))

	intermediates := x509.NewCertPool()
	intermediates.AddCert(intermediate)

	_, err = leaf.Verify(x509.VerifyOptions{DNSName: "chain.example.com", Roots: roots, Intermediates: intermediates})
	require.NoError(t, err)

	record := routerCertificateRecord(chain, key)
	require.True(t, record.Valid)
	require.Equal(t, []string{"chain.example.com"}, record.Names)
	require.True(t, record.ChainNotAfter.Equal(intermediate.NotAfter))

	env := gatewayEnv{Now: time.Now(), SecretExists: func(_, _ string) bool { return true }, Certificate: func(_, _ string) *gatewayCertificate { return &record }}
	require.Equal(t, gatewayCertificateChainExpired, env.certificateUse("ns", "cert-chain", "chain.example.com"))
}

func TestLabLogLine(t *testing.T) {
	logs := strings.Join([]string{
		`2026-12-20T08:00:00Z {"request_id":"other","x_forwarded_for":"10.0.0.1"}`,
		`not json id-1`,
		`{"request_id":"id-1","x_forwarded_for":"1.2.3.4, 10.244.0.1","status":200,"http_referrer":null}`,
	}, "\n")

	line := labLogLine(logs, "id-1")
	require.NotNil(t, line)
	require.Equal(t, "1.2.3.4, 10.244.0.1", labLogField(line, "x_forwarded_for"))
	require.Equal(t, "200", labLogField(line, "status"))
	require.Empty(t, labLogField(line, "http_referrer"))
	require.Empty(t, labLogField(line, "missing"))

	require.Nil(t, labLogLine(logs, "id-2"))
}

func TestLabLiveRequests(t *testing.T) {
	line := func(at, vhost, path, remote string, status int) string {
		return fmt.Sprintf(`{"time":%q,"vhost":%q,"path":%q,"remote_addr":%q,"status":%d}`, at, vhost, path, remote, status)
	}

	logs := strings.Join([]string{
		"starting main dispatch loop api.example.com 10.0.0.5",
		line("2026-01-02T03:04:04+00:00", "api.example.com", "/check", "10.0.0.5", 503),
		line("2026-01-02T03:04:05+00:00", "api.example.com", "/check", "10.0.0.5", 200),
		line("2026-01-02T03:04:06+00:00", "api.example.com", "/check", "10.0.0.51", 500),
		line("2026-01-02T03:04:06+00:00", "api.example.com", "/apps", "10.0.0.5", 500),
		line("2026-01-02T03:04:07+00:00", "web.example.com", "/check", "10.0.0.5", 500),
		line("2026-01-02T03:04:08+00:00", "api.example.com", "/check", "10.0.0.5", 404),
	}, "\n")

	since := time.Date(2026, 1, 2, 3, 4, 5, 900_000_000, time.UTC)

	require.Equal(t, []string{"200", "404"}, labLiveRequests(logs, "api.example.com", "10.0.0.5", since))
	require.Empty(t, labLiveRequests(logs, "api.example.com", "10.0.0.6", since))
	require.Empty(t, labLiveRequests(logs, "api.example.com", "10.0.0.5", since.Add(time.Minute)))
}

func TestLabProxyRequest(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	signature := []byte("\r\n\r\n\x00\r\nQUIT\n")

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}

			go func(c net.Conn) {
				defer c.Close()

				head := make([]byte, 28)
				if _, err := io.ReadFull(c, head); err != nil || !bytes.Equal(head[:12], signature) {
					return
				}

				src := net.JoinHostPort(net.IP(head[16:20]).String(), strconv.Itoa(int(head[24])<<8|int(head[25])))

				req, err := http.ReadRequest(bufio.NewReader(c))
				if err != nil {
					return
				}

				body := "src=" + src + " host=" + req.Host
				_, _ = fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
			}(c)
		}
	}()

	src := &net.TCPAddr{IP: net.ParseIP("203.0.113.7"), Port: 51000}

	status, _, body, err := labProxyRequest(ln.Addr().String(), "web.example.com", "http", "/", src)
	require.NoError(t, err)
	require.Equal(t, 200, status)
	require.Equal(t, "src=203.0.113.7:51000 host=web.example.com", body)

	_, _, _, err = labProxyRequest(ln.Addr().String(), "web.example.com", "http", "/", nil)
	require.Error(t, err)
	require.Contains(t, []string{"eof", "reset"}, labClassify(err), err.Error())
}

type labTestServer struct {
	srv   *httptest.Server
	mu    sync.Mutex
	conns []net.Conn
}

type labTrackingListener struct {
	net.Listener
	s *labTestServer
}

func (l labTrackingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.s.mu.Lock()
		l.s.conns = append(l.s.conns, c)
		l.s.mu.Unlock()
	}

	return c, err
}

func (s *labTestServer) kill() {
	s.mu.Lock()
	for _, c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()

	s.srv.Close()
}

func newLabHeldServer(t *testing.T) *labTestServer {
	t.Helper()

	mux := http.NewServeMux()
	mux.Handle("/", labEchoHandler("8a3c9a2e-4b1d-4f6e-9c2a-7d5e1f0b3c4a"))

	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		secs, _ := strconv.Atoi(r.URL.Query().Get("secs"))
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		f, _ := w.(http.Flusher)
		for i := 0; i < secs; i++ {
			if _, err := fmt.Fprintf(w, "line=%d\n", i); err != nil {
				return
			}
			if f != nil {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(time.Second):
			}
		}
		fmt.Fprintf(w, "%s done\n", time.Now().UTC().Format(time.RFC3339Nano))
	})

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			mt, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err := c.WriteMessage(mt, []byte("echo="+string(msg))); err != nil {
				return
			}
		}
	})

	s := &labTestServer{}
	s.srv = httptest.NewUnstartedServer(mux)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	s.srv.Listener = labTrackingListener{Listener: ln, s: s}
	s.srv.EnableHTTP2 = true
	s.srv.StartTLS()

	t.Cleanup(s.kill)

	return s
}

func TestLabHeldCountsErrors(t *testing.T) {
	t.Parallel()

	t.Run("healthy", func(t *testing.T) {
		t.Parallel()

		s := newLabHeldServer(t)

		snapshot, stop := startLabHeld(t, s.srv.Listener.Addr().String(), "web.example.com", 2*time.Second)
		time.Sleep(time.Second + 500*time.Millisecond)
		require.Positive(t, snapshot().H1.Requests)
		time.Sleep(time.Second + 500*time.Millisecond)
		res := stop()

		require.Equal(t, 0, res.H1.Errors, res.String())
		require.Equal(t, 1, res.H1.Conns, res.String())
		require.GreaterOrEqual(t, res.H1.Requests, 3, res.String())
		require.Equal(t, map[string]int{"HTTP/1.1": res.H1.Requests}, res.H1.Protos)
		require.Equal(t, map[string]int{"envoy-gateway": res.H1.Requests}, res.H1.Routers)

		require.Equal(t, 0, res.H2.Errors, res.String())
		require.Equal(t, 1, res.H2.Conns, res.String())
		require.Equal(t, map[string]int{"HTTP/2.0": res.H2.Requests}, res.H2.Protos)

		require.Equal(t, 0, res.WS.Errors, res.String())
		require.Equal(t, 1, res.WS.Conns, res.String())
		require.Positive(t, res.WS.Sent)
		require.Equal(t, res.WS.Sent, res.WS.Echoes, res.String())

		require.Equal(t, 200, res.Download.Status)
		require.True(t, res.Download.Done, res.String())
	})

	t.Run("server closed", func(t *testing.T) {
		t.Parallel()

		s := newLabHeldServer(t)

		_, stop := startLabHeld(t, s.srv.Listener.Addr().String(), "web.example.com", 5*time.Second)
		time.Sleep(time.Second)
		s.kill()
		time.Sleep(1500 * time.Millisecond)
		res := stop()

		require.GreaterOrEqual(t, res.WS.Errors, 1, res.String())
		require.GreaterOrEqual(t, res.H1.Errors, 1, res.String())
		require.False(t, res.Download.Done, res.String())
	})

	t.Run("stop waits for the download", func(t *testing.T) {
		t.Parallel()

		s := newLabHeldServer(t)

		_, stop := startLabHeld(t, s.srv.Listener.Addr().String(), "web.example.com", 3*time.Second)
		time.Sleep(time.Second)

		begin := time.Now()
		res := stop()

		require.True(t, res.Download.Done, res.String())
		require.Equal(t, 0, res.WS.Errors, res.String())
		require.Equal(t, res.WS.Sent, res.WS.Echoes, res.String())
		require.Less(t, time.Since(begin), 18*time.Second)
	})
}

type labConnCount struct{}

func TestLabKeepalive(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, ok := r.Context().Value(labConnCount{}).(*int)
		if !ok {
			http.Error(w, "no counter", http.StatusInternalServerError)
			return
		}
		*n++
		if *n == 3 {
			w.Header().Set("Connection", "close")
		}
		labEchoHandler("8a3c9a2e-4b1d-4f6e-9c2a-7d5e1f0b3c4a")(w, r)
	}))
	srv.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, labConnCount{}, new(int))
	}
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	for name, run := range map[string]func(addr, host string, n int) labKeepalive{"h1": labKeepaliveH1, "h2": labKeepaliveH2} {
		res := run(srv.Listener.Addr().String(), "web.example.com", 7)
		require.Empty(t, res.Err, "%s: %s", name, res)
		require.Equal(t, 7, res.Requests, "%s: %s", name, res)
		require.Equal(t, map[int]int{200: 7}, res.Statuses, "%s: %s", name, res)
		require.Equal(t, map[string]int{"envoy-gateway": 7}, res.Routers, "%s: %s", name, res)
		require.Equal(t, []int{3, 3, 1}, res.Conns, "%s: %s", name, res)
		require.Equal(t, "open", res.Ends[2], "%s: %s", name, res)
	}

	h1 := labKeepaliveH1(srv.Listener.Addr().String(), "web.example.com", 3)
	require.Equal(t, []string{"Connection: close"}, h1.Ends, h1.String())

	refused := labKeepaliveH1("127.0.0.1:1", "web.example.com", 2)
	require.NotEmpty(t, refused.Err)
	require.Zero(t, refused.Requests)
}

func TestLabHeadRouter(t *testing.T) {
	head := "GET / HTTP/1.1\r\nHost: web.example.com.\r\nx-request-id: 0f8c3d0e2a5b4c6d8e9f0a1b2c3d4e5f\r\nX-Forwarded-Host: web.example.com.\r\n\r\n"

	require.Equal(t, []string{"web.example.com."}, labHeadValues(head, "host"))
	require.Empty(t, labHeadValues(head, "Proxy"))
	require.Equal(t, routerTypeNginx, labHeadRouter(head))
	require.Equal(t, routerTypeEnvoy, labHeadRouter("GET / HTTP/1.1\r\nX-Request-Id: 8a3c9a2e-4b1d-4f6e-9c2a-7d5e1f0b3c4a\r\n\r\n"))
	require.Empty(t, labHeadRouter("GET / HTTP/1.1\r\n\r\n"))
}

func TestLabRawExchange(t *testing.T) {
	seen := make(chan [3]string, 1)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sni := ""
		if r.TLS != nil {
			sni = r.TLS.ServerName
		}
		seen <- [3]string{r.Method, r.Host, sni}
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "teapot")
	}))
	srv.StartTLS()
	defer srv.Close()

	status, body, err := labRawExchange(srv.Listener.Addr().String(), "web.example.com", "TRACE / HTTP/1.1\r\nHost: web.example.com.\r\nConnection: close\r\n\r\n")
	require.NoError(t, err)
	require.Equal(t, http.StatusTeapot, status)
	require.Equal(t, "teapot", body)
	require.Equal(t, [3]string{"TRACE", "web.example.com.", "web.example.com"}, <-seen)

	_, _, err = labRawExchange("127.0.0.1:1", "", "GET / HTTP/1.1\r\n\r\n")
	require.Error(t, err)
}

func labH2TestServer(t *testing.T, h2 bool) (*httptest.Server, []byte) {
	t.Helper()

	certPEM, keyPEM, err := labCertificate("web.example.com", "grpc.example.com")
	require.NoError(t, err)

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/grpc" {
			if r.Host == "close.example.com" {
				w.Header().Set("Connection", "close")
			}
			labEchoHandler("8a3c9a2e-4b1d-4f6e-9c2a-7d5e1f0b3c4a")(w, r)
			return
		}
		if r.Host == "unimplemented.example.com" {
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Grpc-Status", "12")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Trailer", "Grpc-Status")
		w.Header().Set("Content-Type", "application/grpc")
		_, _ = w.Write([]byte{0, 0, 0, 0, 2, 8, 1})
		w.Header().Set("Grpc-Status", "0")
	}))
	protos := []string{"http/1.1"}
	if h2 {
		protos = []string{"h2", "http/1.1"}
	}

	srv.EnableHTTP2 = h2
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: protos, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	return srv, certPEM
}

func TestLabH2Check(t *testing.T) {
	srv, certPEM := labH2TestServer(t, true)
	addr := srv.Listener.Addr().String()

	res := labH2Check(addr, "web.example.com", false)
	require.True(t, res.ok(routerTypeEnvoy, false), res.String())
	require.Equal(t, labLeaf(certPEM).Raw, res.Leaf.Raw)
	require.False(t, res.ok(routerTypeNginx, false), res.String())

	res = labH2Check(addr, "grpc.example.com", true)
	require.True(t, res.ok(routerTypeEnvoy, true), res.String())

	h1, _ := labH2TestServer(t, false)

	res = labH2Check(h1.Listener.Addr().String(), "web.example.com", false)
	require.Equal(t, "http/1.1", res.ALPN, res.String())
	require.False(t, res.ok(routerTypeEnvoy, false), res.String())

	res = labH2Check(h1.Listener.Addr().String(), "grpc.example.com", true)
	require.False(t, res.ok(routerTypeEnvoy, true), res.String())

	refused := labH2Check("127.0.0.1:1", "web.example.com", false)
	require.NotEmpty(t, refused.Err)
	require.False(t, refused.ok(routerTypeEnvoy, false))
}

func TestLabConnLoad(t *testing.T) {
	srv, certPEM := labH2TestServer(t, true)

	label := func(c *x509.Certificate) string {
		if bytes.Equal(c.Raw, labLeaf(certPEM).Raw) {
			return "server"
		}
		return labLeafString(c)
	}

	l := startLabConnLoad(t, srv.Listener.Addr().String(), routerTypeEnvoy, []labConnHost{{Label: "web", Host: "web.example.com"}, {Label: "grpc", Host: "grpc.example.com", GRPC: true}}, label)
	time.Sleep(700 * time.Millisecond)
	poked := l.since()
	l.poke()
	time.Sleep(300 * time.Millisecond)
	events := l.stop()

	kinds := map[string]int{}
	for _, e := range events {
		kinds[e.Kind]++
	}
	require.Len(t, kinds, 8, labCounts(kinds))

	for _, kind := range []string{"h1idle", "h2idle", "grpcidle"} {
		require.Equal(t, 2, kinds[kind], kind)
	}

	for _, host := range []string{"web", "grpc"} {
		s := labConnAnalyze(events, host, 0, time.Hour, "server")
		require.Positive(t, s.Sent, s.String())
		require.Empty(t, s.Failed, s.String())
		require.Empty(t, s.Wrong, s.String())
		require.Empty(t, s.NotH2, s.String())
		require.Equal(t, s.Conns["h1"]+s.Conns["h1idle"], s.ALPN["http/1.1"], s.String())
		require.Equal(t, s.New-s.Conns["h1"]-s.Conns["h1idle"], s.ALPN["h2"], s.String())
		require.Equal(t, s.New, s.Certs["server"], s.String())

		after := labConnAnalyze(events, host, poked, time.Hour, "server")
		require.Positive(t, after.Idle, after.String())
		require.Equal(t, after.Idle, after.IdleReused, after.String())
		require.Zero(t, after.closed(), after.String())
	}

	s := labConnAnalyze(events, "web", 0, time.Hour)
	require.Len(t, s.Wrong, s.New, s.String())

	tr := labConnTransport(srv.Listener.Addr().String(), "unimplemented.example.com", true)
	defer tr.CloseIdleConnections()

	e := labConnRequest(tr, "unimplemented.example.com", true, routerTypeEnvoy, label)
	require.False(t, e.OK, e.String())
	require.Equal(t, "200 grpc-status=12", e.Status, e.String())
	require.Equal(t, "h2", e.ALPN, e.String())

	h1 := labConnTransport(srv.Listener.Addr().String(), "close.example.com", false)
	defer h1.CloseIdleConnections()

	e = labConnRequest(h1, "close.example.com", false, routerTypeEnvoy, label)
	require.True(t, e.OK, e.String())
	require.True(t, e.Close, e.String())
	require.Equal(t, "http/1.1", e.ALPN, e.String())

	first := e.Conn

	e = labConnRequest(h1, "close.example.com", false, routerTypeEnvoy, label)
	require.True(t, e.New, e.String())
	require.NotEqual(t, first, e.Conn, e.String())
}

func TestLabGatewayListener(t *testing.T) {
	u := &unstructured.Unstructured{Object: map[string]interface{}{
		"metadata": map[string]interface{}{"name": "router", "namespace": "rack-system", "generation": int64(3)},
		"spec": map[string]interface{}{"listeners": []interface{}{
			map[string]interface{}{"name": "http"},
			map[string]interface{}{"name": "https", "tls": map[string]interface{}{"certificateRefs": []interface{}{
				map[string]interface{}{"kind": "Secret", "name": "router-default-cert"},
				map[string]interface{}{"kind": "Secret", "name": "cert-web-domains", "namespace": "rack-app02"},
			}}},
		}},
		"status": map[string]interface{}{"listeners": []interface{}{
			map[string]interface{}{"name": "https", "conditions": []interface{}{
				map[string]interface{}{"type": "ResolvedRefs", "status": "True", "reason": "ResolvedRefs", "observedGeneration": int64(3)},
				map[string]interface{}{"type": "OverlappingTLSConfig", "status": "True", "reason": "OverlappingCertificates", "message": "overlaps", "observedGeneration": int64(3)},
			}},
		}},
	}}

	require.Equal(t, []string{"rack-system/router-default-cert", "rack-app02/cert-web-domains"}, labGatewayRefsOf(u))

	conditions, overlapping, resolved := labGatewayListener(u, "https")
	require.Equal(t, []string{"ResolvedRefs=True(ResolvedRefs)", "OverlappingTLSConfig=True(OverlappingCertificates)"}, conditions)
	require.Equal(t, []string{"True OverlappingCertificates: overlaps"}, labOverlappingCertificates(overlapping))
	require.True(t, resolved)

	u.SetGeneration(4)
	_, _, resolved = labGatewayListener(u, "https")
	require.False(t, resolved)

	conditions, overlapping, resolved = labGatewayListener(u, "http")
	require.Empty(t, conditions)
	require.Empty(t, overlapping)
	require.False(t, resolved)
}

func TestLabConnAnalyzeWindow(t *testing.T) {
	events := []labConnEvent{
		{At: time.Second, Host: "a", Kind: "tls", Conn: "1", New: true, OK: true, Cert: "old", ALPN: "h2"},
		{At: 2 * time.Second, Host: "a", Kind: "tls", Conn: "2", New: true, OK: true, Cert: "new", ALPN: "h2"},
		{At: 3 * time.Second, Host: "a", Kind: "tls", Conn: "3", New: true, Cert: "default", ALPN: "http/1.1", Status: "404"},
		{At: 3 * time.Second, Host: "b", Kind: "tls", Conn: "4", New: true, OK: true, Cert: "new", ALPN: "h2"},
	}

	s := labConnAnalyze(events, "a", 1500*time.Millisecond, time.Hour, "old", "new")
	require.Equal(t, 2, s.Sent)
	require.Len(t, s.Failed, 1)
	require.Len(t, s.Wrong, 1)
	require.Equal(t, map[string]int{"h2": 1, "http/1.1": 1}, s.ALPN)
	require.Equal(t, 2*time.Second, s.First["new"])
	_, old := s.Last["old"]
	require.False(t, old)
	require.Zero(t, s.closed())

	events = append(events,
		labConnEvent{At: 4 * time.Second, Host: "a", Kind: "h1", Conn: "5", OK: true, Cert: "new", ALPN: "http/1.1", Close: true},
		labConnEvent{At: 4 * time.Second, Host: "a", Kind: "h2idle", Conn: "6", New: true, OK: true, Cert: "new", ALPN: "h2"},
		labConnEvent{At: 4 * time.Second, Host: "a", Kind: "h1idle", Conn: "7", OK: true, Cert: "new", ALPN: "http/1.1"},
		labConnEvent{At: 4 * time.Second, Host: "a", Kind: "tls", Conn: "8", New: true, OK: true, Cert: "new", ALPN: "h2", Close: true},
	)

	s = labConnAnalyze(events, "a", 3500*time.Millisecond, time.Hour, "new")
	require.Equal(t, map[string]int{"h1": 1}, s.Closes)
	require.Equal(t, map[string]int{"h2idle": 1}, s.Reconnects)
	require.Equal(t, 2, s.Idle)
	require.Equal(t, 1, s.IdleReused)
	require.Equal(t, 2, s.closed())
	require.Empty(t, s.NotH2)
}
