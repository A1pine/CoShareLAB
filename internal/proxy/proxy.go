// Package proxy manages the admin proxy pool used by Colab accounts. It
// validates proxy URLs, probes them through the configured egress and scores
// IP quality from latency and success rate.
package proxy

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Sentinel errors.
var (
	ErrInvalidProxy = errors.New("proxy: invalid proxy URL")
	ErrNotFound     = errors.New("proxy: proxy not found")
)

// Status values.
const (
	StatusUntested = "untested"
	StatusHealthy  = "healthy"
	StatusDegraded = "degraded"
	StatusDown     = "down"
)

// Proxy is the admin-facing projection. Credentials are masked.
type Proxy struct {
	ID           string     `json:"id"`
	Label        string     `json:"label"`
	Endpoint     string     `json:"endpoint"`
	Scheme       string     `json:"scheme"`
	Host         string     `json:"host"`
	Port         string     `json:"port"`
	Status       string     `json:"status"`
	IP           string     `json:"ip,omitempty"`
	Country      string     `json:"country,omitempty"`
	City         string     `json:"city,omitempty"`
	Org          string     `json:"org,omitempty"`
	LatencyMs    int64      `json:"latencyMs"`
	Attempts     int        `json:"attempts"`
	Successes    int        `json:"successes"`
	SuccessRate  float64    `json:"successRate"`
	QualityScore int        `json:"qualityScore"`
	Grade        string     `json:"grade"`
	LastError    string     `json:"lastError,omitempty"`
	LastChecked  *time.Time `json:"lastCheckedAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
}

// Summary aggregates the pool for the admin header.
type Summary struct {
	Total    int     `json:"total"`
	Healthy  int     `json:"healthy"`
	Degraded int     `json:"degraded"`
	Down     int     `json:"down"`
	Untested int     `json:"untested"`
	Average  float64 `json:"averageScore"`
}

type record struct {
	Proxy
	raw string
}

// Probe is the IP quality data returned by a checker.
type Probe struct {
	IP      string
	Country string
	City    string
	Org     string
}

// Checker tests one proxy and returns the observable egress identity.
type Checker interface {
	Check(ctx context.Context, rawURL string) (Probe, error)
}

// Config wires the manager.
type Config struct {
	Checker   Checker
	IPInfoURL string
	Timeout   time.Duration
	Clock     func() time.Time
}

// Manager owns the proxy pool.
type Manager struct {
	mu      sync.Mutex
	proxies map[string]*record
	order   []string
	checker Checker
	now     func() time.Time
}

// New builds a proxy pool. A nil checker uses a real HTTP/SOCKS5 prober.
func New(cfg Config) *Manager {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 12 * time.Second
	}
	if cfg.IPInfoURL == "" {
		cfg.IPInfoURL = "https://ipinfo.io/json"
	}
	if cfg.Checker == nil {
		cfg.Checker = &HTTPChecker{URL: cfg.IPInfoURL, Timeout: cfg.Timeout}
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	return &Manager{
		proxies: make(map[string]*record), checker: cfg.Checker, now: cfg.Clock,
	}
}

// Add validates and stores a proxy.
func (m *Manager) Add(label, raw string) (Proxy, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.Port() == "" {
		return Proxy{}, ErrInvalidProxy
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "socks5", "socks5h", "http", "https":
	default:
		return Proxy{}, ErrInvalidProxy
	}
	if parsed.Hostname() == "" {
		return Proxy{}, ErrInvalidProxy
	}
	label = strings.TrimSpace(label)
	if label == "" {
		label = parsed.Host
	}
	id := newID()
	item := &record{
		Proxy: Proxy{
			ID: id, Label: label, Endpoint: parsed.Redacted(), Scheme: scheme,
			Host: parsed.Hostname(), Port: parsed.Port(), Status: StatusUntested,
			Grade: "untested", CreatedAt: m.now(),
		},
		raw: parsed.String(),
	}
	m.mu.Lock()
	m.proxies[id] = item
	m.order = append(m.order, id)
	m.mu.Unlock()
	return item.Proxy, nil
}

// List returns proxies newest first.
func (m *Manager) List() []Proxy {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Proxy, 0, len(m.proxies))
	for _, id := range m.order {
		if item, ok := m.proxies[id]; ok {
			out = append(out, item.Proxy)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// Get returns one proxy.
func (m *Manager) Get(id string) (Proxy, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.proxies[id]
	if !ok {
		return Proxy{}, false
	}
	return item.Proxy, true
}

// Has reports whether a proxy exists.
func (m *Manager) Has(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.proxies[id]
	return ok
}

// Test probes one proxy and updates its IP quality.
func (m *Manager) Test(ctx context.Context, id string) (Proxy, error) {
	m.mu.Lock()
	item, ok := m.proxies[id]
	raw := ""
	if ok {
		raw = item.raw
	}
	m.mu.Unlock()
	if !ok {
		return Proxy{}, ErrNotFound
	}

	started := time.Now()
	probe, err := m.checker.Check(ctx, raw)
	latency := time.Since(started).Milliseconds()
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()
	item.Attempts++
	item.LastChecked = &now
	item.LatencyMs = latency
	if err != nil {
		item.LastError = err.Error()
		item.Status = StatusDown
		item.QualityScore = 0
		item.Grade = "poor"
		item.SuccessRate = round1(float64(item.Successes) / float64(item.Attempts) * 100)
		return item.Proxy, nil
	}
	item.Successes++
	item.IP = probe.IP
	item.Country = probe.Country
	item.City = probe.City
	item.Org = probe.Org
	item.LastError = ""
	item.SuccessRate = round1(float64(item.Successes) / float64(item.Attempts) * 100)
	item.QualityScore = qualityScore(latency, item.SuccessRate)
	item.Grade = grade(item.QualityScore)
	if item.QualityScore >= 75 {
		item.Status = StatusHealthy
	} else if item.QualityScore >= 40 {
		item.Status = StatusDegraded
	} else {
		item.Status = StatusDown
	}
	return item.Proxy, nil
}

// Delete removes a proxy from the pool.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.proxies[id]; !ok {
		return ErrNotFound
	}
	delete(m.proxies, id)
	order := m.order[:0]
	for _, existing := range m.order {
		if existing != id {
			order = append(order, existing)
		}
	}
	m.order = order
	return nil
}

// Summary aggregates the pool.
func (m *Manager) Summary() Summary {
	m.mu.Lock()
	defer m.mu.Unlock()
	summary := Summary{Total: len(m.proxies)}
	var total int
	for _, item := range m.proxies {
		switch item.Status {
		case StatusHealthy:
			summary.Healthy++
		case StatusDegraded:
			summary.Degraded++
		case StatusDown:
			summary.Down++
		default:
			summary.Untested++
		}
		total += item.QualityScore
	}
	if len(m.proxies) > 0 {
		summary.Average = round1(float64(total) / float64(len(m.proxies)))
	}
	return summary
}

func qualityScore(latencyMs int64, successRate float64) int {
	latencyScore := 100 - float64(latencyMs)/20
	if latencyScore < 0 {
		latencyScore = 0
	}
	score := 0.65*latencyScore + 0.35*successRate
	if latencyMs <= 150 {
		score += 5
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	return int(math.Round(score))
}

func grade(score int) string {
	switch {
	case score >= 85:
		return "excellent"
	case score >= 65:
		return "good"
	case score >= 40:
		return "fair"
	default:
		return "poor"
	}
}

func round1(value float64) float64 {
	return math.Round(value*10) / 10
}

func newID() string {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("prx_%d", time.Now().UnixNano())
	}
	return "prx_" + hex.EncodeToString(raw)
}

// HTTPChecker probes through an HTTP(S) or SOCKS5 proxy and reads IP metadata.
type HTTPChecker struct {
	URL     string
	Timeout time.Duration
}

// Check implements Checker.
func (c *HTTPChecker) Check(ctx context.Context, raw string) (Probe, error) {
	proxyURL, err := url.Parse(raw)
	if err != nil {
		return Probe{}, err
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
	switch strings.ToLower(proxyURL.Scheme) {
	case "http", "https":
		transport.Proxy = http.ProxyURL(proxyURL)
	case "socks5", "socks5h":
		dialer, err := socksDialer(proxyURL)
		if err != nil {
			return Probe{}, err
		}
		transport.DialContext = dialer
	default:
		return Probe{}, ErrInvalidProxy
	}
	client := &http.Client{Transport: transport, Timeout: timeout}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return Probe{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return Probe{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Probe{}, fmt.Errorf("proxy: ip info status %d", response.StatusCode)
	}
	var payload struct {
		IP      string `json:"ip"`
		Country string `json:"country"`
		City    string `json:"city"`
		Org     string `json:"org"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return Probe{}, err
	}
	if payload.IP == "" {
		return Probe{}, fmt.Errorf("proxy: ip info response has no ip")
	}
	return Probe{IP: payload.IP, Country: payload.Country, City: payload.City, Org: payload.Org}, nil
}

