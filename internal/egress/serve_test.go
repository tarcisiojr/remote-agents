package egress

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

// probed é o que o proxy responde a uma sonda.
func probed(p *Proxy, path string) int {
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code
}

func TestSoFicaProntoComALista(t *testing.T) {
	fake := &fakePolicy{fail: true}
	ts := httptest.NewServer(fake)
	defer ts.Close()
	p := New(ParseAllowlist("pypi.org"), quiet)
	if got := probed(p, ReadyPath); got != http.StatusOK {
		t.Errorf("sem control plane, a lista é a da partida: %d", got)
	}
	results := make(chan error)
	p.Synced = func(err error) {
		select {
		case results <- err:
		case <-t.Context().Done():
		}
	}
	p.AwaitPolicy()
	if p.allowlist().Allowed("pypi.org") {
		t.Error("nada passa antes da primeira lista")
	}
	go p.FollowPolicy(t.Context(), PolicySource{URL: ts.URL, Token: "segredo", Interval: time.Millisecond})
	expect := func(when string, failed bool, ready int) {
		t.Helper()
		for (<-results != nil) != failed { //nolint:revive // espera a consulta que já vê a mudança
		}
		if got := probed(p, ReadyPath); got != ready {
			t.Errorf("%s: %s respondeu %d", when, ReadyPath, got)
		}
		if got := probed(p, HealthPath); got != http.StatusOK {
			t.Errorf("%s: %s respondeu %d", when, HealthPath, got)
		}
	}
	expect("sem lista", true, http.StatusServiceUnavailable)
	fake.set(false, "pypi.org")
	expect("com lista", false, http.StatusOK)
	fake.set(true)
	expect("control plane fora depois da lista", true, http.StatusOK)
}

func TestPrazoDeEncerramento(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 0, "0": 0, "5m": 5 * time.Minute} {
		if got, err := ParseDrain(raw); err != nil || got != want {
			t.Errorf("%q: %v %v", raw, got, err)
		}
	}
	for _, raw := range []string{"300", "-1s", "logo"} {
		if _, err := ParseDrain(raw); err == nil {
			t.Errorf("%q deveria ser recusado", raw)
		}
	}
}

// serving é um proxy no ar, como em cmd/egress.
type serving struct {
	t       *testing.T
	addr    string
	stop    func()
	stopped chan error
}

func serveProxy(t *testing.T, p *Proxy, drain time.Duration) *serving {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	s := &serving{t: t, addr: ln.Addr().String(), stop: stop, stopped: make(chan error, 1)}
	go func() {
		s.stopped <- p.Serve(ctx, &http.Server{ReadHeaderTimeout: time.Minute}, ln, drain)
	}()
	return s
}

func (s *serving) dial() net.Conn {
	s.t.Helper()
	c, err := net.Dial("tcp", s.addr)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	return c
}

func (s *serving) tunnel(host string) net.Conn {
	s.t.Helper()
	raw := s.dial()
	fmt.Fprintf(raw, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", host, host)
	head := make([]byte, len("HTTP/1.1 200 Connection Established\r\n\r\n"))
	if _, err := io.ReadFull(raw, head); err != nil {
		s.t.Fatal(err)
	}
	c := tls.Client(raw, &tls.Config{ServerName: host, InsecureSkipVerify: true}) //nolint:gosec // certificado de teste
	if !says(c) {
		s.t.Fatalf("o túnel para %s não abriu", host)
	}
	return c
}

// refuses espera a porta fechar.
func (s *serving) refuses() {
	s.t.Helper()
	waitFor(s.t, func() bool {
		c, err := net.Dial("tcp", s.addr)
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	}, "a porta não fechou")
}

func (s *serving) running() bool {
	select {
	case err := <-s.stopped:
		s.stopped <- err
		return false
	default:
		return true
	}
}

func (s *serving) ended() {
	s.t.Helper()
	select {
	case err := <-s.stopped:
		if err != nil {
			s.t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		s.t.Fatal("o proxy não terminou")
	}
}

func TestEncerrarEsperaOTunelAberto(t *testing.T) {
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: []string{"a.example"}}}
	f := newFollower(t, cp, echo(t))
	s := serveProxy(t, f.Proxy, time.Hour)
	c := s.tunnel("a.example")
	s.stop()
	s.refuses()
	if !says(c) || !s.running() {
		t.Fatal("a conexão aberta foi cortada")
	}
	f.sync()
	if sent := cp.received[len(cp.received)-1]; sent["leaving"] != true {
		t.Errorf("o control plane precisa saber que este proxy está saindo: %v", sent)
	}
	_ = c.Close()
	s.ended()
}

