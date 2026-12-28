package provider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultStartTimeout é quanto se espera uma sandbox sem nada andar.
	DefaultStartTimeout = 3 * time.Minute
	// DefaultStartLimit é quanto se espera ao todo, mesmo com algo andando.
	DefaultStartLimit = 15 * time.Minute
	// eventsEvery é de quanto em quanto tempo a espera lê os eventos do pod. O resto vem do
	// próprio pod, lido a cada consulta.
	eventsEvery = 10 * time.Second
	// apiPatience é por quanto tempo seguido a API do cluster pode falhar numa espera.
	apiPatience = time.Minute
)

// statusError é uma recusa da API do cluster.
type statusError struct {
	method, path, message string
	code                  int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("kubernetes %s %s: %d %s", e.method, e.path, e.code, e.message)
}

// unreachableError é o pedido que não teve resposta da API do cluster.
type unreachableError struct {
	method, path string
	err          error
}

func (e *unreachableError) Error() string {
	return fmt.Sprintf("kubernetes %s %s: %v", e.method, e.path, e.err)
}

func (e *unreachableError) Unwrap() error { return e.err }

// passing diz se perguntar de novo à API do cluster pode dar certo. Uma recusa, como 403 ou
// 422, não muda.
func passing(err error) bool {
	if status, ok := errors.AsType[*statusError](err); ok {
		return status.code >= 500 || status.code == http.StatusTooManyRequests || status.code == http.StatusRequestTimeout
	}
	_, lost := errors.AsType[*unreachableError](err)
	return lost
}

// waitFor repete check até ele terminar, falhar ou o contexto acabar. Uma falha passageira da
// API do cluster não encerra a espera.
func (k *Kubernetes) waitFor(ctx context.Context, what string, check func() (bool, error)) error {
	ticker := time.NewTicker(k.poll)
	defer ticker.Stop()
	var failing time.Time
	for {
		done, err := check()
		switch {
		case err == nil && done:
			return nil
		case err == nil:
			failing = time.Time{}
		case ctx.Err() != nil && passing(err): // o prazo cortou o pedido
			return &waitOverError{what, ctx.Err()}
		case !passing(err):
			return err
		case failing.IsZero():
			failing = time.Now()
		case time.Since(failing) >= k.apiPatience:
			return err
		}
		select {
		case <-ctx.Done():
			return &waitOverError{what, ctx.Err()}
		case <-ticker.C:
		}
	}
}

// startLook é a espera por uma sandbox ligar.
//
// Ela tem dois prazos: patience, sem nada andar, e o total, em limit. Andar é um fato visto no
// cluster pela primeira vez. Cada um conta uma vez só, e por isso um pod que falha e recomeça
// não ganha tempo.
type startLook struct {
	k        *Kubernetes
	ref      string
	born     birth
	patience time.Duration
	limit    time.Time
	moved    time.Time // quando algo andou
	seen     map[string]bool
	stage    Stage
	uid      string // o do pod
	pulling  bool   // o cluster já cuida das imagens
	read     time.Time
	detail   string // o que o cluster disse, só para o registro
}

// note guarda um fato; o que ainda não se tinha visto recomeça a contagem.
func (w *startLook) note(fact string) {
	if !w.seen[fact] {
		w.seen[fact], w.moved = true, time.Now()
	}
}

func (w *startLook) deadline() time.Time {
	if stalls := w.moved.Add(w.patience); stalls.Before(w.limit) {
		return stalls
	}
	return w.limit
}

// waitReady espera o pod; erros que não se resolvem sozinhos falham na hora.
//
// Com a conferência do login, só vale o pod que nasceu dela. O StatefulSet não troca sozinho um
// que está parado numa conferência antiga: por isso ele é apagado aqui.
func (k *Kubernetes) waitReady(ctx context.Context, ref string, born birth) error {
	now := time.Now()
	w := &startLook{k: k, ref: ref, born: born, patience: k.cfg.StartTimeout, limit: now.Add(k.cfg.StartLimit), moved: now, seen: map[string]bool{}}
	if born.check != nil {
		w.patience += k.loginCheck
	}
	ticker := time.NewTicker(k.poll)
	defer ticker.Stop()
	for {
		look, cancel := context.WithDeadline(ctx, w.deadline())
		ready, err := w.look(look)
		cut := look.Err() != nil
		cancel()
		switch {
		case err == nil && ready:
			return nil
		case err != nil && !passing(err):
			return err
		case err != nil && !cut:
			w.detail = err.Error()
		}
		if ctx.Err() == nil && !time.Now().Before(w.deadline()) {
			w.lastLook(ctx) // algo pode ter andado desde a última leitura dos eventos
		}
		if ctx.Err() != nil || !time.Now().Before(w.deadline()) {
			return w.late(ctx)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Until(w.deadline())):
		case <-ticker.C:
		}
	}
}

// look confere o pod uma vez.
func (w *startLook) look(ctx context.Context) (ready bool, err error) {
	k, path := w.k, w.k.core("pods", w.ref+"-0")
	var pod podStatus
	err = k.do(ctx, http.MethodGet, path, nil, &pod)
	if errors.Is(err, ErrNotFound) {
		return false, k.deniedNow(ctx, w.born)
	}
	if err != nil {
		return false, err
	}
	if pod.Metadata.DeletionTimestamp != "" {
		return false, nil // é o anterior, que ainda está saindo
	}
	if check := w.born.check; check != nil {
		if pod.Metadata.Annotations[loginCheckStamp] != check.stamp {
			err := k.do(ctx, http.MethodDelete, path, nil, nil)
			if errors.Is(err, ErrNotFound) {
				err = nil
			}
			return false, err
		}
		if err := pod.loginProblem(ctx); err != nil {
			return false, err
		}
	}
	if ready, err = pod.started(ctx); ready || err != nil {
		return ready, err
	}
	w.uid = pod.Metadata.UID
	w.follow(pod)
	if time.Since(w.read) >= k.eventsEvery {
		w.events(ctx)
	}
	if stage := pod.stage(w.pulling); stage != w.stage {
		w.stage = stage
		ReportStage(ctx, stage)
	}
	return false, nil
}

