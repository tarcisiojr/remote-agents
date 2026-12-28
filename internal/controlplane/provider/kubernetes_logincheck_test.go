package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

const (
	refusedLogin = `[{"agent":"claude","account":"CONTA-B"}]`
	knownLogins  = `{"claude":{"accounts":["CONTA-A"],"known":true}}`
	ref1         = "ra-sbx-1"
)

func checkedSpec(node string) Spec {
	spec := kubeSpec
	spec.Image, spec.SlotNode = "do-blueprint", node
	spec.LoginCheck = &LoginCheck{Image: "da-plataforma", Known: knownLogins}
	return spec
}

// setupChecked devolve prazos curtos: nenhum destes testes depende deles, só as falhas.
func setupChecked(t *testing.T) (*Kubernetes, *fakeKube) {
	t.Helper()
	k, fake := setupSlots(t)
	k.loginCheck = 0
	return k, fake
}

func initOf(t *testing.T, fake *fakeKube) map[string]any {
	t.Helper()
	list, _ := fake.objects["statefulsets/"+ref1]["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["initContainers"].([]any)
	if len(list) != 1 {
		t.Fatalf("a conferência: %v", list)
	}
	return list[0].(map[string]any)
}

func TestConferenciaDoLoginNoPod(t *testing.T) {
	k, fake := setupChecked(t)
	ctx := context.Background()
	spec := checkedSpec("")
	spec.Browser = "navegador"
	if ref, err := k.Create(ctx, spec); err != nil || ref != ref1 {
		t.Fatalf("%q %v", ref, err)
	}
	if slices.Contains(fake.calls, "POST pods") {
		t.Errorf("nenhum pod auxiliar: %v", fake.calls)
	}
	raw, _ := json.Marshal(initOf(t, fake))
	check := string(raw)
	for _, want := range []string{
		`"image":"da-plataforma"`, `"name":"login"`, `"volumeMounts":[{"mountPath":"/from","name":"login","readOnly":true}]`,
		`"env":[{"name":"AGENTD_KNOWN_LOGINS","valueFrom":{"secretKeyRef":{"key":"known","name":"ra-sbx-1-login"}}}]`,
		`"allowPrivilegeEscalation":false`, `"drop":["ALL"]`,
	} {
		if !strings.Contains(check, want) {
			t.Errorf("faltou %s em %s", want, check)
		}
	}
	if strings.Contains(check, "envFrom") || strings.Contains(check, "do-blueprint") || strings.Contains(check, "restartPolicy") {
		t.Errorf("nem o ambiente, nem a imagem do blueprint: %s", check)
	}
	if set := fake.raw("statefulsets/" + ref1); strings.Contains(set, "CONTA-A") {
		t.Errorf("as contas não podem estar na definição: %s", set)
	}
	agent, _ := json.Marshal(fake.objects["statefulsets/"+ref1]["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"])
	if strings.Contains(string(agent), "-login\"") || strings.Contains(fake.raw("secrets/"+ref1), "CONTA-A") || !strings.Contains(fake.raw("secrets/ra-sbx-1-login"), "CONTA-A") {
		t.Errorf("o agente não recebe a lista: %s", agent)
	}
	if logins, checked, err := k.CheckedLogins(ctx, ref1); err != nil || !checked || len(logins) != 0 {
		t.Errorf("o que foi lido: %v %v %v", logins, checked, err)
	}

	// Parada, ela não fica com a conferência: uma versão anterior não saberia trocar a lista.
	if err := k.Stop(ctx, ref1); err != nil {
		t.Fatal(err)
	}
	if set := fake.raw("statefulsets/" + ref1); strings.Contains(set, "initContainers") || fake.has("secrets/ra-sbx-1-login") {
		t.Errorf("sobrou a conferência: %s", set)
	}
	newer := LoginCheck{Image: "da-plataforma:2", Known: `{"claude":{}}`}
	if err := k.StartChecked(ctx, ref1, Size{}, newer); err != nil {
		t.Fatal(err)
	}
	if initOf(t, fake)["image"] != "da-plataforma:2" || strings.Contains(fake.raw("secrets/ra-sbx-1-login"), "CONTA-A") {
		t.Errorf("religar usa a imagem e a lista de agora: %v", fake.raw("secrets/ra-sbx-1-login"))
	}
	// Com a regra desligada, a de antes sai.
	if err := k.Start(ctx, ref1, Size{}); err != nil {
		t.Fatal(err)
	}
	if _, checked, err := k.CheckedLogins(ctx, ref1); checked || err != nil || fake.has("secrets/ra-sbx-1-login") {
		t.Errorf("sem a regra: %v %v", checked, err)
	}
	if err := errors.Join(k.StartChecked(ctx, ref1, Size{}, newer), k.Delete(ctx, ref1)); err != nil || fake.has("secrets/ra-sbx-1-login") {
		t.Errorf("apagar leva a lista: %v", err)
	}
}

func TestSandboxSemVolumeDeLoginNaoEConferida(t *testing.T) {
	k, fake := setupChecked(t)
	ctx := context.Background()
	spec := checkedSpec("")
	spec.LoginVolume = ""
	fake.login = loginExit(1, "")
	if _, err := k.Create(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if err := k.StartChecked(ctx, ref1, Size{}, *spec.LoginCheck); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fake.raw("statefulsets/"+ref1), "initContainers") || fake.has("secrets/ra-sbx-1-login") {
		t.Error("não há o que conferir")
	}
}

// endings são os fins da conferência que não deixam o agente ligar.
var endings = map[string]struct {
	login   map[string]any
	refused bool
}{
	"recusada": {loginExit(protocol.LoginRefusedExit, refusedLogin), true},
	"recusada, e o cluster já a repete": {map[string]any{
		"state":     map[string]any{"waiting": map[string]any{"reason": "CrashLoopBackOff"}},
		"lastState": loginExit(protocol.LoginRefusedExit, refusedLogin)["state"],
	}, true},
	"recusada sem dizer o quê":  {loginExit(protocol.LoginRefusedExit, ""), false},
	"recusada, texto cortado":   {loginExit(protocol.LoginRefusedExit, refusedLogin[:30]), false},
	"não conseguiu ler":         {loginExit(1, ""), false},
	"leu, mas falhou":           {loginExit(1, refusedLogin), false},
	"morta pelo cluster":        {loginExit(137, ""), false},
	"a imagem não existe":       {map[string]any{"state": map[string]any{"waiting": map[string]any{"reason": "ErrImagePull", "message": "não achou"}}}, false},
	"a lista de contas não foi": {map[string]any{"state": map[string]any{"waiting": map[string]any{"reason": "CreateContainerConfigError"}}}, false},
}

func checkEnding(t *testing.T, name string, refused bool, err error) {
	t.Helper()
	got, ok := errors.AsType[*LoginRefusedError](err)
	if ok != refused || errors.Is(err, ErrLoginUnread) == refused || errors.Is(err, ErrSlotMissed) {
		t.Errorf("%s: %v", name, err)
	}
	if ok && (len(got.Logins) != 1 || got.Logins[0].Account != "CONTA-B") {
		t.Errorf("%s: quem decide recebe o que foi lido: %+v", name, got.Logins)
	}
	if err != nil && strings.Contains(err.Error(), "CONTA-") {
		t.Errorf("%s: o erro diz a conta: %v", name, err)
	}
}

// O pod não fica reiniciando, e a sandbox fica parada: o workspace pode já ter a cópia do
// blueprint, e copiar de novo por cima falha nos arquivos só de leitura do git.
func TestConferenciaQueNaoAprovaAoCriar(t *testing.T) {
	ctx := context.Background()
	for name, c := range endings {
		for where, spec := range map[string]Spec{"comum": checkedSpec(""), "vaga": checkedSpec("no-1"), "blueprint com workspace": withTemplate(checkedSpec(""))} {
			k, fake := setupChecked(t)
			if where == "vaga" {
				fake.slotNode, fake.node = "no-1", "no-1"
				if err := k.PrepareSlot(ctx, slotSpec); err != nil {
					t.Fatal(err)
				}
			}
			copies := func() (n int) {
				for _, call := range fake.calls {
					if call == "POST pods" {
						n++
					}
				}
				return n
			}
			if err := k.ensureClaim(ctx, "modelo", "1Gi", nil); err != nil {
				t.Fatal(err)
			}
			fake.login = c.login
			before := copies()
			ref, err := k.Create(ctx, spec)
			checkEnding(t, name+", "+where, c.refused, err)
			stopped, stopErr := k.Stopped(ctx, ref1)
			if ref != ref1 || !stopped || stopErr != nil || fake.has("pods/ra-sbx-1-0") || !fake.has("secrets/ra-sbx-1") || fake.has("secrets/ra-sbx-1-login") {
				t.Errorf("%s, %s: ela deveria ficar parada, com o ambiente e sem a lista: %q %v", name, where, ref, stopErr)
			}
			if fake.has("pods/" + slotPod("sbx-1", slotDisk)) {
				t.Errorf("%s, %s: o disco da vaga ficou preso", name, where)
			}
			claim, env := fake.raw("persistentvolumeclaims/ra-ws-sbx-1"), fake.raw("secrets/ra-sbx-1")
			fake.set(func() { fake.login = nil })
			if err := k.StartChecked(ctx, ref, Size{}, *checkedSpec("").LoginCheck); err != nil {
				t.Errorf("%s, %s: retomar: %v", name, where, err)
			}
			want := 0
			if where == "blueprint com workspace" {
				want = 1
			}
			if copies()-before != want || claim == "null" || claim != fake.raw("persistentvolumeclaims/ra-ws-sbx-1") || env != fake.raw("secrets/ra-sbx-1") {
				t.Errorf("%s, %s: os mesmos disco e ambiente, com %d cópia: %v", name, where, want, fake.calls)
			}
			if err := k.Delete(ctx, ref); err != nil || fake.has("statefulsets/"+ref1) || fake.has("secrets/ra-sbx-1") || fake.has("secrets/ra-sbx-1-login") {
				t.Errorf("%s, %s: apagar leva tudo: %v", name, where, err)
			}
		}
	}
}

func withTemplate(spec Spec) Spec {
	spec.TemplateVolume, spec.HelperImage = "modelo", "auxiliar"
	return spec
}

// Uma queda não deixou guardar a referência, e a pessoa retoma: quem está lá também é conferido.
func TestSandboxQueJaExistiaNaVagaEConferida(t *testing.T) {
	ctx := context.Background()
	k, fake := setupChecked(t)
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
	fake.set(func() { fake.login = loginExit(protocol.LoginRefusedExit, refusedLogin) })
	ref, err := k.Create(ctx, checkedSpec("no-1"))
	if checkEnding(t, "na vaga", true, err); ref != ref1 {
		t.Errorf("%q", ref)
	}
}

func TestVagaPerdidaNaoDeixaAsContas(t *testing.T) {
	k, fake := setupChecked(t)
	fake.slotNode, fake.node = "no-1", "no-2"
	if err := k.PrepareSlot(context.Background(), slotSpec); err != nil {
		t.Fatal(err)
	}
	if ref, err := k.Create(context.Background(), checkedSpec("no-1")); !errors.Is(err, ErrSlotMissed) || ref != "" || fake.has("secrets/ra-sbx-1-login") {
		t.Errorf("%q %v", ref, err)
	}
}

// A vaga não espera o prazo dela por um pod que a política nega: o caminho comum diz o motivo.
func TestPodNegadoNumaVagaFalhaNaHora(t *testing.T) {
	k, fake := setupChecked(t)
	k.slotPlaced = 20 * time.Second
	fake.slotNode, fake.node = "no-1", "no-1"
	if err := k.PrepareSlot(context.Background(), slotSpec); err != nil {
		t.Fatal(err)
	}
	fake.denied = `pods "ra-sbx-1-0" is forbidden: ValidatingAdmissionPolicy 'x' denied request: não aceito`
	start := time.Now()
	_, err := k.Create(context.Background(), checkedSpec("no-1"))
	if took := time.Since(start); !errors.Is(err, ErrSlotMissed) || took > 10*time.Second {
		t.Errorf("em %v: %v", took, err)
	}
}

// O prazo da operação acabou, e a recusada ainda precisa sair.
func TestDesligarARecusadaNaoDependeDoPrazo(t *testing.T) {
	k, fake := setupChecked(t)
	if _, err := k.Create(context.Background(), checkedSpec("")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := k.Withdraw(ctx, ref1); err != nil || fake.has("pods/ra-sbx-1-0") {
		t.Errorf("%v", err)
	}
}

// O StatefulSet fica, porque o disco do Docker sairia com ele.
func TestConferenciaQueNaoAprovaAoRetomar(t *testing.T) {
	ctx := context.Background()
	for name, c := range endings {
		k, fake := setupChecked(t)
		if _, err := k.Create(ctx, kubeSpec); err != nil {
			t.Fatal(err)
		}
		if err := k.Stop(ctx, ref1); err != nil {
			t.Fatal(err)
		}
		fake.login = c.login
		checkEnding(t, name, c.refused, k.StartChecked(ctx, ref1, Size{}, *checkedSpec("").LoginCheck))
		if stopped, err := k.Stopped(ctx, ref1); err != nil || !stopped || fake.has("pods/ra-sbx-1-0") || fake.has("secrets/ra-sbx-1-login") || !fake.has("secrets/ra-sbx-1") {
			t.Errorf("%s: ela volta a ficar suspensa: %v %v", name, stopped, err)
		}
		fake.login = nil
		if err := k.StartChecked(ctx, ref1, Size{}, *checkedSpec("").LoginCheck); err != nil {
			t.Errorf("%s: retomar depois: %v", name, err)
		}
		// A sandbox que só perdeu os volumes também é religada, e não refeita.
		fake.login = c.login
		if ref, err := k.Recreate(ctx, checkedSpec("")); ref != ref1 || err == nil || !fake.has("statefulsets/"+ref1) {
			t.Errorf("%s: %q %v", name, ref, err)
		}
	}
}

// O pod pronto com uma conferência que não se consegue ler não vale como aprovado.
func TestMensagemDaConferenciaAprovada(t *testing.T) {
	ctx := context.Background()
	for message, readable := range map[string]bool{"[]": true, refusedLogin: true, "": false, "null": false, refusedLogin[:20]: false} {
		k, fake := setupChecked(t)
		fake.login = loginExit(0, message)
		if _, err := k.Create(ctx, checkedSpec("")); err != nil {
			t.Fatal(err)
		}
		_, checked, err := k.CheckedLogins(ctx, ref1)
		if !checked || (err == nil) != readable || !readable && !errors.Is(err, ErrLoginUnread) {
			t.Errorf("%q: %v %v", message, checked, err)
		}
	}
	k, fake := setupChecked(t)
	if _, err := k.Create(ctx, checkedSpec("")); err != nil {
		t.Fatal(err)
	}
	fake.set(func() { fake.login = map[string]any{"state": map[string]any{"running": map[string]any{}}} })
	if _, checked, err := k.CheckedLogins(ctx, ref1); !checked || !errors.Is(err, ErrLoginUnread) {
		t.Errorf("ainda rodando: %v", err)
	}
	fake.set(func() { fake.login = loginExit(protocol.LoginRefusedExit, refusedLogin) })
	_, _, err := k.CheckedLogins(ctx, ref1)
	checkEnding(t, "o pod que o cluster refez", true, err)
	if _, _, err := k.CheckedLogins(ctx, "ra-sbx-9"); !errors.Is(err, ErrNotFound) {
		t.Errorf("sem o pod: %v", err)
	}
}

// Enquanto a conferência não termina, a sandbox não está pronta.
func TestOAgenteNaoLigaAntesDaConferencia(t *testing.T) {
	k, fake := setupChecked(t)
	k.cfg.StartTimeout = 50 * time.Millisecond
	fake.login = map[string]any{"state": map[string]any{"running": map[string]any{}}}
	ref, err := k.Create(context.Background(), checkedSpec(""))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%v", err)
	}
	// O pod continua conectando os discos, e o Retomar seguinte o encontra adiantado.
	if stopped, err := k.Stopped(context.Background(), ref); err != nil || stopped || !fake.has("pods/ra-sbx-1-0") {
		t.Errorf("o prazo vencido não desliga: %v %v", stopped, err)
	}
}

// Um pod que sobrou de antes, aprovado com outra lista, não vale como o de agora.
func TestPodDeOutraConferenciaETrocado(t *testing.T) {
	k, fake := setupChecked(t)
	ctx := context.Background()
	if _, err := k.Create(ctx, checkedSpec("")); err != nil {
		t.Fatal(err)
	}
	old := fake.objects["pods/ra-sbx-1-0"]["metadata"].(map[string]any)["annotations"].(map[string]any)[loginCheckStamp]
	// O cluster demora a refazê-lo: na primeira pergunta, ainda é o antigo.
	stale := fake.objects["pods/ra-sbx-1-0"]
	check := (&LoginCheck{Image: "x", Known: knownLogins}).stamped()
	served := false
	plain := k.client.Transport
	if plain == nil {
		t.Fatal("o cliente do servidor de teste tem um transporte")
	}
	k.client.Transport = beforeCall{plain, func(r *http.Request) {
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/pods/ra-sbx-1-0") && !served {
			served = true
			fake.mu.Lock()
			fake.objects["pods/ra-sbx-1-0"] = stale
			fake.mu.Unlock()
		}
	}}
	fake.calls = nil
	if err := k.start(ctx, ref1, Size{}, check); err != nil {
		t.Fatal(err)
	}
	now := fake.objects["pods/ra-sbx-1-0"]["metadata"].(map[string]any)["annotations"].(map[string]any)[loginCheckStamp]
	if !slices.Contains(fake.calls, "DELETE pods/ra-sbx-1-0") || now == old {
		t.Errorf("o antigo deveria sair: %v", fake.calls)
	}
}

