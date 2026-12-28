package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// slowCluster é um cluster em que cada pergunta sobre o pod da sandbox é respondida conforme o
// tempo desde que ela foi pedida. Não usa rede: com synctest, os minutos passam na hora.
type slowCluster struct {
	fake  *fakeKube
	start time.Time
	// pod é o estado dele, e events, os eventos; code diferente de zero é uma falha da API.
	pod    func(at time.Duration) (state map[string]any, code int)
	events func(at time.Duration) []map[string]any
	// hang faz a pergunta feita a partir daí ficar sem resposta.
	hang  time.Duration
	reads int              // quantas vezes os eventos do pod foram lidos
	set   []map[string]any // os eventos do StatefulSet
	// other são os eventos do segundo pod, e first, quanto se demorou a lê-los.
	other func(at time.Duration) []map[string]any
	first time.Duration
	born  time.Duration // quando o segundo apareceu
	// blind faz a leitura dos eventos falhar.
	blind bool
}

func (c *slowCluster) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	at, w := time.Since(c.start), httptest.NewRecorder()
	isPod := r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pods/ra-sbx-1-0")
	switch {
	case isPod && c.hang > 0 && at >= c.hang:
		<-r.Context().Done()
		return nil, r.Context().Err()
	case isPod:
		state, code := c.pod(at)
		if code != 0 {
			c.fake.reply(w, code, map[string]string{"message": "node-a7 em registry.example.com"})
			break
		}
		if c.other != nil && c.born == 0 && state["metadata"].(map[string]any)["uid"] == "uid-pod-2" {
			c.born, c.first = at, time.Hour
		}
		c.fake.reply(w, http.StatusOK, state)
	case strings.HasSuffix(r.URL.Path, "/events") && strings.Contains(r.URL.RawQuery, "uid-pod-2"):
		c.first = min(c.first, at-c.born)
		c.fake.reply(w, http.StatusOK, map[string]any{"items": []any{}})
	case strings.HasSuffix(r.URL.Path, "/events") && strings.Contains(r.URL.RawQuery, "uid-set"):
		c.fake.reply(w, http.StatusOK, map[string]any{"items": c.set})
	case strings.HasSuffix(r.URL.Path, "/events") && strings.Contains(r.URL.RawQuery, "uid-pod"):
		c.reads++
		if c.blind {
			c.fake.reply(w, http.StatusForbidden, map[string]string{"message": "não pode"})
			break
		}
		var items []map[string]any
		if c.events != nil {
			items = c.events(at)
		}
		c.fake.reply(w, http.StatusOK, map[string]any{"items": items})
	default:
		if r.Body == nil {
			r.Body = http.NoBody // é o que um servidor receberia
		}
		c.fake.ServeHTTP(w, r)
	}
	return w.Result(), nil
}

// Os estados por que um pod passa.
func podState(node string, conditions []any, containers ...any) map[string]any {
	return map[string]any{
		"metadata": map[string]any{"uid": "uid-pod"}, "spec": map[string]any{"nodeName": node},
		"status": map[string]any{"conditions": conditions, "containerStatuses": containers},
	}
}

func podCondition(kind, status, reason, message string) map[string]any {
	return map[string]any{"type": kind, "status": status, "reason": reason, "message": message}
}

func container(ready bool, state string, detail map[string]any) map[string]any {
	return map[string]any{"name": "agentd", "ready": ready, "state": map[string]any{state: detail}}
}

const rawNoRoom = "0/3 nodes are available: node-a7 had untolerated taint {acme: only}"

var (
	noNode     = podState("", []any{podCondition("PodScheduled", "False", "Unschedulable", rawNoRoom)})
	creating   = container(false, "waiting", map[string]any{"reason": "ContainerCreating"})
	attaching  = podState("node-a7", []any{podCondition("PodReadyToStartContainers", "False", "", "")}, creating)
	pullingPod = podState("node-a7", []any{podCondition("PodReadyToStartContainers", "True", "", "")}, creating)
	// pullingNoCondition é o de um cluster sem a condição PodReadyToStartContainers.
	pullingNoCondition = podState("node-a7", nil, creating)
	booting            = podState("node-a7", nil, container(false, "running", map[string]any{}))
	readyPod           = podState("node-a7", nil, container(true, "running", map[string]any{}))
)