func socksDialer(proxyURL *url.URL) (func(context.Context, string, string) (net.Conn, error), error) {
	proxyAddr := proxyURL.Host
	if proxyURL.Port() == "" {
		proxyAddr = net.JoinHostPort(proxyURL.Hostname(), "1080")
	}
	var auth *socksAuth
	if proxyURL.User != nil {
		password, _ := proxyURL.User.Password()
		auth = &socksAuth{username: proxyURL.User.Username(), password: password}
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		return socks5Connect(ctx, proxyAddr, auth, address)
	}, nil
}

type socksAuth struct {
	username string
	password string
}

func socks5Connect(ctx context.Context, proxyAddr string, auth *socksAuth, target string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(10 * time.Second)
	_ = conn.SetDeadline(deadline)
	cleanup := func(err error) (net.Conn, error) {
		conn.Close()
		return nil, err
	}

	methods := []byte{0x00}
	if auth != nil {
		methods = []byte{0x00, 0x02}
	}
	if _, err := conn.Write(append([]byte{0x05, byte(len(methods))}, methods...)); err != nil {
		return cleanup(err)
	}
	response := make([]byte, 2)
	if _, err := io.ReadFull(conn, response); err != nil {
		return cleanup(err)
	}
	if response[0] != 0x05 {
		return cleanup(fmt.Errorf("proxy: bad socks version"))
	}
	switch response[1] {
	case 0x00:
	case 0x02:
		if auth == nil {
			return cleanup(fmt.Errorf("proxy: socks auth required"))
		}
		user := []byte(auth.username)
		pass := []byte(auth.password)
		request := append([]byte{0x01, byte(len(user))}, user...)
		request = append(request, byte(len(pass)))
		request = append(request, pass...)
		if _, err := conn.Write(request); err != nil {
			return cleanup(err)
		}
		if _, err := io.ReadFull(conn, response); err != nil {
			return cleanup(err)
		}
		if response[1] != 0x00 {
			return cleanup(fmt.Errorf("proxy: socks auth rejected"))
		}
	default:
		return cleanup(fmt.Errorf("proxy: no acceptable socks method"))
	}

	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return cleanup(err)
	}
	port, err := net.LookupPort("tcp", portText)
	if err != nil {
		return cleanup(err)
	}
	request := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
		request = append(request, 0x01)
		request = append(request, ip.To4()...)
	} else {
		if len(host) > 255 {
			return cleanup(fmt.Errorf("proxy: target host too long"))
		}
		request = append(request, 0x03, byte(len(host)))
		request = append(request, []byte(host)...)
	}
	portBytes := make([]byte, 2)
	binary.BigEndian.PutUint16(portBytes, uint16(port))
	request = append(request, portBytes...)
	if _, err := conn.Write(request); err != nil {
		return cleanup(err)
	}
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return cleanup(err)
	}
	if header[0] != 0x05 || header[1] != 0x00 {
		return cleanup(fmt.Errorf("proxy: socks connect rejected"))
	}
	reader := bufio.NewReader(conn)
	switch header[3] {
	case 0x01:
		if _, err := reader.Discard(4); err != nil {
			return cleanup(err)
		}
	case 0x03:
		length, err := reader.ReadByte()
		if err != nil {
			return cleanup(err)
		}
		if _, err := reader.Discard(int(length)); err != nil {
			return cleanup(err)
		}
	case 0x04:
		if _, err := reader.Discard(16); err != nil {
			return cleanup(err)
		}
	default:
		return cleanup(fmt.Errorf("proxy: unknown socks address type"))
	}
	if _, err := reader.Discard(2); err != nil {
		return cleanup(err)
	}
	_ = conn.SetDeadline(time.Time{})
	if reader.Buffered() > 0 {
		return &bufferedConn{Conn: conn, reader: reader}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(buffer []byte) (int, error) { return c.reader.Read(buffer) }
