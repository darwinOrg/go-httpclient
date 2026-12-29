package dghttp

import (
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type LBTransport struct {
	service string
	port    string
	scheme  string

	mu       sync.RWMutex
	backends []string
	idx      uint64
}

func NewLBTransport(service, port, scheme string, refreshDuration time.Duration) *LBTransport {
	if refreshDuration == 0 {
		refreshDuration = 30 * time.Second
	}
	t := &LBTransport{service: service, port: port, scheme: scheme}
	t.refresh()
	go t.refreshLoop(refreshDuration) // DNS 刷新间隔
	return t
}

func (t *LBTransport) refresh() {
	ips, err := net.LookupHost(t.service)
	if err != nil || len(ips) == 0 {
		return // 保留旧列表，避免解析抖动导致全挂
	}
	backends := make([]string, 0, len(ips))
	for _, ip := range ips {
		backends = append(backends, net.JoinHostPort(ip, t.port))
	}
	t.mu.Lock()
	t.backends = backends
	t.mu.Unlock()
}

func (t *LBTransport) refreshLoop(d time.Duration) {
	ticker := time.NewTicker(d)
	defer ticker.Stop()
	for range ticker.C {
		t.refresh()
	}
}

func (t *LBTransport) pick() string {
	t.mu.RLock()
	backends := t.backends
	t.mu.RUnlock()
	if len(backends) == 0 {
		return ""
	}
	i := atomic.AddUint64(&t.idx, 1) % uint64(len(backends))
	return backends[i]
}

func (t *LBTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := t.pick()
	if host == "" {
		return nil, errors.New("no available backend")
	}
	// 必须 clone URL，不能原地改，避免并发 race
	u := *req.URL
	u.Scheme = t.scheme
	u.Host = host
	req2 := req.Clone(req.Context())
	req2.URL = &u

	// Host 头保留原始服务名，便于服务端日志/路由识别
	req2.Header.Set("Host", t.service)
	return http.DefaultTransport.RoundTrip(req2)
}