// after mostra o último dos estados cuja hora já chegou.
func after(steps map[time.Duration]map[string]any) func(time.Duration) (map[string]any, int) {
	return func(at time.Duration) (map[string]any, int) {
		var last time.Duration
		for when := range steps {
			if when <= at {
				last = max(last, when)
			}
		}
		return steps[last], 0
	}
}

// since são os eventos cuja hora já chegou.
func since(list map[time.Duration]map[string]any) func(time.Duration) []map[string]any {
	return func(at time.Duration) (out []map[string]any) {
		for when, e := range list {
			if at >= when {
				out = append(out, e)
			}
		}
		return out
	}
}

func event(reason, message string) map[string]any {
	return map[string]any{"reason": reason, "message": message}
}

type started struct {
	err    error
	took   time.Duration
	stages []Stage
}

// startOn cria uma sandbox em c e diz como e quando a espera acabou.
func startOn(t *testing.T, c *slowCluster) started {
	t.Helper()
	return startSpec(t, c, kubeSpec)
}

func startSpec(t *testing.T, c *slowCluster, spec Spec) (out started) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		c.fake, c.start = &fakeKube{objects: map[string]map[string]any{}}, time.Now()
		k := NewKubernetes(KubernetesConfig{URL: "http://cluster.example.com", Namespace: "ns"}, &http.Client{Transport: c, Timeout: 30 * time.Second})
		ctx := WithStages(t.Context(), func(s Stage) { out.stages = append(out.stages, s) })
		_, out.err = k.Create(ctx, spec)
		out.took = time.Since(c.start)
	})
	return out
}

// checkLate confere o erro do prazo: diz a etapa e não leva nada do cluster nem do Go.
func checkLate(t *testing.T, name string, err error, stage Stage) {
	t.Helper()
	late, ok := errors.AsType[*StartTimeoutError](err)
	if !ok || late.Stage != stage || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%s: %#v", name, err)
		return
	}
	if !strings.Contains(err.Error(), stalled[stage]) || !strings.Contains(err.Error(), "Retomar tenta de novo") {
		t.Errorf("%s: sem o motivo e o que fazer: %v", name, err)
	}
	checkClean(t, name, err)
}

func checkClean(t *testing.T, name string, err error) {
	t.Helper()
	for _, raw := range []string{"context deadline", "/api/v1", "http", "node-a7", "acme", "registry.example.com", "pv-"} {
		if strings.Contains(err.Error(), raw) {
			t.Errorf("%s: o texto tem %q: %v", name, raw, err)
		}
	}
}

func TestPrazoVencidoNumaPerguntaDizOMotivo(t *testing.T) {
	got := startOn(t, &slowCluster{pod: after(map[time.Duration]map[string]any{0: noNode}), hang: 2*time.Minute + 50*time.Second})
	checkLate(t, "durante o GET", got.err, StageNode)
	// A última leitura tem um prazo próprio, curto.
	if got.took < DefaultStartTimeout || got.took > DefaultStartTimeout+10*time.Second {
		t.Errorf("a pergunta sem resposta não estica o prazo: %v", got.took)
	}
}

func TestSemNadaAndarFalhaNoPrazoComAEtapa(t *testing.T) {
	for name, c := range map[string]struct {
		pod    map[string]any
		events []map[string]any
		want   Stage
	}{
		"nó":                     {pod: noNode, want: StageNode},
		"disco não criado":       {pod: podState("", []any{podCondition("PodScheduled", "False", "Unschedulable", "pod has unbound immediate PersistentVolumeClaims")}), want: StageDisks},
		"imagem":                 {pod: pullingPod, want: StageImage},
		"imagem, sem a condição": {pod: podState("node-a7", nil, creating), events: []map[string]any{event("Pulling", `Pulling image "registry.example.com/x"`)}, want: StageImage},
		"ligando":                {pod: booting, want: StageStarting},
		"nada se sabe":           {pod: podState("", nil), want: StageUnknown},
	} {
		got := startOn(t, &slowCluster{pod: after(map[time.Duration]map[string]any{0: c.pod}), events: func(time.Duration) []map[string]any { return c.events }})
		checkLate(t, name, got.err, c.want)
		// O que se vê na primeira leitura conta como andar uma vez, já no começo.
		if got.took < DefaultStartTimeout || got.took > DefaultStartTimeout+time.Second {
			t.Errorf("%s: falhou em %v", name, got.took)
		}
	}
}

