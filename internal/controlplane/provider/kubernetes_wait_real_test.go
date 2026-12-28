package provider

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestKubernetesRealEsperaPeloNo cria uma sandbox sem nenhum nó livre, num cluster de verdade
// (make kube-check): a etapa aparece, e a sandbox liga quando o nó volta.
func TestKubernetesRealEsperaPeloNo(t *testing.T) {
	c := newRealCluster(t, func(*KubernetesConfig) {})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	list, err := kubectl(ctx, "get", "nodes", "-o", "jsonpath={.items[*].metadata.name}")
	if err != nil {
		t.Fatalf("%v: %s", err, list)
	}
	nodes := strings.Fields(list)
	t.Cleanup(func() { _, _ = kubectl(context.Background(), append([]string{"uncordon"}, nodes...)...) })
	if out, err := kubectl(ctx, append([]string{"cordon"}, nodes...)...); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	s := c.spec(t, "sbx-w1", "u9")
	t.Cleanup(func() {
		bg := context.Background()
		_ = c.k.Delete(bg, containerName(s.SandboxID))
		for _, volume := range []string{s.WorkspaceVolume, s.HomeVolume, s.LoginVolume} {
			_ = c.k.DeleteVolume(bg, volume)
		}
	})

	var mu sync.Mutex
	var seen []Stage
	waiting := make(chan struct{})
	watched := WithStages(ctx, func(stage Stage) {
		mu.Lock()
		defer mu.Unlock()
		if seen = append(seen, stage); len(seen) == 1 {
			close(waiting)
		}
	})
	created := make(chan error, 1)
	go func() {
		_, err := c.k.Create(watched, s)
		created <- err
	}()
	select {
	case <-waiting:
	case err := <-created:
		t.Fatalf("terminou sem dizer o que faltava: %v", err)
	}
	if out, err := kubectl(ctx, append([]string{"uncordon"}, nodes...)...); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := <-created; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Logf("etapas: %v", seen)
	if seen[0] != StageNode || seen[len(seen)-1] == StageNode {
		t.Errorf("a espera pelo nó deveria aparecer e passar: %v", seen)
	}
}
