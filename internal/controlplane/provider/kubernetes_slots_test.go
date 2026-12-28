package provider

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

var slotSpec = SlotSpec{
	ID: "sbx-1", Image: "img", MemoryMB: 2048, CPUs: 2, WorkspaceVolume: "ra-ws-sbx-1", HomeVolume: "ra-cfg-sbx-1",
	Agents: []AgentImage{{ID: "acme", Image: "registry.example.com/agent-acme:1"}},
}

func setupSlots(t *testing.T) (*Kubernetes, *fakeKube) {
	t.Helper()
	k, fake := setupKube(t)
	k.cfg.SlotPriorityClass = "ra-slot"
	k.slotVacated, k.slotPlaced, k.slotUndone = 50*time.Millisecond, 50*time.Millisecond, 200*time.Millisecond
	return k, fake
}

func (f *fakeKube) raw(path string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := json.Marshal(f.objects[path])
	return string(raw)
}

func (f *fakeKube) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
	f.sync()
}

func TestVagaProntaNaoAlcancaNada(t *testing.T) {
	k, fake := setupSlots(t)
	if err := k.PrepareSlot(context.Background(), slotSpec); err != nil {
		t.Fatal(err)
	}
	place, disk := fake.raw("pods/ra-slot-place-sbx-1"), fake.raw("pods/ra-slot-disk-sbx-1")
	for name, pod := range map[string]string{"lugar": place, "disco": disk} {
		for _, want := range []string{
			`"runtimeClassName":"kata"`, `"runAsNonRoot":true`, `"drop":["ALL"]`, `"automountServiceAccountToken":false`, `"dnsPolicy":"None"`,
			`"command":["sleep","infinity"]`, `"remote-agents.slot":"sbx-1"`,
			`"annotations":{"cluster-autoscaler.kubernetes.io/safe-to-evict":"true"}`,
		} {
			if !strings.Contains(pod, want) {
				t.Errorf("%s: faltou %s em %s", name, want, pod)
			}
		}
		for _, no := range []string{`"remote-agents.sandbox"`, `"remote-agents.owner"`, "secretRef", "envFrom", `"env"`, "hostAliases", "persistentVolumeClaimTemplate"} {
			if strings.Contains(pod, no) {
				t.Errorf("%s não pode ter %s: %s", name, no, pod)
			}
		}
	}
	for _, want := range []string{`"priorityClassName":"ra-slot"`, `"memory":"2048Mi"`, `"cpu":"2"`} {
		if !strings.Contains(place, want) {
			t.Errorf("lugar: faltou %s em %s", want, place)
		}
	}
	if strings.Contains(place, "persistentVolumeClaim") || strings.Contains(disk, "priorityClassName") {
		t.Errorf("só o disco segura os volumes, e só o lugar cede: %s %s", place, disk)
	}
	for _, want := range []string{
		`"claimName":"ra-ws-sbx-1"`, `"claimName":"ra-cfg-sbx-1"`, `"requiredDuringSchedulingIgnoredDuringExecution"`, `"remote-agents.slot-part":"place"`,
		`"reference":"registry.example.com/agent-acme:1"`,
	} {
		if !strings.Contains(disk, want) {
			t.Errorf("disco: faltou %s em %s", want, disk)
		}
	}
	if claim := fake.raw("persistentvolumeclaims/ra-ws-sbx-1"); !strings.Contains(claim, `"remote-agents.sandbox":"sbx-1"`) || strings.Contains(claim, "owner") {
		t.Errorf("o disco leva o nome da sandbox, e ainda não tem dono: %s", claim)
	}
}