func TestSandboxQueAndaPassaDoPrazoELiga(t *testing.T) {
	c := &slowCluster{
		pod: after(map[time.Duration]map[string]any{
			0: noNode, 5 * time.Minute: attaching, 7*time.Minute + 30*time.Second: pullingPod, 10 * time.Minute: booting, 10*time.Minute + 5*time.Second: readyPod,
		}),
		events: func(at time.Duration) []map[string]any {
			list := []map[string]any{}
			if at >= 2*time.Minute+30*time.Second {
				list = append(list, event("TriggeredScaleUp", "pod triggered scale-up"))
			}
			return list
		},
	}
	got := startOn(t, c)
	if got.err != nil || got.took < 10*time.Minute {
		t.Fatalf("%v em %v", got.err, got.took)
	}
	if want := []Stage{StageNode, StageDisks, StageImage, StageStarting}; !slices.Equal(got.stages, want) {
		t.Errorf("etapas %v, esperado %v", got.stages, want)
	}
	if most := int(got.took/eventsEvery) + 1; c.reads > most {
		t.Errorf("os eventos foram lidos %d vezes em %v", c.reads, got.took)
	}
}

func TestSemPoderLerOsEventosNaoInsiste(t *testing.T) {
	c := &slowCluster{pod: after(map[time.Duration]map[string]any{0: attaching, time.Minute: readyPod}), blind: true}
	if got := startOn(t, c); got.err != nil || c.reads > int(got.took/eventsEvery)+1 {
		t.Errorf("%v: %d leituras em %v", got.err, c.reads, got.took)
	}
}

// Cada imagem que chega é um passo.
func TestCadaImagemContaComoAndar(t *testing.T) {
	c := &slowCluster{
		pod: after(map[time.Duration]map[string]any{0: pullingPod, 8 * time.Minute: readyPod}),
		events: since(map[time.Duration]map[string]any{
			2*time.Minute + 40*time.Second: event("Pulled", `Successfully pulled image "registry.example.com/x"`),
			5*time.Minute + 20*time.Second: event("Pulled", `Successfully pulled image "registry.example.com/y"`),
		}),
	}
	if got := startOn(t, c); got.err != nil {
		t.Errorf("%v em %v", got.err, got.took)
	}
}

// Cada um destes é o único passo entre o começo e o que vem depois do prazo sem nada andar.
func TestOutrosPassosQueContam(t *testing.T) {
	arriving := podState("", []any{podCondition("PodScheduled", "False", "Unschedulable", "0/4 nodes are available: 1 node(s) had untolerated taint {node.kubernetes.io/not-ready: }")})
	for name, c := range map[string]*slowCluster{
		"o nó novo que ainda não aceita pods": {pod: after(map[time.Duration]map[string]any{0: noNode, 2 * time.Minute: arriving, 4 * time.Minute: readyPod})},
		"o contêiner ligado":                  {pod: after(map[time.Duration]map[string]any{0: pullingPod, 2 * time.Minute: booting, 4 * time.Minute: readyPod})},
		// Os eventos são lidos de tempos em tempos: este só aparece na leitura antes de desistir.
		"o nó pedido no último instante": {
			pod:    after(map[time.Duration]map[string]any{0: noNode, 4 * time.Minute: readyPod}),
			events: since(map[time.Duration]map[string]any{2*time.Minute + 59*time.Second: event("TriggeredScaleUp", "pod triggered scale-up")}),
		},
	} {
		if got := startOn(t, c); got.err != nil {
			t.Errorf("%s: %v em %v", name, got.err, got.took)
		}
	}
}

