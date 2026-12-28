package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// cutter cancela a operação no pedido de número at, com ele a caminho. Se o cancelamento o corta,
// quem pediu não espera a resposta, e o servidor só faz o que ele pede mais tarde, em land.
type cutter struct {
	inner  http.RoundTripper
	at, n  int
	cancel context.CancelFunc
	call   string // o pedido em que se cancelou
	late   *http.Request
}

func (c *cutter) land() {
	if c.late == nil {
		return
	}
	if resp, err := c.inner.RoundTrip(c.late); err == nil {
		_ = resp.Body.Close()
	}
}

func (c *cutter) RoundTrip(r *http.Request) (*http.Response, error) {
	if c.n++; c.n == c.at {
		c.call = r.Method + " " + r.URL.Path
		c.cancel()
		if err := r.Context().Err(); err != nil {
			c.late = r.Clone(context.WithoutCancel(r.Context()))
			return nil, err
		}
	}
	return c.inner.RoundTrip(r)
}

// destroy é o que o control plane faz ao apagar uma sandbox cuja criação ele cancelou.
func destroy(t *testing.T, p Provider, s Spec) {
	t.Helper()
	ctx := context.Background()
	gone := func(what string, err error) {
		t.Helper()
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}
	ref, err := p.Find(ctx, s.SandboxID)
	gone("achar", err)
	if err == nil {
		gone("parar", p.Stop(ctx, ref))
		gone("apagar", p.Delete(ctx, ref))
	}
	volumes := []string{s.WorkspaceVolume, s.HomeVolume}
	gone("sobras", p.DeleteLeftovers(ctx, s.SandboxID, volumes))
	if slots, ok := p.(SlotRunner); ok {
		gone("vaga", slots.DropSlot(ctx, s.SandboxID))
	}
	for _, volume := range volumes {
		gone("volume", p.DeleteVolume(ctx, volume))
	}
}

// eachCut cria a sandbox uma vez para cada pedido que a criação faz, cancelando-a nele.
func eachCut(t *testing.T, create func(t *testing.T, cut *cutter, ctx context.Context) (err error, left func() []string)) {
	t.Helper()
	for at := 1; at < 200; at++ {
		ctx, cancel := context.WithCancel(t.Context())
		cut := &cutter{at: at, cancel: cancel}
		err, left := create(t, cut, ctx)
		cancel()
		if cut.call == "" { // a criação tem menos pedidos que isto
			if at < 4 || err != nil && !errors.Is(err, ErrSlotMissed) {
				t.Errorf("a criação inteira: %d pedidos, %v", cut.n, err)
			}
			return
		}
		if got := left(); len(got) != 0 {
			t.Errorf("cancelada no pedido %d, %s: sobrou %v", at, cut.call, got)
		}
	}
	t.Error("a criação não acaba")
}