// O lugar deixa um buraco do tamanho exato de uma sandbox padrão.
func TestOLugarDaVagaEDoTamanhoDaSandbox(t *testing.T) {
	k, fake := setupSlots(t)
	ctx := context.Background()
	if err := k.PrepareSlot(ctx, SlotSpec{ID: "sbx-2", Image: "img", MemoryMB: kubeSpec.MemoryMB, CPUs: kubeSpec.CPUs, WorkspaceVolume: "a", HomeVolume: "b"}); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
	resources := func(spec any) string {
		c := spec.(map[string]any)["containers"].([]any)[0].(map[string]any)
		raw, _ := json.Marshal(c["resources"])
		return string(raw)
	}
	place := resources(fake.objects["pods/ra-slot-place-sbx-2"]["spec"])
	sandbox := resources(fake.objects["pods/ra-sbx-1-0"]["spec"])
	if place != sandbox || place == "null" {
		t.Errorf("lugar %s, sandbox %s", place, sandbox)
	}
}

func TestSituacaoDaVagaPronta(t *testing.T) {
	k, fake := setupSlots(t)
	ctx := context.Background()
	if err := k.PrepareSlot(ctx, slotSpec); err != nil {
		t.Fatal(err)
	}
	only := func(step string, want Slot) {
		t.Helper()
		got, err := k.Slots(ctx)
		if err != nil || len(got) != 1 || got[0] != want {
			t.Fatalf("%s: %+v %v", step, got, err)
		}
	}
	only("sem nó", Slot{ID: "sbx-1", Whole: true, Unused: true})
	fake.set(func() { fake.slotNode, fake.waiting = "no-1", "ContainerCreating" })
	only("conectando os discos", Slot{ID: "sbx-1", Node: "no-1", Whole: true, Unused: true})
	fake.set(func() { fake.waiting = "" })
	ready := Slot{ID: "sbx-1", Node: "no-1", Whole: true, Unused: true, Ready: true}
	only("pronta", ready)

	// Num nó que caiu, só a condição do pod muda.
	condition := func(status string) {
		fake.mu.Lock() // sem sync, que refaria o status
		defer fake.mu.Unlock()
		fake.objects["pods/ra-slot-disk-sbx-1"]["status"].(map[string]any)["conditions"] = []any{map[string]any{"type": "Ready", "status": status}}
	}
	condition("False")
	only("nó fora", Slot{ID: "sbx-1", Node: "no-1", Whole: true, Unused: true})
	condition("True")
	only("nó de volta", ready)

	home := fake.objects["persistentvolumeclaims/ra-cfg-sbx-1"]
	lost := Slot{ID: "sbx-1", Node: "no-1", Unused: true, Problem: "o disco ra-cfg-sbx-1 foi apagado"}
	fake.set(func() { home["metadata"].(map[string]any)["deletionTimestamp"] = "2026-01-02T03:04:05Z" })
	only("um disco saindo", lost)
	fake.set(func() { delete(fake.objects, "persistentvolumeclaims/ra-cfg-sbx-1") })
	only("um disco apagado", lost)
	delete(home["metadata"].(map[string]any), "deletionTimestamp")
	fake.set(func() { fake.objects["persistentvolumeclaims/ra-cfg-sbx-1"] = home })
	fake.failCall = "GET persistentvolumeclaims"
	if _, err := k.Slots(ctx); err == nil {
		t.Error("sem ler os discos não se sabe das vagas")
	}
	fake.failCall = ""

	fake.set(func() {
		fake.objects["pods/ra-slot-place-sbx-1"]["metadata"].(map[string]any)["deletionTimestamp"] = "2026-01-02T03:04:05Z"
	})
	only("o lugar cedido", Slot{ID: "sbx-1", Node: "no-1"})
	if err := errors.Join(k.DropSlot(ctx, "sbx-1"), k.DropSlot(ctx, "sbx-1")); err != nil {
		t.Fatalf("soltar duas vezes: %v", err)
	}
	if got, err := k.Slots(ctx); err != nil || len(got) != 0 {
		t.Fatalf("solta: %+v %v", got, err)
	}
	if !fake.has("persistentvolumeclaims/ra-ws-sbx-1") {
		t.Error("soltar a vaga não apaga os discos")
	}
	fake.failCall = "GET pods"
	if _, err := k.Slots(ctx); err == nil {
		t.Error("sem ler o cluster não se sabe das vagas")
	}
}