// Conectar os discos pode levar minutos sem que nada apareça além de falhas repetidas.
func TestDiscoLentoLigaComOsPrazosPadrao(t *testing.T) {
	const slow = 6*time.Minute + 34*time.Second
	failing := func(time.Duration) []map[string]any {
		return []map[string]any{event("FailedAttachVolume", `AttachVolume.Attach failed for volume "pv-1": rpc error: DeadlineExceeded`)}
	}
	got := startOn(t, &slowCluster{pod: after(map[time.Duration]map[string]any{0: attaching, slow: pullingPod, slow + 2*time.Minute: readyPod}), events: failing})
	if got.err != nil || !slices.Equal(got.stages, []Stage{StageDisks, StageImage}) {
		t.Errorf("sem a conferência: %v em %v, %v", got.err, got.took, got.stages)
	}
	// Com ela, o contêiner do login espera pelos discos junto com os outros.
	c := &slowCluster{events: failing}
	c.pod = c.checked(func(at time.Duration) map[string]any {
		switch {
		case at < slow:
			return map[string]any{"state": map[string]any{"waiting": map[string]any{"reason": "PodInitializing"}}}
		case at < slow+20*time.Second:
			return map[string]any{"state": map[string]any{"running": map[string]any{}}}
		}
		return loginExit(0, "[]")
	}, slow+2*time.Minute)
	if got := startSpec(t, c, checkedSpec("")); got.err != nil || !slices.Equal(got.stages, []Stage{StageDisks, StageLogin, StageImage}) {
		t.Errorf("com a conferência: %v em %v, %v", got.err, got.took, got.stages)
	}
}

// Depois dos discos, volta a valer o prazo sem nada andar, contado dali.
func TestDepoisDosDiscosVoltaOPrazoSemNadaAndar(t *testing.T) {
	got := startOn(t, &slowCluster{pod: after(map[time.Duration]map[string]any{0: attaching, 6 * time.Minute: pullingPod})})
	checkLate(t, "imagem", got.err, StageImage)
	if want := 6*time.Minute + DefaultStartTimeout; got.took < want || got.took > want+time.Second {
		t.Errorf("falhou em %v, esperado %v", got.took, want)
	}
}

// O disco que não foi criado segura a escolha do nó, e não ganha o tempo de conectar.
func TestDiscoPresoAOutroNoEsperaMenos(t *testing.T) {
	held := event("FailedAttachVolume", `Multi-Attach error for volume "pv-1" Volume is already used by node node-b1`)
	events := map[time.Duration]map[string]any{time.Minute: held}
	got := startOn(t, &slowCluster{pod: after(map[time.Duration]map[string]any{0: attaching}), events: since(events)})
	if want := time.Minute + heldPatience; !errors.Is(got.err, errVolumeHeld) || got.took < want || got.took > want+eventsEvery+time.Second {
		t.Errorf("preso: %v em %v, esperado %v", got.err, got.took, want)
	}
	// O nó que caiu é solto à força, e o disco ainda precisa se conectar.
	freed := after(map[time.Duration]map[string]any{0: attaching, 8 * time.Minute: readyPod})
	if got := startOn(t, &slowCluster{pod: freed, events: since(events)}); got.err != nil {
		t.Errorf("solto à força: %v em %v", got.err, got.took)
	}
	// Solto, o que falta é só conectar os outros.
	events[5*time.Minute] = event("SuccessfulAttachVolume", `AttachVolume.Attach succeeded for volume "pv-1"`)
	others := after(map[time.Duration]map[string]any{0: attaching, 12 * time.Minute: readyPod})
	if got := startOn(t, &slowCluster{pod: others, events: since(events)}); got.err != nil {
		t.Errorf("depois de solto: %v em %v", got.err, got.took)
	}
}

