package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

// platform finge o control plane.
type platform struct {
	mu       sync.Mutex
	allow    []string // nil: fora do ar
	received []protocol.EgressSync
}

func (f *platform) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path != protocol.EgressPolicyPath {
		_ = json.NewEncoder(w).Encode(protocol.EgressCaller{Kind: protocol.CallerUnknown})
		return
	}
	var in protocol.EgressSync
	_ = json.NewDecoder(r.Body).Decode(&in)
	f.received = append(f.received, in)
	if f.allow == nil {
		http.Error(w, "fora", http.StatusServiceUnavailable)
		return
	}
	_ = json.NewEncoder(w).Encode(protocol.EgressPolicy{Allow: f.allow})
}

func (f *platform) set(allow ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allow = allow
}

func (f *platform) got(ok func(protocol.EgressSync) bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, in := range f.received {
		if ok(in) {
			return true
		}
	}
	return false
}

// command é o comando no ar, com as duas portas e uma internet que devolve o que recebe.
type command struct {
	t          *testing.T
	main, scan string
	stop       func()
	ended      chan error
}

func start(t *testing.T, plane *platform, every time.Duration) *command {
	t.Helper()
	cp := httptest.NewServer(plane)
	t.Cleanup(cp.Close)
	target := echo(t)
	env := map[string]string{
		"EGRESS_ADDR": "main", "EGRESS_SCAN_ADDR": "scan", "EGRESS_SCAN_ALLOW": "base.example",
		"EGRESS_ALLOW": "a.example,b.example", "EGRESS_POLICY_URL": cp.URL, "RELAY_API_TOKEN": "segredo", "EGRESS_DRAIN_TIMEOUT": "1h",
	}
	opened := map[string]chan string{"main": make(chan string, 1), "scan": make(chan string, 1)}
	ctx, stop := context.WithCancel(t.Context())
	c := &command{t: t, stop: stop, ended: make(chan error, 1)}
	p := process{env: func(name string) string { return env[name] }, log: slog.New(slog.DiscardHandler), every: every,
		listen: func(network, addr string) (net.Listener, error) {
			ln, err := net.Listen(network, "127.0.0.1:0")
			if err == nil {
				opened[addr] <- ln.Addr().String()
			}
			return ln, err
		},
		dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, target)
		}}
	go func() { c.ended <- p.run(ctx) }()
	c.main, c.scan = <-opened["main"], <-opened["scan"]
	return c
}

func echo(t *testing.T) string {
	t.Helper()
	donor := httptest.NewTLSServer(nil)
	cert := donor.TLS.Certificates
	donor.Close()
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: cert}) //nolint:gosec // certificado de teste
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	return l.Addr().String()
}

// connect pede o destino ao proxy; sem 200, a conexão é nil.
func (c *command) connect(proxy, host string) (net.Conn, string) {
	c.t.Helper()
	raw, err := net.Dial("tcp", proxy)
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { _ = raw.Close() })
	_ = raw.SetDeadline(time.Now().Add(15 * time.Second))
	fmt.Fprintf(raw, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", host, host)
	head := make([]byte, len("HTTP/1.1 200 Connection Established\r\n\r\n"))
	if _, err := io.ReadFull(raw, head); err != nil {
		c.t.Fatal(err)
	}
	code := string(head[9:12])
	if code != "200" {
		return nil, code
	}
	return tls.Client(raw, &tls.Config{ServerName: host, InsecureSkipVerify: true}), code //nolint:gosec // certificado de teste
}

func (c *command) tunnel(proxy, host string) net.Conn {
	c.t.Helper()
	conn, code := c.connect(proxy, host)
	if conn == nil || !says(conn) {
		c.t.Fatalf("o túnel para %s não abriu: %s", host, code)
	}
	return conn
}

func says(c net.Conn) bool {
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, "oi\n"); err != nil {
		return false
	}
	_, err := io.ReadFull(c, make([]byte, 3))
	return err == nil
}

func (c *command) ready() bool {
	resp, err := http.Get("http://" + c.main + "/readyz")
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (c *command) finish() {
	c.t.Helper()
	select {
	case err := <-c.ended:
		if err != nil {
			c.t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		c.t.Fatal("o comando não terminou")
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("esperando: " + what)
		}
	}
}

func TestNadaPassaAntesDaLista(t *testing.T) {
	plane := &platform{}
	c := start(t, plane, 20*time.Millisecond)
	eventually(t, "a primeira consulta", func() bool { return plane.got(func(protocol.EgressSync) bool { return true }) })
	if _, code := c.connect(c.main, "a.example"); code != "403" || c.ready() {
		t.Fatalf("valeu a lista da instalação: %s", code)
	}
	plane.set("a.example")
	eventually(t, "a lista", c.ready)
	c.tunnel(c.main, "a.example")
}

func TestEncerraDepoisDaUltimaConexao(t *testing.T) {
	plane := &platform{allow: []string{"a.example", "b.example"}}
	c := start(t, plane, 20*time.Millisecond)
	eventually(t, "a lista", c.ready)
	off, on, base := c.tunnel(c.main, "a.example"), c.tunnel(c.main, "b.example"), c.tunnel(c.scan, "base.example")
	c.stop()
	eventually(t, "o aviso de que sai", func() bool { return plane.got(func(in protocol.EgressSync) bool { return in.Leaving }) })
	if !says(off) || !says(on) || !says(base) {
		t.Fatal("uma conexão aberta foi cortada")
	}
	plane.set("b.example")
	eventually(t, "o corte do destino desligado", func() bool { return !says(off) })
	if !says(on) {
		t.Fatal("a outra conexão deveria continuar")
	}
	_ = on.Close()
	select {
	case err := <-c.ended:
		t.Fatalf("terminou com a base de falhas pela metade: %v", err)
	case <-time.After(time.Second):
	}
	if !says(base) {
		t.Fatal("a conexão da base de falhas foi cortada")
	}
	_ = base.Close()
	c.finish()
}

func TestEsperaAsUltimasRecusas(t *testing.T) {
	plane := &platform{allow: []string{"a.example"}}
	c := start(t, plane, time.Hour)
	eventually(t, "a lista", c.ready)
	if _, code := c.connect(c.main, "evil.example"); code != "403" {
		t.Fatal(code)
	}
	c.stop()
	c.finish()
	if !plane.got(func(in protocol.EgressSync) bool { return len(in.Blocked) == 1 && in.Leaving }) {
		t.Fatal("a recusa se perdeu")
	}
}

func TestConfiguracaoInvalida(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"sem destinos":    {},
		"faixa":           {"EGRESS_ALLOW": "a.example", "EGRESS_ALLOWED_CIDRS": "nada"},
		"prazo":           {"EGRESS_ALLOW": "a.example", "EGRESS_DRAIN_TIMEOUT": "300"},
		"sem token":       {"EGRESS_ALLOW": "a.example", "EGRESS_POLICY_URL": "http://127.0.0.1:1"},
		"métricas":        {"EGRESS_ALLOW": "a.example", "EGRESS_METRICS_ADDR": "0.0.0.0:0"},
		"porta principal": {"EGRESS_ALLOW": "a.example"},
	} {
		p := process{env: func(k string) string { return env[k] }, log: slog.New(slog.DiscardHandler), every: time.Hour,
			listen: func(string, string) (net.Listener, error) { return nil, net.ErrClosed }}
		if err := p.run(t.Context()); err == nil {
			t.Errorf("%s: deveria recusar", name)
		}
	}
}