func TestMotivoDeAVagaNaoFicarPronta(t *testing.T) {
	var pod podStatus
	for raw, want := range map[string]string{
		`{"status":{"conditions":[{"type":"PodScheduled","reason":"Unschedulable","message":"Insufficient memory"}]}}`:                   "Insufficient memory",
		`{"status":{"containerStatuses":[{"state":{"waiting":{"reason":"ErrImagePull","message":"não achou"}}}]}}`:                       "ErrImagePull: não achou",
		`{"status":{"containerStatuses":[{"state":{"waiting":{"reason":"ContainerCreating"}}}],"conditions":[{"type":"PodScheduled"}]}}`: "",
	} {
		pod = podStatus{}
		if err := json.Unmarshal([]byte(raw), &pod); err != nil {
			t.Fatal(err)
		}
		if got := pod.problem(); got != want {
			t.Errorf("%s: %q", raw, got)
		}
	}
}

func TestConfiguracaoDaVagaPronta(t *testing.T) {
	k, _ := setupSlots(t)
	first := k.SlotConfig(slotSpec)
	other := slotSpec
	other.ID, other.WorkspaceVolume, other.HomeVolume = "sbx-2", "x", "y"
	if k.SlotConfig(other) != first {
		t.Error("o id não é configuração")
	}
	changes := map[string]func(){
		"imagem":            func() { other.Image = "img:2" },
		"memória":           func() { other.MemoryMB = 4096 },
		"agentes":           func() { other.Agents = nil },
		"tamanho do disco":  func() { k.cfg.WorkspaceSize = "50Gi" },
		"classe do disco":   func() { k.cfg.StorageClass = "outra" },
		"classe do runtime": func() { k.cfg.RuntimeClass = "gvisor" },
	}
	last := first
	for name, change := range changes {
		change()
		if now := k.SlotConfig(other); now == last {
			t.Errorf("%s deveria refazer a vaga", name)
		} else {
			last = now
		}
	}
}

func onSlot(node string) Spec {
	spec := kubeSpec
	spec.SlotNode = node
	return spec
}

func prepared(t *testing.T) (*Kubernetes, *fakeKube) {
	t.Helper()
	k, fake := setupSlots(t)
	fake.slotNode, fake.node = "no-1", "no-1"
	if err := k.PrepareSlot(context.Background(), slotSpec); err != nil {
		t.Fatal(err)
	}
	fake.calls = nil
	return k, fake
}

func TestSandboxNasceNaVagaPronta(t *testing.T) {
	k, fake := prepared(t)
	ref, err := k.Create(context.Background(), onSlot("no-1"))
	if err != nil || ref != "ra-sbx-1" {
		t.Fatalf("%q %v", ref, err)
	}
	place := slices.Index(fake.calls, "DELETE pods/ra-slot-place-sbx-1")
	set := slices.Index(fake.calls, "POST statefulsets")
	placed := slices.Index(fake.calls, "GET pods/ra-sbx-1-0")
	disk := slices.Index(fake.calls, "DELETE pods/ra-slot-disk-sbx-1")
	if place < 0 || set < place || placed < set || disk < placed {
		t.Fatalf("o lugar sai primeiro, e o disco, só com a sandbox no nó: %v", fake.calls)
	}
	if slices.ContainsFunc(fake.calls, func(c string) bool { return strings.HasPrefix(c, "DELETE persistentvolumeclaims") }) {
		t.Fatalf("os discos são os da vaga: %v", fake.calls)
	}
	raw := fake.raw("statefulsets/ra-sbx-1")
	if !strings.Contains(raw, `{"labelSelector":{"matchLabels":{"remote-agents.slot":"sbx-1"}},"topologyKey":"kubernetes.io/hostname"}`) || strings.Contains(raw, "requiredDuring") {
		t.Errorf("prefere o nó da vaga, sem exigir: %s", raw)
	}
}

