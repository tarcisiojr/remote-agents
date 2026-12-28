package egress

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Variáveis de Exit.
const (
	LingerEnv       = "EGRESS_LINGER"
	DrainTimeoutEnv = "EGRESS_DRAIN_TIMEOUT"
)

// Exit é como o proxy para. Zero corta na hora.
type Exit struct {
	// Linger é por quanto tempo ele ainda recebe conexões, até quem as distribui saber que
	// ele está saindo.
	Linger time.Duration
	// Drain é quanto as conexões abertas têm, depois disso, para terminar.
	Drain time.Duration
}

// ParseExit lê as variáveis de Exit; vazia é zero.
func ParseExit(env func(string) string) (e Exit, err error) {
	for name, to := range map[string]*time.Duration{LingerEnv: &e.Linger, DrainTimeoutEnv: &e.Drain} {
		raw := env(name)
		if raw == "" {
			continue
		}
		if *to, err = time.ParseDuration(raw); err != nil || *to < 0 {
			return Exit{}, fmt.Errorf("%s precisa ser uma duração, como 5m, ou 0", name)
		}
	}
	return e, nil
}

// Serve atende em ln até ctx acabar, e então para como exit diz. As conexões que sobrarem são
// cortadas. Enquanto espera, a política continua valendo para elas, se quem chamou mantiver a
// consulta de FollowPolicy.
func (p *Proxy) Serve(ctx context.Context, srv *http.Server, ln net.Listener, exit Exit) error {
	srv.Handler = p
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	// Já aqui: enquanto ainda recebe, os destinos da instalação são os que o novo disser.
	// Resta o que ele tenha consultado entre o novo ficar pronto e este aviso: a próxima
	// consulta do novo, em segundos, o corrige.
	p.leaving.Store(true)
	select {
	case err := <-failed:
		return err
	case <-time.After(exit.Linger):
	}
	limit, cancel := context.WithTimeout(context.WithoutCancel(ctx), exit.Drain)
	defer cancel()
	p.Log.Info("egress: encerrando; esperando as conexões abertas", "prazo", exit.Drain, "abertas", len(p.flows.all()))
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
