// Package metrics collects Workly's metrics and serves them in the
// Prometheus text exposition format.
//
// It implements the small subset of the format Workly needs (counters,
// gauges and histograms with labels) on the standard library, rather than
// pulling in a Prometheus client.
package metrics

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Registry holds metric families and writes them in registration order.
type Registry struct {
	mu       sync.Mutex
	families []family
	// collect hooks run before each scrape, e.g. to refresh gauges from the
	// database. scrapeMu serializes scrapes so hooks don't interleave.
	collect  []func(context.Context)
	scrapeMu sync.Mutex
}

type family interface {
	write(w *bufio.Writer)
}

func NewRegistry() *Registry { return &Registry{} }

func (r *Registry) register(f family) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.families = append(r.families, f)
}

// OnCollect registers a hook that runs before every scrape.
func (r *Registry) OnCollect(fn func(ctx context.Context)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.collect = append(r.collect, fn)
}

// scrapeWriteTimeout bounds writing a rendered metrics payload to a client.
const scrapeWriteTimeout = 15 * time.Second

// Handler serves the metrics.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// Render into memory before writing to the socket so a slow scraper
		// never holds scrapeMu or metric mutexes across network I/O.
		var buf bytes.Buffer
		bw := bufio.NewWriter(&buf)
		r.Write(req.Context(), bw)
		_ = bw.Flush()

		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Now().Add(scrapeWriteTimeout))
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write(buf.Bytes())
	})
}

// Write runs the collect hooks and writes every family.
func (r *Registry) Write(ctx context.Context, w *bufio.Writer) {
	r.scrapeMu.Lock()
	defer r.scrapeMu.Unlock()
	r.mu.Lock()
	hooks := slices.Clone(r.collect)
	families := slices.Clone(r.families)
	r.mu.Unlock()
	for _, fn := range hooks {
		fn(ctx)
	}
	for _, f := range families {
		f.write(w)
	}
}

// vec is the shared part of a labelled metric family.
type vec struct {
	name, help, typ string
	labels          []string
}

func (v vec) header(w *bufio.Writer) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", v.name, escapeHelp(v.help), v.name, v.typ)
}

// keyBuf writes label values joined by \xff into buf (growing only if needed)
// so map lookups on existing series allocate zero bytes.
func (v vec) keyBuf(buf []byte, values []string) []byte {
	if len(values) != len(v.labels) {
		panic(fmt.Sprintf("metrics: %s takes %d label values, got %d", v.name, len(v.labels), len(values)))
	}
	for i, val := range values {
		if i > 0 {
			buf = append(buf, '\xff')
		}
		buf = append(buf, val...)
	}
	return buf
}

// labelBase renders the inner pairs a="x",b="y" (without braces) once per series.
func (v vec) labelBase(key string) string {
	if len(v.labels) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(key) + len(v.labels)*12)
	rest := key
	for i, label := range v.labels {
		if i > 0 {
			b.WriteByte(',')
		}
		var val string
		if sep := strings.IndexByte(rest, '\xff'); sep >= 0 {
			val, rest = rest[:sep], rest[sep+1:]
		} else {
			val, rest = rest, ""
		}
		b.WriteString(label)
		b.WriteString(`="`)
		b.WriteString(escapeLabel(val))
		b.WriteByte('"')
	}
	return b.String()
}