// started diz se todos os contêineres respondem, ou por que um deles não vai.
func (p podStatus) started(ctx context.Context) (ready bool, err error) {
	ready = len(p.Status.ContainerStatuses) > 0
	for _, c := range p.Status.ContainerStatuses {
		ready = ready && c.Ready
		if w := c.State.Waiting; w != nil && fatalWait(w.Reason) {
			return false, startRefusal(ctx, w.Reason, w.Message)
		}
	}
	return ready, nil
}

// startRefusal é o contêiner que não vai ligar. O motivo é um nome do Kubernetes; a mensagem,
// que cita imagens e pods, fica no registro.
func startRefusal(ctx context.Context, reason, message string) error {
	slog.WarnContext(ctx, "o cluster não conseguiu ligar um contêiner da sandbox", "motivo", reason, "mensagem", message)
	what := "quem administra precisa ver os registros dela no cluster"
	switch reason {
	case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull":
		what = "o cluster não conseguiu baixar a imagem dela. Quem administra precisa ver se a imagem existe e se o cluster tem acesso a ela"
	case "CrashLoopBackOff":
		what = "o ambiente dela liga e cai em seguida. Quem administra precisa ver os registros dela no cluster"
	}
	return fmt.Errorf("a sandbox não iniciou: %s (%s)", what, reason)
}

func (p podStatus) condition(kind string) (status, reason, message string) {
	for _, c := range p.Status.Conditions {
		if c.Type == kind {
			return c.Status, c.Reason, c.Message
		}
	}
	return "", "", ""
}

// unboundDisk diz se quem segura a escolha do nó é um disco que não foi criado.
func unboundDisk(message string) bool {
	return strings.Contains(message, "unbound") && strings.Contains(message, "PersistentVolumeClaim")
}

// follow anota o que o pod mostra que andou.
func (w *startLook) follow(p podStatus) {
	w.note("pod")
	if p.Spec.NodeName != "" {
		w.note("node")
	}
	if _, reason, message := p.condition("PodScheduled"); reason == "Unschedulable" {
		w.detail = message
		// Um nó novo aparece antes de aceitar pods.
		if strings.Contains(message, "node.kubernetes.io/not-ready") || strings.Contains(message, "uninitialized") {
			w.note("node arriving")
		}
	}
	if status, _, _ := p.condition("PodReadyToStartContainers"); status == "True" {
		w.note("disks")
	}
	if state, _ := p.loginState(); state.Terminated != nil {
		w.note("login")
	}
	for _, c := range p.Status.ContainerStatuses {
		if c.State.Running != nil {
			w.note("container " + c.Name)
		}
	}
}

// events anota o que só os eventos do pod mostram. Sem eles, vale o que o pod diz.
func (w *startLook) events(ctx context.Context) {
	var events struct {
		Items []struct{ Reason, Message string }
	}
	if w.uid == "" {
		return
	}
	w.read = time.Now() // também se falhar: a próxima leitura espera a vez dela
	if w.k.do(ctx, http.MethodGet, w.k.podEvents(w.uid), nil, &events) != nil {
		return
	}
	for _, e := range events.Items {
		switch e.Reason {
		case "TriggeredScaleUp", "Nominated": // cluster-autoscaler e Karpenter
			w.note("node requested")
		case "SuccessfulAttachVolume":
			w.note("volume " + quoted(e.Message))
		case "Pulling":
			w.pulling = true
		case "Pulled":
			w.pulling = true
			w.note("image " + quoted(e.Message))
		}
	}
}

func (k *Kubernetes) podEvents(uid string) string {
	return k.core("events", "") + "?fieldSelector=" + url.QueryEscape("involvedObject.uid="+uid)
}

// stage é o que falta ao pod. pulling diz que as imagens já estão sendo baixadas: só com isso se
// sabe que os discos estão prontos, nos clusters sem a condição PodReadyToStartContainers.
func (p podStatus) stage(pulling bool) Stage {
	if p.Spec.NodeName == "" {
		switch _, reason, message := p.condition("PodScheduled"); {
		case reason != "Unschedulable":
			return StageUnknown // o cluster ainda não olhou para ela
		case unboundDisk(message):
			return StageDisks
		}
		return StageNode
	}
	login, checks := p.loginState()
	if checks && login.Terminated == nil && login.Running != nil {
		return StageLogin
	}
	for _, c := range p.Status.ContainerStatuses {
		if c.State.Running != nil || c.State.Terminated != nil {
			return StageStarting
		}
	}
	if status, _, _ := p.condition("PodReadyToStartContainers"); status == "True" || pulling || login.Terminated != nil {
		return StageImage
	}
	return StageDisks
}

// lastLook lê os eventos antes de desistir, com um prazo próprio: o da espera acabou.
func (w *startLook) lastLook(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), eventsTimeout)
	defer cancel()
	w.events(ctx)
}

// late é o erro da espera que acabou.
func (w *startLook) late(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return &waitOverError{"a sandbox iniciar", ctx.Err()}
	}
	slog.WarnContext(ctx, "a sandbox não ligou a tempo", "sandbox", w.ref, "etapa", cmp.Or(string(w.stage), "desconhecida"), "mensagem", w.detail)
	return &StartTimeoutError{Stage: w.stage, reason: w.k.heldReason(ctx, w.ref+"-0", false)}
}