// O pod que o cluster refez não herda o que se sabia do outro.
func TestPodRefeitoComecaDoZero(t *testing.T) {
	again := maps.Clone(attaching)
	again["metadata"] = map[string]any{"uid": "uid-pod-2"}
	c := &slowCluster{
		pod: after(map[time.Duration]map[string]any{0: pullingNoCondition, time.Minute + 3*time.Second: again, 9 * time.Minute: readyPod}),
		events: since(map[time.Duration]map[string]any{
			0: event("Pulling", `Pulling image "registry.example.com/x"`), time.Minute: event("FailedMount", "sem o disco"),
		}),
	}
	c.other = func(time.Duration) []map[string]any { return nil }
	if got := startOn(t, c); got.err != nil || !slices.Equal(got.stages, []Stage{StageImage, StageDisks}) {
		t.Errorf("%v em %v, %v", got.err, got.took, got.stages)
	}
	if c.first >= time.Second {
		t.Errorf("os eventos do novo só foram lidos %v depois", c.first)
	}
}

// O tempo conectando os discos de um pod não conta contra o que o cluster pôs no lugar.
func TestPodTrocadoEnquantoConectavaOsDiscos(t *testing.T) {
	second := func(pod map[string]any) map[string]any {
		pod = maps.Clone(pod)
		pod["metadata"] = map[string]any{"uid": "uid-pod-2"}
		return pod
	}
	for name, pods := range map[string]map[time.Duration]map[string]any{
		"no meio": {0: attaching, 5 * time.Minute: second(noNode), 7 * time.Minute: second(readyPod)},
		"depois, e o novo também demora": {
			0: attaching, 2 * time.Minute: pullingPod, 3 * time.Minute: second(attaching),
			9 * time.Minute: second(pullingPod), 11 * time.Minute: second(readyPod),
		},
	} {
		if got := startOn(t, &slowCluster{pod: after(pods)}); got.err != nil {
			t.Errorf("%s: %v em %v", name, got.err, got.took)
		}
	}
}

// O registro diz o que o cluster escreveu da etapa em que a espera parou.
func TestORegistroDizOQueSegurouAEtapa(t *testing.T) {
	var log strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	dated := func(at, reason, message string) map[string]any {
		return map[string]any{"reason": reason, "message": message, "lastTimestamp": at}
	}
	const uid = "uid-set-ra-sbx-1"
	quota := map[string]any{"reason": "FailedCreate", "message": "exceeded quota: acme", "involvedObject": map[string]any{"uid": uid}}
	for name, c := range map[string]struct {
		cluster *slowCluster
		want    string
	}{
		"disco, o último": {&slowCluster{pod: after(map[time.Duration]map[string]any{0: noNode, time.Minute: attaching}), events: func(time.Duration) []map[string]any {
			return []map[string]any{dated("2026-01-02T00:02:00Z", "FailedMount", "montagem recente"), dated("2026-01-02T00:01:00Z", "FailedAttachVolume", "conexão antiga")}
		}}, "montagem recente"},
		"nó":    {&slowCluster{pod: after(map[time.Duration]map[string]any{0: noNode})}, "untolerated taint"},
		"cota":  {&slowCluster{pod: func(time.Duration) (map[string]any, int) { return nil, http.StatusNotFound }, set: []map[string]any{quota}}, "exceeded quota: acme"},
		"outra": {&slowCluster{pod: after(map[time.Duration]map[string]any{0: noNode, time.Minute: pullingPod})}, `mensagem=""`},
	} {
		log.Reset()
		got := startOn(t, c.cluster)
		if got.err == nil || !strings.Contains(log.String(), c.want) || c.want != "untolerated taint" && strings.Contains(log.String(), "0/3 nodes") {
			t.Errorf("%s: %v: %s", name, got.err, log.String())
		}
	}
}

func TestOTetoValeMesmoComAlgoAndando(t *testing.T) {
	n := 0
	always := func(time.Duration) (list []map[string]any) {
		n++
		for i := range n {
			list = append(list, event("Pulled", `Successfully pulled image "x`+strings.Repeat("x", i)+`"`))
		}
		return list
	}
	for stage, c := range map[Stage]*slowCluster{
		StageImage: {pod: after(map[time.Duration]map[string]any{0: pullingPod}), events: always},
		StageDisks: {pod: after(map[time.Duration]map[string]any{0: attaching})},
	} {
		got := startOn(t, c)
		checkLate(t, "teto", got.err, stage)
		if got.took != DefaultStartLimit {
			t.Errorf("%s: parou em %v", stage, got.took)
		}
	}
}