func TestSandboxQueNaoCoubeNaVagaPronta(t *testing.T) {
	for name, change := range map[string]func(*fakeKube){
		"caiu em outro nó":    func(f *fakeKube) { f.node = "no-2" },
		"não coube em nenhum": func(f *fakeKube) { f.noRoom = true },
	} {
		k, fake := prepared(t)
		change(fake)
		if ref, err := k.Create(context.Background(), onSlot("no-1")); !errors.Is(err, ErrSlotMissed) || ref != "" {
			t.Fatalf("%s: %q %v", name, ref, err)
		}
		for path := range fake.objects {
			if strings.Contains(path, "sbx-1") {
				t.Errorf("%s: sobrou %s", name, path)
			}
		}
		fake.noRoom = false
		if _, err := k.Create(context.Background(), kubeSpec); err != nil {
			t.Errorf("%s: o caminho comum segue com discos novos: %v", name, err)
		}
	}
}

// Soltar o lugar ou o disco pode falhar: a sandbox nasce assim mesmo, e quem cuida das vagas
// os solta depois.
func TestFalhaAoSoltarAVagaNaoImpedeASandbox(t *testing.T) {
	for _, call := range []string{"DELETE pods/ra-slot-place", "DELETE pods/ra-slot-disk"} {
		k, fake := prepared(t)
		fake.failCall = call
		if _, err := k.Create(context.Background(), onSlot("no-1")); err != nil {
			t.Errorf("%s: %v", call, err)
		}
	}
}

// Nenhum passo da vaga vira erro para quem cria: ela é desfeita, e o caminho comum segue com
// outros discos.
func TestFalhaNaVagaProntaSegueOCaminhoComum(t *testing.T) {
	disk := "persistentvolumeclaims/ra-ws-sbx-1"
	for name, change := range map[string]func(*fakeKube, *Spec){
		"o disco está saindo": func(f *fakeKube, _ *Spec) {
			f.objects[disk]["metadata"].(map[string]any)["deletionTimestamp"] = "2026-01-02T03:04:05Z"
		},
		"o disco sumiu":              func(f *fakeKube, _ *Spec) { delete(f.objects, disk) },
		"ler o disco":                func(f *fakeKube, _ *Spec) { f.failOnce = "GET " + disk },
		"criar a sandbox":            func(f *fakeKube, _ *Spec) { f.failOnce = "POST statefulsets" },
		"ver onde ela caiu":          func(f *fakeKube, _ *Spec) { f.failOnce = "GET pods/ra-sbx-1-0" },
		"o pod demora a encerrar":    func(f *fakeKube, _ *Spec) { f.node, f.graceful = "no-2", true },
		"o blueprint pede outro":     func(_ *fakeKube, s *Spec) { s.DiskGB = 50 },
		"o blueprint tem um próprio": func(_ *fakeKube, s *Spec) { s.TemplateVolume = "ra-tpl-1" },
	} {
		k, fake := prepared(t)
		fake.objects[disk]["metadata"].(map[string]any)["uid"] = "da-vaga"
		spec := onSlot("no-1")
		change(fake, &spec)
		if ref, err := k.Create(context.Background(), spec); !errors.Is(err, ErrSlotMissed) || ref != "" {
			t.Errorf("%s: %q %v", name, ref, err)
			continue
		}
		for path := range fake.objects {
			if strings.Contains(path, "sbx-1") {
				t.Errorf("%s: sobrou %s", name, path)
			}
		}
		spec.SlotNode, spec.TemplateVolume = "", "" // copiar tem os próprios testes
		if _, err := k.Create(context.Background(), spec); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if raw := fake.raw(disk); strings.Contains(raw, "da-vaga") || spec.DiskGB > 0 != strings.Contains(raw, `"storage":"51200Mi"`) {
			t.Errorf("%s: o disco deveria ser outro: %s", name, raw)
		}
	}
}