// A política de admissão de outra versão recusa o pod, no meio de uma atualização.
func TestPodRecusadoPelaPoliticaDoCluster(t *testing.T) {
	ctx := context.Background()
	const denied = `create Pod ra-sbx-1-0 in StatefulSet ra-sbx-1 failed error: pods "ra-sbx-1-0" is forbidden: ValidatingAdmissionPolicy 'ra-exec-microvm' with binding 'ra-exec-microvm' denied request: containers de inicialização e temporários não são aceitos`
	k, fake := setupChecked(t)
	fake.denied = denied
	ref, err := k.Create(ctx, checkedSpec(""))
	if ref != ref1 || !errors.Is(err, ErrPodDenied) || !strings.Contains(err.Error(), "está sendo atualizada") || !strings.Contains(err.Error(), "containers de inicialização") {
		t.Fatalf("na hora, com o motivo, e sem deixar o cluster tentando: %q %v", ref, err)
	}
	fake.denied = ""
	if stopped, err := k.Stopped(ctx, ref); err != nil || !stopped {
		t.Errorf("o cluster continuaria tentando: %v %v", stopped, err)
	}
	if err := k.StartChecked(ctx, ref, Size{}, *checkedSpec("").LoginCheck); err != nil {
		t.Fatalf("tentar depois da atualização: %v", err)
	}
	if err := k.Stop(ctx, ref1); err != nil {
		t.Fatal(err)
	}
	fake.denied = denied
	if err := k.StartChecked(ctx, ref1, Size{}, *checkedSpec("").LoginCheck); !errors.Is(err, ErrPodDenied) {
		t.Fatalf("ao retomar: %v", err)
	}
	// O evento de antes continua lá, e não é deste pod.
	fake.denied = ""
	if err := k.StartChecked(ctx, ref1, Size{}, *checkedSpec("").LoginCheck); err != nil {
		t.Fatalf("retomar depois da atualização: %v", err)
	}
	// Nem quando o cluster demora a criar o pod, e a espera pergunta pelos eventos.
	fake.events = []map[string]any{{"metadata": map[string]any{"uid": "velha"}, "reason": "FailedCreate", "message": denied, "count": 3,
		"involvedObject": map[string]any{"uid": "uid-set-ra-sbx-1"}}}
	asked, plain := 0, k.client.Transport
	k.client.Transport = beforeCall{plain, func(r *http.Request) {
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/pods/ra-sbx-1-0") {
			fake.set(func() {}) // o cluster o cria
			if asked++; asked == 1 {
				fake.mu.Lock()
				delete(fake.objects, "pods/ra-sbx-1-0")
				fake.mu.Unlock()
			}
		}
	}}
	if err := k.StartChecked(ctx, ref1, Size{}, *checkedSpec("").LoginCheck); err != nil || asked < 2 {
		t.Errorf("a recusa de antes não é desta vez: %v %d", err, asked)
	}
	k.client.Transport = plain
	fake.events = []map[string]any{{"metadata": map[string]any{"uid": "recusa"}, "reason": "FailedCreate", "message": denied, "count": 3,
		"involvedObject": map[string]any{"uid": "uid-set-ra-sbx-1"}}}
	old, _ := k.denials(ctx, "uid-set-ra-sbx-1")
	if err := k.deniedNow(ctx, birth{uid: "uid-set-ra-sbx-1", denied: old}); err != nil || len(old) != 1 {
		t.Errorf("uma recusa de antes: %v %v", old, err)
	}
	fake.events[0]["count"] = 4
	if err := k.deniedNow(ctx, birth{uid: "uid-set-ra-sbx-1", denied: old}); !errors.Is(err, ErrPodDenied) {
		t.Errorf("a mesma recusa, de novo: %v", err)
	}
	// Uma cota cheia pode abrir espaço: não encerra a espera.
	fake.events = []map[string]any{volumeEvent("uid-set-ra-sbx-1", "FailedCreate", `pods "ra-sbx-1-0" is forbidden: exceeded quota: x`)}
	if err := k.deniedNow(ctx, birth{uid: "uid-set-ra-sbx-1"}); err != nil {
		t.Errorf("a cota: %v", err)
	}
}