func TestCancelarACriacaoNaoDeixaNadaNoCluster(t *testing.T) {
	template := kubeSpec
	template.TemplateVolume, template.HelperImage = "modelo", "img"
	for name, c := range map[string]struct {
		spec  Spec
		setup func(t *testing.T, k *Kubernetes, fake *fakeKube)
	}{
		"vazia":              {spec: kubeSpec},
		"com a conferência":  {spec: checkedSpec("")},
		"cópia dos arquivos": {spec: template},
		"cópia instantânea":  {spec: template, setup: func(_ *testing.T, k *Kubernetes, _ *fakeKube) { k.cfg.SnapshotClass = "rapida" }},
		"instantânea que falha": {spec: template, setup: func(_ *testing.T, k *Kubernetes, fake *fakeKube) {
			k.cfg.SnapshotClass, fake.failOnce = "rapida", "POST pods"
		}},
		"vaga pronta": {spec: checkedSpec("no-1"), setup: func(t *testing.T, k *Kubernetes, fake *fakeKube) {
			fake.slotNode, fake.node = "no-1", "no-1"
			if err := k.PrepareSlot(context.Background(), slotSpec); err != nil {
				t.Fatal(err)
			}
		}},
		"vaga em outro nó": {spec: checkedSpec("no-1"), setup: func(t *testing.T, k *Kubernetes, fake *fakeKube) {
			fake.slotNode, fake.node = "no-1", "no-2"
			if err := k.PrepareSlot(context.Background(), slotSpec); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			eachCut(t, func(t *testing.T, cut *cutter, ctx context.Context) (error, func() []string) {
				k, fake := setupSlots(t)
				k.loginCheck = 0
				if c.setup != nil {
					c.setup(t, k, fake)
				}
				if c.spec.TemplateVolume != "" {
					if err := k.ensureClaim(context.Background(), "modelo", k.cfg.WorkspaceSize, nil); err != nil {
						t.Fatal(err)
					}
				}
				plain := k.client
				cut.inner = plain.Transport
				k.client = &http.Client{Transport: cut}
				_, err := k.Create(ctx, c.spec)
				k.client = plain
				return err, func() (left []string) {
					destroy(t, k, c.spec)
					cut.land()
					fake.set(func() {
						for path := range fake.objects {
							// O modelo e o login da pessoa não são da sandbox.
							if path != "persistentvolumeclaims/modelo" && path != "persistentvolumeclaims/"+c.spec.LoginVolume {
								left = append(left, path)
							}
						}
					})
					slices.Sort(left)
					return left
				}
			})
		})
	}
}

func TestCancelarACriacaoNaoDeixaNadaNoDocker(t *testing.T) {
	template := spec()
	template.TemplateVolume = "modelo"
	for name, s := range map[string]Spec{"vazia": spec(), "com o blueprint": template} {
		t.Run(name, func(t *testing.T) {
			eachCut(t, func(t *testing.T, cut *cutter, ctx context.Context) (error, func() []string) {
				d, fake := setup(t)
				d.Instance = "a"
				for _, volume := range []string{s.WorkspaceVolume, s.HomeVolume, s.LoginVolume} {
					fake.lost[volume] = true
				}
				plain := d.client
				cut.inner = plain.Transport
				d.client = &http.Client{Transport: cut}
				_, err := d.Create(ctx, s)
				d.client = plain
				return err, func() (left []string) {
					destroy(t, d, s)
					cut.land()
					fake.mu.Lock()
					defer fake.mu.Unlock()
					for id, c := range fake.containers {
						left = append(left, fmt.Sprintf("%s %v", id, c["Labels"]))
					}
					for volume := range fake.born {
						if volume != s.LoginVolume {
							left = append(left, volume)
						}
					}
					if slices.Contains(fake.calls, "DELETE /volumes/"+s.LoginVolume) {
						left = append(left, "o login da pessoa foi apagado")
					}
					return left
				}
			})
		})
	}
}

