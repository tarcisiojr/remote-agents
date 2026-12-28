package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// beforeCall roda before antes de cada pedido ao cluster.
type beforeCall struct {
	next   http.RoundTripper
	before func(*http.Request)
}

func (b beforeCall) RoundTrip(r *http.Request) (*http.Response, error) {
	b.before(r)
	return b.next.RoundTrip(r)
}

// TestKubernetesRealVagaPronta usa uma vaga num cluster de verdade (make kube-check): o que ela
// alcança, a sandbox que nasce nela e o lugar que cede quando o nó enche.
func TestKubernetesRealVagaPronta(t *testing.T) {
	const priority = "ra-slot-test"
	cluster := newRealCluster(t, func(cfg *KubernetesConfig) { cfg.SlotPriorityClass = priority })
	k := cluster.k
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	get := func(args ...string) string {
		t.Helper()
		out, err := kubectl(ctx, args...)
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return out
	}
	check := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		t.Log("ok:", what)
	}
	drop := func(id string) {
		bg := context.Background()
		_ = k.DropSlot(bg, id)
		_ = k.Delete(bg, "ra-"+id)
		_ = k.DeleteVolume(bg, "ra-ws-"+id)
		_ = k.DeleteVolume(bg, "ra-cfg-"+id)
	}
	get("create", "priorityclass", priority, "--value=-10", "--preemption-policy=Never")
	t.Cleanup(func() {
		for _, id := range []string{"sbx-v1", "sbx-v2", "sbx-v3", "sbx-v4", "sbx-v5"} {
			drop(id)
		}
		_ = k.DeleteVolume(context.Background(), "ra-home-u9")
		_, _ = kubectl(context.Background(), "-n", "default", "delete", "pod", "ra-slot-filler", "--now", "--ignore-not-found")
		_, _ = kubectl(context.Background(), "delete", "priorityclass", priority)
	})
	slotFor := func(spec Spec) SlotSpec {
		return SlotSpec{ID: spec.SandboxID, Image: spec.Image, MemoryMB: spec.MemoryMB, CPUs: spec.CPUs, WorkspaceVolume: spec.WorkspaceVolume, HomeVolume: spec.HomeVolume}
	}
	slotNamed := func(id string) Slot {
		t.Helper()
		list, err := k.Slots(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, slot := range list {
			if slot.ID == id {
				return slot
			}
		}
		return Slot{}
	}
	prepare := func(spec Spec) Slot {
		t.Helper()
		check("preparar "+spec.SandboxID, k.PrepareSlot(ctx, slotFor(spec)))
		check("pronta", k.waitFor(ctx, "a vaga", func() (bool, error) { return slotNamed(spec.SandboxID).Ready, nil }))
		return slotNamed(spec.SandboxID)
	}
	claim := func(name string) string {
		return get("-n", "ra-exec", "get", "pvc", name, "-o", "jsonpath={.metadata.uid}")
	}
	nodeOf := func(pod string) string {
		return get("-n", "ra-exec", "get", "pod", pod, "-o", "jsonpath={.spec.nodeName}")
	}

	// A vaga: nem rede, nem segredo, nem nome de sandbox.
	spec := cluster.spec(t, "sbx-v1", "u9")
	slot := prepare(spec)
	workspace, home := claim("ra-ws-sbx-v1"), claim("ra-cfg-sbx-v1")
	relayIP := get("-n", "ra-control", "get", "svc", "relay", "-o", "jsonpath={.spec.clusterIP}")
	for _, part := range []string{slotPlace, slotDisk} {
		pod := slotPod("sbx-v1", part)
		if labels := get("-n", "ra-exec", "get", "pod", pod, "-o", "jsonpath={.metadata.labels}"); strings.Contains(labels, "remote-agents.sandbox") || strings.Contains(labels, "remote-agents.owner") {
			t.Fatalf("%s seria tomado por uma sandbox: %s", pod, labels)
		}
		check(part+" sem rede", k.waitFor(ctx, "política de rede", func() (bool, error) {
			_, err := kubectl(ctx, "-n", "ra-exec", "exec", pod, "--", "curl", "-sSk", "-m", "3", "https://"+relayIP+":8080/healthz")
			return err != nil, nil
		}))
		// AGENTD_WORKDIR é um caminho fixo, da própria imagem.
		for what, script := range map[string]string{
			"token do cluster": "cat " + serviceAccountDir + "/token", "variável da plataforma": "env | grep AGENTD_ | grep -v ^AGENTD_WORKDIR=", "DNS": "getent hosts example.com",
		} {
			if out, err := kubectl(ctx, "-n", "ra-exec", "exec", pod, "--", "sh", "-c", script); err == nil {
				t.Fatalf("%s: %s: %s", pod, what, out)
			}
		}
	}
	if out, err := kubectl(ctx, "-n", "ra-exec", "exec", slotPod("sbx-v1", slotDisk), "--", "touch", "/disks/workspace/x"); err == nil {
		t.Fatalf("o disco da vaga é só de leitura: %s", out)
	}

	// A sandbox nasce nela, e o disco só é solto com a sandbox já num nó.
	placed := ""
	plain := k.client.Transport
	k.client.Transport = beforeCall{plain, func(r *http.Request) {
		if r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/"+slotPod("sbx-v1", slotDisk)) && placed == "" {
			placed, _ = kubectl(ctx, "-n", "ra-exec", "get", "pod", "ra-sbx-v1-0", "-o", "jsonpath={.spec.nodeName}")
		}
	}}
	spec.SlotNode = slot.Node
	start := time.Now()
	_, err := k.Create(ctx, spec)
	k.client.Transport = plain
	check(fmt.Sprintf("criar na vaga (%s)", time.Since(start).Round(time.Second)), err)
	if placed != slot.Node || nodeOf("ra-sbx-v1-0") != slot.Node {
		t.Fatalf("a vaga era em %q; ao soltar o disco, a sandbox estava em %q", slot.Node, placed)
	}
	if claim("ra-ws-sbx-v1") != workspace || claim("ra-cfg-sbx-v1") != home {
		t.Fatal("a sandbox deveria usar os discos da vaga")
	}
	check("vaga solta", k.waitFor(ctx, "saída", func() (bool, error) { return slotNamed("sbx-v1") == Slot{}, nil }))
	drop("sbx-v1")

	// Um disco apagado por fora: a vaga deixa de servir, e quem já a tinha tomado nasce com outro.
	lost := cluster.spec(t, "sbx-v4", "u9")
	prepare(lost)
	old := claim("ra-ws-sbx-v4")
	get("-n", "ra-exec", "delete", "pvc", "ra-ws-sbx-v4", "--wait=false")
	if got := slotNamed("sbx-v4"); got.Whole || got.Ready {
		t.Fatalf("o disco está saindo: %+v", got)
	}
	lost.SlotNode = slot.Node
	if _, err := k.Create(ctx, lost); !errors.Is(err, ErrSlotMissed) {
		t.Fatalf("o disco está saindo: %v", err)
	}
	lost.SlotNode = ""
	_, err = k.Create(ctx, lost)
	check("criar com outro disco", err)
	if claim("ra-ws-sbx-v4") == old {
		t.Fatal("a sandbox ficou com o disco que está saindo")
	}
	drop("sbx-v4")

	// O nó cheio, e a vaga do tamanho da sandbox: ela cabe no lugar, e em nenhum outro.
	exact := cluster.spec(t, "sbx-v5", "u9")
	exact.MemoryMB = min(4096, 2*freeMB(t, get, slot.Node)*6/10) // sem microVM, a reserva é metade
	prepare(exact)
	filler, _ := json.Marshal(object{"spec": object{"nodeName": slot.Node, "containers": []object{{
		"name": "ra-slot-filler", "image": exact.Image, "imagePullPolicy": "IfNotPresent", "command": []string{"sleep", "infinity"},
		"resources": object{"requests": object{"memory": fmt.Sprintf("%dMi", freeMB(t, get, slot.Node)-64)}},
	}}}})
	get("-n", "default", "run", "ra-slot-filler", "--image="+exact.Image, "--overrides="+string(filler))
	get("-n", "default", "wait", "pod/ra-slot-filler", "--for=condition=Ready", "--timeout=60s")
	exact.SlotNode = slot.Node
	_, err = k.Create(ctx, exact)
	check(fmt.Sprintf("criar uma de %d MB na vaga, com o nó cheio", exact.MemoryMB), err)
	if nodeOf("ra-sbx-v5-0") != slot.Node {
		t.Fatal("a sandbox deveria estar no nó da vaga")
	}
	drop("sbx-v5")
	get("-n", "default", "delete", "pod", "ra-slot-filler", "--now")

	// Com o nó cheio, o lugar cede a outra sandbox, que não o tomou. Só o worker recebe pods.
	big := cluster.spec(t, "sbx-v2", "u9")
	big.MemoryMB = 2 * freeMB(t, get, slot.Node) * 6 / 10 // sem microVM, a reserva é metade
	prepare(big)
	other := cluster.spec(t, "sbx-v3", "u9")
	other.MemoryMB = big.MemoryMB
	_, err = k.Create(ctx, other)
	check("criar no lugar cedido", err)
	if slot := slotNamed("sbx-v2"); slot.Whole || slot.Ready {
		t.Fatalf("o lugar deveria ter saído: %+v", slot)
	}

	// A vaga sem lugar, num nó sem espaço: tomá-la desfaz tudo, e os discos saem.
	big.SlotNode = slot.Node
	if _, err := k.Create(ctx, big); !errors.Is(err, ErrSlotMissed) {
		t.Fatalf("não cabe: %v", err)
	}
	if out, err := kubectl(ctx, "-n", "ra-exec", "get", "pvc", "ra-ws-sbx-v2"); err == nil {
		t.Fatalf("o disco ficou: %s", out)
	}
	t.Log("ok: a que não coube não deixa nada")
}