func TestEncerrarEsperaODownload(t *testing.T) {
	more := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, strings.Repeat("começo", 20<<10)) // mais que os buffers do caminho
		w.(http.Flusher).Flush()
		<-more
		fmt.Fprint(w, "fim")
	}))
	defer slow.CloseClientConnections()
	f := newFollower(t, &controlPlane{policy: protocol.EgressPolicy{Allow: orgHosts}}, slow.Listener.Addr().String())
	s := serveProxy(t, f.Proxy, time.Hour)
	c := s.dial()
	fmt.Fprint(c, "GET http://pypi.org/x HTTP/1.1\r\nHost: pypi.org\r\n\r\n")
	if _, err := io.ReadFull(c, make([]byte, 12)); err != nil {
		t.Fatal(err)
	}
	s.stop()
	s.refuses()
	close(more)
	if rest, err := io.ReadAll(c); err != nil || !strings.Contains(string(rest), "fim") || !strings.HasSuffix(string(rest), "0\r\n\r\n") {
		t.Fatalf("o download não terminou: %d bytes, %v", len(rest), err)
	}
	s.ended()
}

func TestDestinoDesligadoDuranteOEncerramento(t *testing.T) {
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: []string{"a.example", "b.example"}}}
	f := newFollower(t, cp, echo(t))
	s := serveProxy(t, f.Proxy, time.Hour)
	off, on := s.tunnel("a.example"), s.tunnel("b.example")
	s.stop()
	s.refuses()
	cp.change(func() { cp.policy.Allow = []string{"b.example"} })
	f.sync()
	if says(off) {
		t.Error("o destino desligado continuou aberto")
	}
	if !says(on) || !s.running() {
		t.Error("a outra conexão deveria continuar")
	}
	if got := f.seen(&f.cuts); len(got) != 1 || got[0] != CutList {
		t.Errorf("cortes: %v", got)
	}
	_ = on.Close()
	s.ended()
}

func TestAcessoRevogadoDuranteOEncerramento(t *testing.T) {
	const me = "127.0.0.1"
	all := []string{"a.example"}
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: all, Narrowed: true}, callers: map[string]protocol.EgressCaller{me: sandboxCaller("sbx-a", all, nil, nil)}}
	f := newFollower(t, cp, echo(t))
	s := serveProxy(t, f.Proxy, time.Hour)
	c := s.tunnel("a.example")
	s.stop()
	s.refuses()
	cp.change(func() { delete(cp.callers, me) })
	f.sync()
	if says(c) {
		t.Error("a conexão de quem perdeu o acesso continuou aberta")
	}
	s.ended() // era a última
}

func TestEncerrarCortaDepoisDoPrazo(t *testing.T) {
	for _, drain := range []time.Duration{0, 50 * time.Millisecond} {
		f := newFollower(t, &controlPlane{policy: protocol.EgressPolicy{Allow: []string{"a.example"}}}, echo(t))
		s := serveProxy(t, f.Proxy, drain)
		c := s.tunnel("a.example")
		s.stop()
		s.ended()
		if says(c) {
			t.Errorf("prazo de %v: a conexão continuou aberta", drain)
		}
	}
}

func TestPortaQueFechaSozinhaEUmErro(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	if err := New(Allowlist{}, quiet).Serve(t.Context(), &http.Server{ReadHeaderTimeout: time.Minute}, ln, time.Hour); err == nil {
		t.Fatal("a falha da porta precisa aparecer")
	}
}

// Ao voltar o control plane a uma versão anterior, ele não conhece leaving.
func TestSaidaComControlPlaneAnterior(t *testing.T) {
	cp := &controlPlane{noLeave: true, policy: protocol.EgressPolicy{Allow: orgHosts, Narrowed: true}}
	f := newFollower(t, cp, internet(t))
	f.leaving.Store(true)
	f.sync()
	if sent := cp.received[len(cp.received)-1]; sent["identifies"] != true {
		t.Fatalf("sem dizer que pergunta de quem é a conexão, ele seria recusado: %v", sent)
	}
}