// O pod que falha e recomeça repete os mesmos passos.
func TestCicloDeErroNaoGanhaTempo(t *testing.T) {
	c := &slowCluster{
		pod: func(at time.Duration) (map[string]any, int) {
			// Cai e volta antes de o cluster chamar de CrashLoopBackOff, também com outro pod.
			if int(at/(20*time.Second))%2 == 0 {
				return booting, 0
			}
			pod := podState("node-b1", nil, container(false, "terminated", map[string]any{"exitCode": 1}))
			pod["metadata"] = map[string]any{"uid": "uid-pod-2"}
			return pod, 0
		},
		events: func(at time.Duration) []map[string]any {
			return []map[string]any{event("Pulled", `Container image "registry.example.com/x" already present on machine`)}
		},
	}
	got := startOn(t, c)
	checkLate(t, "ciclo", got.err, StageStarting)
	if got.took > DefaultStartTimeout+time.Second {
		t.Errorf("ganhou tempo: %v", got.took)
	}
}

func TestOQueNaoSeResolveFalhaNaHoraSemTextoDoCluster(t *testing.T) {
	const raw = `Back-off pulling image "registry.example.com/x" on node-a7`
	for reason, want := range map[string]string{
		"ImagePullBackOff": "não conseguiu baixar a imagem", "ErrImagePull": "não conseguiu baixar a imagem",
		"CrashLoopBackOff": "liga e cai", "CreateContainerConfigError": "os registros dela",
	} {
		pod := podState("node-a7", nil, container(false, "waiting", map[string]any{"reason": reason, "message": raw}))
		got := startOn(t, &slowCluster{pod: after(map[time.Duration]map[string]any{0: pod})})
		if got.err == nil || !strings.Contains(got.err.Error(), want) || !strings.Contains(got.err.Error(), reason) || got.took > time.Second {
			t.Errorf("%s: %v em %v", reason, got.err, got.took)
			continue
		}
		checkClean(t, reason, got.err)
	}
}

func TestFalhaDaAPIDuranteAEspera(t *testing.T) {
	steps := after(map[time.Duration]map[string]any{0: attaching, time.Minute: readyPod})
	failing := func(code int, from, to time.Duration) *slowCluster {
		return &slowCluster{pod: func(at time.Duration) (map[string]any, int) {
			if at >= from && at < to {
				return nil, code
			}
			return steps(at)
		}}
	}
	for _, code := range []int{500, 503, 429} {
		if got := startOn(t, failing(code, 10*time.Second, 11*time.Second)); got.err != nil {
			t.Errorf("um %d isolado encerrou a criação: %v", code, got.err)
		}
	}
	if got := startOn(t, failing(500, 10*time.Second, time.Hour)); true {
		checkLate(t, "a API não voltou", got.err, StageDisks)
	}
	for _, code := range []int{403, 422} {
		if got := startOn(t, failing(code, 10*time.Second, time.Hour)); got.err == nil || got.took > 11*time.Second {
			t.Errorf("%d deveria falhar na hora: %v em %v", code, got.err, got.took)
		} else if checkClean(t, "recusa", got.err); !strings.Contains(got.err.Error(), "Quem administra") {
			t.Errorf("sem o que fazer: %v", got.err)
		}
	}
}

// checked é um pod com a conferência do login, que fica pronto em ready.
func (c *slowCluster) checked(login func(at time.Duration) map[string]any, ready time.Duration) func(time.Duration) (map[string]any, int) {
	return func(at time.Duration) (map[string]any, int) {
		var set struct {
			Spec struct {
				Template struct{ Metadata struct{ Annotations any } }
			}
		}
		raw, _ := json.Marshal(c.fake.objects["statefulsets/ra-sbx-1"])
		_ = json.Unmarshal(raw, &set)
		agent := container(false, "waiting", map[string]any{"reason": "PodInitializing"})
		if at >= ready {
			agent = container(true, "running", map[string]any{})
		}
		pod, check := podState("node-a7", nil, agent), login(at)
		check["name"] = loginCheckName
		pod["metadata"].(map[string]any)["annotations"] = set.Spec.Template.Metadata.Annotations
		pod["status"].(map[string]any)["initContainerStatuses"] = []any{check}
		return pod, 0
	}
}