// freeMB é a memória do nó que nenhum pod reservou.
func freeMB(t *testing.T, get func(...string) string, node string) int {
	t.Helper()
	var pods struct {
		Items []struct {
			Spec struct {
				Containers []struct {
					Resources struct{ Requests struct{ Memory string } }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(get("get", "pods", "-A", "--field-selector", "spec.nodeName="+node, "-o", "json")), &pods); err != nil {
		t.Fatal(err)
	}
	total := memoryMB(t, get("get", "node", node, "-o", "jsonpath={.status.allocatable.memory}"))
	for _, p := range pods.Items {
		for _, c := range p.Spec.Containers {
			if c.Resources.Requests.Memory != "" {
				total -= memoryMB(t, c.Resources.Requests.Memory)
			}
		}
	}
	return total
}

func memoryMB(t *testing.T, quantity string) int {
	t.Helper()
	for suffix, perMB := range map[string]int{"Ki": 1024, "Mi": 1} {
		if raw, ok := strings.CutSuffix(quantity, suffix); ok {
			n, err := strconv.Atoi(raw)
			if err != nil {
				t.Fatal(err)
			}
			return n / perMB
		}
	}
	n, err := strconv.Atoi(strings.TrimSuffix(quantity, "Gi"))
	if err != nil || !strings.HasSuffix(quantity, "Gi") {
		t.Fatalf("memória em outra unidade: %q", quantity)
	}
	return n * 1024
}