// Desfazer também pode falhar. A referência diz de onde retomar, e retomar dá certo.
func TestFalhaAoDesfazerAVagaPronta(t *testing.T) {
	ctx := context.Background()
	for call, want := range map[string]string{
		"DELETE statefulsets": "ra-sbx-1", "DELETE secrets": "", "DELETE pods/ra-sbx-1-0": "", "DELETE pods/ra-slot-disk": "", "DELETE persistentvolumeclaims": "",
	} {
		k, fake := prepared(t)
		fake.node, fake.failCall = "no-2", call
		ref, err := k.Create(ctx, onSlot("no-1"))
		if err == nil || errors.Is(err, ErrSlotMissed) || ref != want {
			t.Errorf("%s: %q %v", call, ref, err)
		}
		fake.failCall = ""
		if ref != "" {
			err = k.Start(ctx, ref, Size{})
		} else if _, err = k.Create(ctx, onSlot("no-1")); errors.Is(err, ErrSlotMissed) {
			_, err = k.Create(ctx, kubeSpec)
		}
		if err != nil {
			t.Errorf("%s: retomar: %v", call, err)
		}
	}
	// Uma queda antes de guardar a referência: a sandbox que existe só é ligada.
	k, fake := prepared(t)
	if _, err := k.Create(ctx, onSlot("no-1")); err != nil {
		t.Fatal(err)
	}
	fake.calls = nil
	if ref, err := k.Create(ctx, onSlot("no-1")); err != nil || ref != "ra-sbx-1" {
		t.Errorf("%q %v", ref, err)
	}
	if slices.ContainsFunc(fake.calls, func(c string) bool { return strings.HasPrefix(c, "DELETE") }) {
		t.Errorf("nada da sandbox sai: %v", fake.calls)
	}
	fake.failCall = "GET statefulsets"
	if _, err := k.Create(ctx, onSlot("no-1")); err == nil {
		t.Error("sem saber se ela existe, nada é tocado")
	}
	// Com o prazo da operação vencido, não há tempo de desfazer.
	k, fake = prepared(t)
	fake.noRoom = true
	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if ref, err := k.Create(short, onSlot("no-1")); ref != "ra-sbx-1" || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%q %v", ref, err)
	}
}

func TestVagaQueNaoFoiCriada(t *testing.T) {
	k, fake := setupSlots(t)
	for _, call := range []string{"POST persistentvolumeclaims", "POST pods"} {
		fake.failCall = call
		if err := k.PrepareSlot(context.Background(), slotSpec); err == nil {
			t.Errorf("%s: a vaga não foi criada", call)
		}
	}
}

// Uma queda entre o Secret e o StatefulSet deixa credenciais que não valem mais.
func TestCriarDeNovoTrocaOSecretQueSobrou(t *testing.T) {
	k, fake := setupSlots(t)
	ctx := context.Background()
	fake.objects["secrets/ra-sbx-1"] = map[string]any{"stringData": map[string]any{"AGENTD_TOKEN": "velho"}}
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
	if raw := fake.raw("secrets/ra-sbx-1"); strings.Contains(raw, "velho") {
		t.Errorf("ficou o antigo: %s", raw)
	}
	if _, err := k.Create(ctx, kubeSpec); err == nil {
		t.Error("com a sandbox lá, nada é trocado")
	}
}

func TestNoDoLoginParaAVaga(t *testing.T) {
	k, fake := setupSlots(t)
	ctx := context.Background()
	fake.node = "no-3"
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
	node := func(owner, want string) {
		t.Helper()
		if got, err := k.LoginNode(ctx, owner); err != nil || got != want {
			t.Errorf("%s: %q %v", owner, got, err)
		}
	}
	k.cfg.LoginAccessMode = "ReadWriteMany"
	node("u1", "")
	k.cfg.LoginAccessMode = accessOnce
	fake.mu.Lock() // sem sync, que refaria o pod sem os rótulos
	fake.objects["pods/ra-sbx-1-0"]["metadata"] = map[string]any{"labels": map[string]any{"remote-agents.owner": "u1", "remote-agents.sandbox": "sbx-1"}}
	fake.mu.Unlock()
	node("u1", "no-3")
	node("u2", "")
	fake.failCall = "GET pods"
	if _, err := k.LoginNode(ctx, "u1"); err == nil {
		t.Error("sem ler o cluster não se sabe o nó")
	}
}
