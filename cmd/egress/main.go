// Comando egress: proxy de saída das sandboxes, com allowlist de domínios.
//
// Variáveis de ambiente:
//
//	EGRESS_ADDR        endereço de escuta (padrão ":3128")
//	EGRESS_ALLOW       domínios da instalação, separados por vírgula;
//	                   ".dominio.com" aceita também subdomínios (obrigatório)
//	EGRESS_ALLOWED_CIDRS  faixas da rede interna a que um destino liberado por
//	                   curinga também pode levar, separadas por vírgula; um
//	                   liberado pelo nome exato não precisa (padrão: nenhuma)
//	EGRESS_POLICY_URL  control plane (ex.: http://controlplane:8090). Com ela,
//	                   vale a lista de Configurações > Rede, que parte de
//	                   EGRESS_ALLOW; sem ela, só EGRESS_ALLOW
//	EGRESS_SCAN_ADDR   segunda porta, só para baixar a base de falhas das imagens;
//	                   vazio (padrão) desliga. Só quem a baixa deve alcançá-la
//	EGRESS_SCAN_ALLOW  domínios dessa porta (padrão: os do ghcr.io). Não entram na
//	                   lista das sandboxes, porque o ghcr.io também aceita envio
//	EGRESS_LINGER      por quanto tempo, ao parar, ele ainda recebe conexões (ex.:
//	                   5s), até o Kubernetes deixar de mandá-las; padrão: 0
//	EGRESS_DRAIN_TIMEOUT  quanto as conexões abertas têm, depois disso, para
//	                   terminar (ex.: 5m); 0 (padrão) corta na hora. As duas só
//	                   ajudam se outro proxy já atende, como numa troca no Kubernetes
//	RELAY_API_TOKEN    segredo para consultar o control plane
//	LOG_FORMAT         registros em text (padrão) ou json
//	LOG_LEVEL          debug, info (padrão), warn ou error
//	EGRESS_METRICS_ADDR  métricas do Prometheus em outra porta; vazio (padrão) desliga
//	METRICS_TOKEN      token exigido na porta das métricas; obrigatório se ela
//	                   escutar em todas as interfaces
package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"remote-agents/internal/egress"
	"remote-agents/internal/logging"
	"remote-agents/internal/metrics"
)

// version é definido no build via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log, err := logging.New(os.Stderr, os.Getenv)
	slog.SetDefault(log)
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		context.AfterFunc(ctx, stop) // um segundo sinal não espera as conexões
		err = process{env: os.Getenv, log: log, listen: net.Listen, every: 15 * time.Second}.run(ctx)
	}
	if err != nil {
		log.Error("egress encerrado", "erro", err)
		os.Exit(1)
	}
}

// process é o que o comando recebe de fora; os testes trocam.
type process struct {
	env    func(string) string
	log    *slog.Logger
	listen func(network, addr string) (net.Listener, error)
	every  time.Duration // de quanto em quanto tempo se busca a lista de rede
	dial   func(ctx context.Context, network, addr string) (net.Conn, error)
}

// run atende até ctx acabar e volta quando a última conexão termina, ou vence o prazo dela.
func (c process) run(ctx context.Context) error {
	raw := c.env("EGRESS_ALLOW")
	if raw == "" {
		return egress.ErrNoAllowlist
	}
	declared, err := egress.ParseRanges(c.env(egress.AllowedCIDRsEnv))
	if err != nil {
		return err
	}
	exit, err := egress.ParseExit(c.env)
	if err != nil {
		return err
	}
	build := func(allow string) *egress.Proxy {
		p := egress.New(egress.ParseAllowlist(allow), c.log)
		p.Declared, p.Dial = declared, c.dial
		return p
	}
	proxy := build(raw)
	reg := metrics.New("egress", version)
	measure(proxy, reg)
	// Vale até a última conexão terminar: enquanto isso, um destino desligado ainda a corta.
	working, done := context.WithCancel(context.WithoutCancel(ctx))
	defer done()
	var following, scanning sync.WaitGroup
	if url := c.env("EGRESS_POLICY_URL"); url != "" {
		token := c.env("RELAY_API_TOKEN")
		if token == "" {
			return errors.New("EGRESS_POLICY_URL exige RELAY_API_TOKEN")
		}
		const routine = "network_policy"
		routines := reg.Routines(routine)
		proxy.Synced = func(err error) { routines.Done(routine, err) }
		base := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
		follow := proxy.FollowPolicy(egress.PolicySource{URL: url, Token: token, Base: base, Interval: c.every,
			Client: &http.Client{Timeout: 10 * time.Second}})
		following.Go(func() { follow(working) })
	}
	if _, err := reg.Start(working, c.env("EGRESS_METRICS_ADDR"), c.env(metrics.TokenEnv), c.log); err != nil {
		return err
	}
	serve := func(addr string, p *egress.Proxy) error {
		ln, err := c.listen("tcp", addr)
		if err != nil {
			return err
		}
		c.log.Info("egress ouvindo", "endereco", addr)
		srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, ErrorLog: logging.ServerErrors(c.log)}
		return p.Serve(ctx, srv, ln, exit)
	}
	if scanAddr := c.env("EGRESS_SCAN_ADDR"); scanAddr != "" {
		// Lista fixa: a de Configurações > Rede é das sandboxes.
		scan := build(cmp.Or(c.env("EGRESS_SCAN_ALLOW"), egress.DefaultScanHosts))
		scanning.Go(func() {
			// Sem ela, só a base de falhas envelhece: as sandboxes não podem ficar sem rede.
			if err := serve(scanAddr, scan); err != nil {
				c.log.Error("a porta da base de falhas não abriu", "endereco", scanAddr, "erro", err)
			}
		})
	}
	if err := serve(cmp.Or(c.env("EGRESS_ADDR"), ":3128"), proxy); err != nil {
		return err
	}
	scanning.Wait()
	done()
	following.Wait() // a última consulta leva as recusas que faltam
	return nil
}

// measure liga o proxy às métricas.
func measure(proxy *egress.Proxy, reg *metrics.Registry) {
	decisions := reg.Counter("egress_connections_total", "Pedidos de saída das sandboxes, por decisão.",
		metrics.Label{Name: "decision", Values: egress.Decisions})
	proxy.Decided = func(decision string) { decisions.Inc(decision) }
	lookups := reg.Counter("egress_caller_lookups_total", "Perguntas ao control plane sobre de quem é uma conexão, por resultado.",
		metrics.Label{Name: "result", Values: egress.Lookups})
	proxy.LookedUp = func(result string) { lookups.Inc(result) }
	cuts := reg.Counter("egress_tunnels_closed_total", "Conexões abertas que o proxy cortou, por motivo.",
		metrics.Label{Name: "reason", Values: egress.Cuts})
	proxy.Cut = func(reason string) { cuts.Inc(reason) }
}