// labelPairs renders {a="x",b="y"} plus any extra pair (the histogram's le).
func (v vec) labelPairs(key string, extra ...string) string {
	base := v.labelBase(key)
	if base == "" && len(extra) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteByte('{')
	b.WriteString(base)
	for i := 0; i+1 < len(extra); i += 2 {
		if base != "" || i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(extra[i])
		b.WriteString(`="`)
		b.WriteString(extra[i+1])
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

// Counter is a monotonically increasing value per label set.
type Counter struct {
	vec
	mu     sync.Mutex
	values map[string]*float64
}

func (r *Registry) Counter(name, help string, labels ...string) *Counter {
	c := &Counter{vec: vec{name, help, "counter", labels}, values: map[string]*float64{}}
	r.register(c)
	return c
}

func (c *Counter) Inc(labelValues ...string) { c.Add(1, labelValues...) }

func (c *Counter) Add(v float64, labelValues ...string) {
	var stack [128]byte
	kb := c.keyBuf(stack[:0], labelValues)
	c.mu.Lock()
	if p := c.values[string(kb)]; p != nil {
		*p += v
		c.mu.Unlock()
		return
	}
	val := v
	c.values[string(kb)] = &val
	c.mu.Unlock()
}

type sample struct {
	key string
	val float64
}

func (c *Counter) write(w *bufio.Writer) {
	c.header(w)
	c.mu.Lock()
	snap := make([]sample, 0, len(c.values))
	for _, k := range sortedKeys(c.values) {
		snap = append(snap, sample{key: k, val: *c.values[k]})
	}
	c.mu.Unlock()
	for _, s := range snap {
		base := c.labelBase(s.key)
		w.WriteString(c.name)
		if base != "" {
			w.WriteByte('{')
			w.WriteString(base)
			w.WriteByte('}')
		}
		w.WriteByte(' ')
		w.WriteString(formatFloat(s.val))
		w.WriteByte('\n')
	}
}

// Gauge is a value per label set that can go up and down.
type Gauge struct {
	vec
	mu     sync.Mutex
	values map[string]*float64
}

func (r *Registry) Gauge(name, help string, labels ...string) *Gauge {
	g := &Gauge{vec: vec{name, help, "gauge", labels}, values: map[string]*float64{}}
	r.register(g)
	return g
}

func (g *Gauge) Set(v float64, labelValues ...string) {
	var stack [128]byte
	kb := g.keyBuf(stack[:0], labelValues)
	g.mu.Lock()
	if p := g.values[string(kb)]; p != nil {
		*p = v
		g.mu.Unlock()
		return
	}
	val := v
	g.values[string(kb)] = &val
	g.mu.Unlock()
}

// Reset removes every label set, e.g. before refreshing per-queue gauges so
// deleted queues disappear.
func (g *Gauge) Reset() {
	g.mu.Lock()
	clear(g.values)
	g.mu.Unlock()
}

func (g *Gauge) write(w *bufio.Writer) {
	g.header(w)
	g.mu.Lock()
	snap := make([]sample, 0, len(g.values))
	for _, k := range sortedKeys(g.values) {
		snap = append(snap, sample{key: k, val: *g.values[k]})
	}
	g.mu.Unlock()
	for _, s := range snap {
		base := g.labelBase(s.key)
		w.WriteString(g.name)
		if base != "" {
			w.WriteByte('{')
			w.WriteString(base)
			w.WriteByte('}')
		}
		w.WriteByte(' ')
		w.WriteString(formatFloat(s.val))
		w.WriteByte('\n')
	}
}

// Histogram counts observations into cumulative buckets per label set.
type Histogram struct {
	vec
	buckets   []float64
	bucketStr []string
	mu        sync.Mutex
	values    map[string]*histogramValue
}

type histogramValue struct {
	counts []uint64 // per bucket, not cumulative
	count  uint64
	sum    float64
}

func (r *Registry) Histogram(name, help string, buckets []float64, labels ...string) *Histogram {
	bstr := make([]string, len(buckets))
	for i, le := range buckets {
		bstr[i] = formatFloat(le)
	}
	h := &Histogram{
		vec:       vec{name, help, "histogram", labels},
		buckets:   buckets,
		bucketStr: bstr,
		values:    map[string]*histogramValue{},
	}
	r.register(h)
	return h
}

func (h *Histogram) Observe(v float64, labelValues ...string) {
	var stack [128]byte
	kb := h.keyBuf(stack[:0], labelValues)
	h.mu.Lock()
	hv := h.values[string(kb)]
	if hv == nil {
		hv = &histogramValue{counts: make([]uint64, len(h.buckets))}
		h.values[string(kb)] = hv
	}
	if i, _ := slices.BinarySearch(h.buckets, v); i < len(h.buckets) {
		hv.counts[i]++
	}
	hv.count++
	hv.sum += v
	h.mu.Unlock()
}

func (h *Histogram) write(w *bufio.Writer) {
	h.header(w)
	type histSnap struct {
		key    string
		counts []uint64
		count  uint64
		sum    float64
	}
	h.mu.Lock()
	snap := make([]histSnap, 0, len(h.values))
	for _, k := range sortedKeys(h.values) {
		hv := h.values[k]
		snap = append(snap, histSnap{
			key:    k,
			counts: slices.Clone(hv.counts),
			count:  hv.count,
			sum:    hv.sum,
		})
	}
	h.mu.Unlock()
	var num [32]byte
	for _, hv := range snap {
		base := h.labelBase(hv.key)
		var cumulative uint64
		for i, le := range h.bucketStr {
			cumulative += hv.counts[i]
			w.WriteString(h.name)
			w.WriteString("_bucket{")
			if base != "" {
				w.WriteString(base)
				w.WriteByte(',')
			}
			w.WriteString(`le="`)
			w.WriteString(le)
			w.WriteString(`"} `)
			w.Write(strconv.AppendUint(num[:0], cumulative, 10))
			w.WriteByte('\n')
		}
		w.WriteString(h.name)
		w.WriteString("_bucket{")
		if base != "" {
			w.WriteString(base)
			w.WriteByte(',')
		}
		w.WriteString(`le="+Inf"} `)
		w.Write(strconv.AppendUint(num[:0], hv.count, 10))
		w.WriteByte('\n')

		w.WriteString(h.name)
		w.WriteString("_sum")
		if base != "" {
			w.WriteByte('{')
			w.WriteString(base)
			w.WriteByte('}')
		}
		w.WriteByte(' ')
		w.WriteString(formatFloat(hv.sum))
		w.WriteByte('\n')

		w.WriteString(h.name)
		w.WriteString("_count")
		if base != "" {
			w.WriteByte('{')
			w.WriteString(base)
			w.WriteByte('}')
		}
		w.WriteByte(' ')
		w.Write(strconv.AppendUint(num[:0], hv.count, 10))
		w.WriteByte('\n')
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func formatFloat(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

var (
	labelEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }
func escapeHelp(s string) string  { return helpEscaper.Replace(s) }
