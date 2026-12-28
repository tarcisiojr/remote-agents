package egress

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"remote-agents/internal/protocol"
)

// PolicySource é o control plane, que decide a allowlist a partir dos destinos
// da instalação e do que o administrador liberou ou desligou.
type PolicySource struct {
	// URL é a base do control plane (ex.: http://controlplane:8090).
	URL   string
	Token string
	// Base são os destinos da instalação (EGRESS_ALLOW).
	Base     []string
	Interval time.Duration
	Client   *http.Client
}

const (
	// leavingMisses é quantas consultas seguidas podem falhar em quem está encerrando. Sem
	// resposta, não se sabe se um destino foi desligado, e ali outro proxy já atende.
	leavingMisses = 3
	// farewellLimit é quanto a última consulta pode atrasar o fim.
	farewellLimit = 2 * time.Second
)

// FollowPolicy fecha tudo até a primeira resposta do control plane e devolve quem o consulta
// até ctx acabar. Se ele sair do ar, a última allowlist recebida continua valendo.
func (p *Proxy) FollowPolicy(src PolicySource) (follow func(ctx context.Context)) {
	p.policy.Store(&policy{pending: true})
	p.callers.Store(&callers{looked: p.LookedUp, ask: func(ctx context.Context, ip string) (caller protocol.EgressCaller, err error) {
		return caller, src.post(ctx, protocol.EgressCallerPath, protocol.EgressCallerQuery{IP: ip}, &caller)
	}})
	return func(ctx context.Context) { p.follow(ctx, src) }
}

func (p *Proxy) follow(ctx context.Context, src PolicySource) {
	wait := time.Duration(0)
	synced := false
	misses := 0 // seguidas, enquanto encerra
	for {
		select {
		case <-ctx.Done():
			p.farewell(ctx, src)
			return
		case <-time.After(wait):
		}
		err := p.syncOnce(ctx, src)
		if p.Synced != nil && ctx.Err() == nil {
			p.Synced(err)
		}
		if err == nil || !p.leaving.Load() {
			misses = 0
		} else if misses++; misses >= leavingMisses && ctx.Err() == nil {
			p.cutAll(CutNoPolicy)
		}
		switch {
		case err == nil:
			if !synced {
				p.Log.Info("egress: lista de rede recebida do control plane")
			}
			synced, wait = true, src.Interval
		case synced:
			p.Log.Warn("egress: falha ao consultar a lista de rede; mantendo a última", "erro", err)
			wait = src.Interval
		default:
			p.Log.Warn("egress: sem lista de rede ainda; nada passa até o control plane responder", "erro", err)
			wait = min(src.Interval, 2*time.Second)
		}
	}
}

// farewell envia as recusas que ainda não foram, ao fim de um encerramento.
func (p *Proxy) farewell(ctx context.Context, src PolicySource) {
	if !p.leaving.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), farewellLimit)
	defer cancel()
	if err := p.syncOnce(ctx, src); err != nil {
		p.Log.Warn("egress: as últimas recusas não chegaram ao control plane", "erro", err)
	}
}

func (p *Proxy) syncOnce(ctx context.Context, src PolicySource) error {
	blocked, sources := p.blocked.take(), p.sources.take()
	got, err := p.fetchPolicy(ctx, src, protocol.EgressSync{Base: src.Base, Blocked: blocked, Identifies: true, Sources: sources, Leaving: p.leaving.Load()})
	if err != nil {
		p.blocked.merge(blocked) // vão na próxima tentativa
		p.sources.add(sources...)
		return err
	}
	p.policy.Store(&policy{allow: parseHosts(got.Allow), narrowed: got.Narrowed})
	p.review(ctx)
	return nil
}

var (
	// errRefusedBody é a resposta de quem não entendeu o corpo.
	errRefusedBody = errors.New("o control plane recusou o corpo do pedido")
	// errBodyTooLarge é a de quem não o leu inteiro.
	errBodyTooLarge = errors.New("o control plane recusou o tamanho do pedido")
)

// fetchPolicy troca os bloqueios pela política. Durante uma atualização, o control plane
// pode ainda ser o anterior, que recusa os campos que não conhece: ele não tem listas por
// blueprint, e recebe só o que sempre recebeu.
func (p *Proxy) fetchPolicy(ctx context.Context, src PolicySource, body protocol.EgressSync) (protocol.EgressPolicy, error) {
	got, err := p.report(ctx, src, body)
	if errors.Is(err, errRefusedBody) && body.Leaving {
		body.Leaving = false // o anterior já pergunta de quem é cada conexão
		got, err = p.report(ctx, src, body)
	}
	if !errors.Is(err, errRefusedBody) {
		return got, err
	}
	old := protocol.EgressSync{Base: body.Base}
	for _, b := range body.Blocked {
		old.Blocked = append(old.Blocked, protocol.EgressBlock{Host: b.Host, Count: b.Count, LastAt: b.LastAt})
	}
	return p.report(ctx, src, old)
}

// report envia uma sincronia. As recusas são só informativas: se não couberem, elas se
// perdem, e a política chega.
func (p *Proxy) report(ctx context.Context, src PolicySource, body protocol.EgressSync) (got protocol.EgressPolicy, err error) {
	err = src.post(ctx, protocol.EgressPolicyPath, body, &got)
	if errors.Is(err, errBodyTooLarge) && len(body.Blocked) > 0 {
		p.Log.Warn("egress: recusas descartadas; não couberam na sincronia", "destinos", len(body.Blocked))
		body.Blocked = nil
		err = src.post(ctx, protocol.EgressPolicyPath, body, &got)
	}
	return got, err
}

// post fala com o control plane.
func (src PolicySource) post(ctx context.Context, path string, body, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(src.URL, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+src.Token)
	req.Header.Set("Content-Type", "application/json")
	client := src.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusBadRequest:
		return errRefusedBody
	case resp.StatusCode == http.StatusRequestEntityTooLarge:
		return errBodyTooLarge
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("control plane respondeu %s", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("resposta inválida do control plane: %w", err)
	}
	return nil
}
