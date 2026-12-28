package egress

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// DrainTimeoutEnv é quanto as conexões abertas têm para terminar quando o proxy para.
const DrainTimeoutEnv = "EGRESS_DRAIN_TIMEOUT"

// ParseDrain lê o prazo de DrainTimeoutEnv; vazio é zero, que corta na hora.
func ParseDrain(raw string) (time.Duration, error) {
	if raw == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s precisa ser uma duração, como 5m, ou 0 para cortar na hora", DrainTimeoutEnv)
	}
	return d, nil
}

// Serve atende em ln até ctx acabar. Então para de receber e dá até drain para as conexões
// abertas terminarem; as que sobrarem são cortadas. Enquanto isso, a política continua
// valendo para elas, se quem chamou mantiver FollowPolicy.
func (p *Proxy) Serve(ctx context.Context, srv *http.Server, ln net.Listener, drain time.Duration) error {
	srv.Handler = p
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	p.leaving.Store(true)
	limit, cancel := context.WithTimeout(context.WithoutCancel(ctx), drain)
	defer cancel()
	p.Log.Info("egress: encerrando; esperando as conexões abertas", "prazo", drain, "abertas", len(p.flows.all()))
	// Shutdown não conta os túneis: eles saem do servidor HTTP quando abrem.
	err := srv.Shutdown(limit)
	if err == nil {
		err = p.flows.wait(limit)
	}
	if err != nil {
		left := p.flows.all()
		p.Log.Warn("egress: conexões cortadas ao encerrar", "abertas", len(left))
		for _, f := range left {
			f.interrupt()
		}
		_ = srv.Close()
	}
	return nil
}