// Uma queda no meio não roda nenhum defer: o que sobrou sai ao apagar a sandbox, e só o dela.
func TestApagarOQueUmaQuedaDeixou(t *testing.T) {
	ctx := context.Background()
	mine, other := []string{"ra-ws-sbx-1", "ra-cfg-sbx-1"}, "ra-ws-sbx-2"

	k, fake := setupChecked(t)
	fake.set(func() {
		for name, target := range map[string]string{"ra-helper-a": mine[0], "ra-helper-b": other} {
			fake.objects["pods/"+name] = map[string]any{"metadata": map[string]any{"name": name, "labels": map[string]any{helperTarget: target}}}
		}
		for _, name := range []string{"ra-sbx-1", "ra-sbx-1-login", "ra-sbx-2"} {
			fake.objects["secrets/"+name] = map[string]any{}
		}
	})
	if err := k.DeleteLeftovers(ctx, "sbx-1", mine); err != nil {
		t.Fatal(err)
	}
	if fake.has("pods/ra-helper-a") || !fake.has("pods/ra-helper-b") || fake.has("secrets/ra-sbx-1") || fake.has("secrets/ra-sbx-1-login") || !fake.has("secrets/ra-sbx-2") {
		t.Errorf("sobrou ou faltou: %v", fake.objects)
	}
	if err := k.DeleteLeftovers(ctx, "sbx-1", mine); err != nil {
		t.Errorf("sem nada a apagar: %v", err)
	}
	// Com o StatefulSet de pé, os segredos são de quem está lá.
	if _, err := k.Create(ctx, kubeSpec); err != nil {
		t.Fatal(err)
	}
	if err := k.DeleteLeftovers(ctx, "sbx-1", mine); err != nil || !fake.has("secrets/ra-sbx-1") {
		t.Errorf("tirou os segredos da que existe: %v", err)
	}
	for _, call := range []string{"GET pods", "GET statefulsets/", "DELETE pods/", "DELETE secrets/ra-sbx-3"} {
		fake.set(func() {
			fake.failCall = call
			fake.objects["pods/ra-helper-c"] = map[string]any{"metadata": map[string]any{"name": "ra-helper-c", "labels": map[string]any{helperTarget: "ra-ws-sbx-3"}}}
		})
		if err := k.DeleteLeftovers(ctx, "sbx-3", []string{"ra-ws-sbx-3"}); err == nil {
			t.Errorf("%s: a falha deveria aparecer", call)
		}
	}

	d, docker := setup(t)
	d.Instance = "a"
	for id, labels := range map[string]map[string]any{
		"c7": {helperTarget: mine[0], labelPrefix + "instance": "a"},
		"c8": {helperTarget: other, labelPrefix + "instance": "a"},
		"c9": {helperTarget: mine[0], labelPrefix + "instance": "b"}, // de outra instalação
	} {
		docker.containers[id] = map[string]any{"Labels": labels}
	}
	for _, call := range []string{"GET /containers/json", "DELETE /containers/"} {
		docker.failPath = call
		if err := d.DeleteLeftovers(ctx, "sbx-1", mine); err == nil {
			t.Errorf("%s: a falha deveria aparecer", call)
		}
	}
	docker.failPath = ""
	if err := d.DeleteLeftovers(ctx, "sbx-1", mine); err != nil || docker.containers["c7"] != nil || docker.containers["c8"] == nil || docker.containers["c9"] == nil {
		t.Errorf("%v %v", err, docker.containers)
	}
}

func TestPedidoQueJaSaiuVaiAteOFim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 11*time.Minute)
		write, stop := uncut(ctx)
		defer stop()
		time.Sleep(3 * writeLimit)
		if write.Err() != nil {
			t.Fatalf("sem cancelamento, vale o prazo da operação: %v", write.Err())
		}
		cancel()
		time.Sleep(writeLimit - time.Second)
		if write.Err() != nil {
			t.Errorf("cortado logo ao cancelar: %v", write.Err())
		}
		time.Sleep(2 * time.Second)
		if write.Err() == nil {
			t.Error("cancelada, a operação não espera para sempre")
		}
		late, stop := uncut(ctx)
		defer stop()
		if late.Err() == nil {
			t.Error("depois de cancelada, nada novo sai")
		}

		slow, cancel := context.WithTimeout(t.Context(), 11*time.Minute)
		defer cancel()
		write, stop = uncut(slow)
		defer stop()
		time.Sleep(11*time.Minute + time.Second)
		if !errors.Is(write.Err(), context.DeadlineExceeded) {
			t.Errorf("o prazo da operação: %v", write.Err())
		}
	})
}

// Cancelar no meio da cópia instantânea não é motivo para copiar os arquivos.
func TestCancelarACopiaInstantaneaNaoRecomeca(t *testing.T) {
	k, fake := setupKube(t)
	k.cfg.SnapshotClass = "rapida"
	fake.noSnapshot = true
	if err := k.ensureClaim(context.Background(), "origem", "10Gi", nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(20*time.Millisecond, cancel)
	if err := k.CopyVolume(ctx, "img", "origem", "destino"); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	if fake.has("volumesnapshots/ra-copy-destino") || slices.ContainsFunc(fake.calls, func(c string) bool { return strings.HasPrefix(c, "POST pods") }) {
		t.Errorf("%v", fake.calls)
	}
}