func TestFalhasDoClusterNaConferencia(t *testing.T) {
	ctx := context.Background()
	for _, call := range []string{"POST secrets", "DELETE secrets/ra-sbx-1-login", "POST statefulsets"} {
		k, fake := setupChecked(t)
		fake.failCall = call
		if _, err := k.Create(ctx, checkedSpec("")); err == nil || fake.has("statefulsets/"+ref1) || fake.has("secrets/ra-sbx-1") {
			t.Errorf("%s: sem a lista, a sandbox não nasce: %v", call, err)
		}
	}
	for _, call := range []string{"DELETE secrets/ra-sbx-1-login", "POST secrets", "PATCH statefulsets", "GET statefulsets"} {
		k, fake := setupChecked(t)
		if _, err := k.Create(ctx, checkedSpec("")); err != nil {
			t.Fatal(err)
		}
		fake.failCall = call
		if err := k.StartChecked(ctx, ref1, Size{}, *checkedSpec("").LoginCheck); err == nil {
			t.Errorf("%s: religar deveria falhar", call)
		}
	}
	// Sem conseguir desfazer, a referência diz de onde retomar, e a recusa continua sendo o motivo.
	for _, call := range []string{"PATCH statefulsets", "DELETE pods/ra-sbx-1-0"} {
		k, fake := setupChecked(t)
		fake.login, fake.failCall = loginExit(protocol.LoginRefusedExit, refusedLogin), call
		ref, err := k.Create(ctx, checkedSpec(""))
		if checkEnding(t, call, true, err); ref != ref1 {
			t.Errorf("%s: %q %v", call, ref, err)
		}
	}
	// Tirar a conferência da parada é um cuidado a mais: falhar não impede de suspender.
	k, fake := setupChecked(t)
	if _, err := k.Create(ctx, checkedSpec("")); err != nil {
		t.Fatal(err)
	}
	fake.failCall = "GET statefulsets"
	if err := k.Stop(ctx, ref1); err != nil {
		t.Errorf("suspender: %v", err)
	}
}

func TestPrazoDeInicioContaAConferencia(t *testing.T) {
	want := slotVacated + slotPlaced + slotUndone + 3*time.Minute + loginsTimeout + loginWithdrawn
	if got := StartBudget(3 * time.Minute); got != want {
		t.Errorf("%v, esperado %v", got, want)
	}
	if got, want := StartBudget(5*time.Minute), 9*time.Minute; got != want {
		t.Errorf("a troca de sandbox confere num pod auxiliar: %v, esperado %v", got, want)
	}
}