// Com a conferência do login, o prazo sem nada andar é o de antes, e o fim dela é um passo.
func TestEtapaDaConferenciaDoLogin(t *testing.T) {
	c := &slowCluster{}
	c.pod = c.checked(func(at time.Duration) map[string]any {
		if at < 4*time.Minute {
			return map[string]any{"state": map[string]any{"running": map[string]any{}}}
		}
		return loginExit(0, "[]")
	}, time.Hour)
	got := startSpec(t, c, checkedSpec(""))
	checkLate(t, "login", got.err, StageImage)
	if !slices.Equal(got.stages, []Stage{StageLogin, StageImage}) {
		t.Errorf("etapas: %v", got.stages)
	}
	if want := 4*time.Minute + DefaultStartTimeout + loginsTimeout; got.took < want || got.took > want+time.Second {
		t.Errorf("falhou em %v, esperado %v", got.took, want)
	}
}

func TestEsperaCortadaNaoCulpaOCluster(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &slowCluster{fake: &fakeKube{objects: map[string]map[string]any{}}, start: time.Now(), pod: after(map[time.Duration]map[string]any{0: noNode})}
		k := NewKubernetes(KubernetesConfig{URL: "http://cluster.example.com", Namespace: "ns"}, &http.Client{Transport: c})
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Minute, cancel)
		_, err := k.Create(ctx, kubeSpec)
		if _, late := errors.AsType[*StartTimeoutError](err); late || !errors.Is(err, context.Canceled) {
			t.Errorf("%v", err)
		}
		checkClean(t, "cortada", err)
	})
}

// As outras esperas aguentam uma falha curta, mas não uma API que parou de responder.
func TestWaitForAguentaFalhaPassageira(t *testing.T) {
	broken := &unreachableError{http.MethodGet, "/api/v1/x", io.ErrUnexpectedEOF}
	synctest.Test(t, func(t *testing.T) {
		k, start, n := NewKubernetes(KubernetesConfig{}, nil), time.Now(), 0
		if err := k.waitFor(t.Context(), "x", func() (bool, error) {
			if n++; n%2 == 0 {
				return n > 400, nil
			}
			return false, broken
		}); err != nil || time.Since(start) < apiPatience {
			t.Errorf("falhas alternadas não somam: %v", err)
		}
		start = time.Now()
		if err := k.waitFor(t.Context(), "x", func() (bool, error) { return false, broken }); !errors.Is(err, io.ErrUnexpectedEOF) || time.Since(start) > apiPatience+time.Second {
			t.Errorf("a API parada deveria encerrar em %v: %v", apiPatience, err)
		}
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		err := k.waitFor(short, "o pod auxiliar", func() (bool, error) {
			<-short.Done()
			return false, &unreachableError{http.MethodGet, "/api/v1/x", short.Err()}
		})
		if !errors.Is(err, context.DeadlineExceeded) || err.Error() != "o prazo acabou esperando o pod auxiliar" {
			t.Errorf("%v", err)
		}
	})
}

func TestPrazoDeInicioContaAConferencia(t *testing.T) {
	budget := func(start, limit time.Duration) time.Duration {
		return NewKubernetes(KubernetesConfig{StartTimeout: start, StartLimit: limit}, nil).StartBudget()
	}
	if got, want := budget(0, 0), DefaultStartLimit+loginsTimeout; got != want {
		t.Errorf("a troca de sandbox confere num pod auxiliar: %v, esperado %v", got, want)
	}
	if got, want := budget(5*time.Minute, 30*time.Minute), 34*time.Minute; got != want {
		t.Errorf("%v, esperado %v", got, want)
	}
	k := NewKubernetes(KubernetesConfig{}, nil)
	k.slotPlaced = 3 * time.Minute
	if got, want := k.StartBudget(), slotVacated+3*time.Minute+slotUndone+DefaultStartLimit+loginWithdrawn; got != want {
		t.Errorf("criar pode perder uma vaga: %v, esperado %v", got, want)
	}
}
