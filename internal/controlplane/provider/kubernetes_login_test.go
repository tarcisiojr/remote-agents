package provider

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

func TestKubernetesClasseDoLogin(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ general, login, want string }{
		{"", "", ""}, // a padrão do cluster
		{"bloco", "", "bloco"},
		{"bloco", "arquivos", "arquivos"},
		{"", "arquivos", "arquivos"},
	} {
		k, fake := setupKube(t)
		cfg := k.cfg
		cfg.StorageClass, cfg.LoginStorageClass, cfg.SnapshotClass, cfg.DockerImage = tc.general, tc.login, "copias", "dockerd:1"
		k = NewKubernetes(cfg, k.client)
		k.poll = time.Millisecond
		k.lookup = lookupRelay
		spec := kubeSpec
		spec.Docker = true
		ref, err := k.Create(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		for volume, want := range map[string]string{spec.LoginVolume: tc.want, spec.HomeVolume: tc.general, spec.WorkspaceVolume: tc.general} {
			claim := fake.objects["persistentvolumeclaims/"+volume]
			class, _ := claim["spec"].(map[string]any)["storageClassName"].(string)
			if class != want {
				t.Errorf("%+v: %s na classe %q, esperada %q", tc, volume, class, want)
			}
			// O login nunca é copiado, e a classe dele pode não aceitar snapshots.
			labels := claim["metadata"].(map[string]any)["labels"].(map[string]any)
			if _, marked := labels[snapshotLabel]; marked == (volume == spec.LoginVolume) {
				t.Errorf("%+v: %s com os rótulos %v", tc, volume, labels)
			}
		}
		docker, _ := json.Marshal(fake.objects["statefulsets/"+ref]["spec"].(map[string]any)["volumeClaimTemplates"])
		if strings.Contains(string(docker), "arquivos") || strings.Contains(string(docker), "bloco") != (tc.general != "") {
			t.Errorf("%+v: disco do Docker: %s", tc, docker)
		}
	}
}

func TestKubernetesPrefereONoDoLogin(t *testing.T) {
	ctx := context.Background()
	const prefers = `"podAffinity":{"preferredDuringSchedulingIgnoredDuringExecution":[{"podAffinityTerm":{"labelSelector":{"matchLabels":{"remote-agents.owner":"u1"}},"topologyKey":"kubernetes.io/hostname"},"weight":100}]}`
	for mode, want := range map[string]bool{"ReadWriteOnce": true, "ReadWriteMany": false} {
		k, fake := setupKube(t)
		k.cfg.LoginAccessMode = mode
		fake.message = "[]"
		var pods []string
		fake.created = func(o map[string]any) {
			if raw, _ := json.Marshal(o); o["kind"] == "StatefulSet" || o["kind"] == "Pod" {
				pods = append(pods, string(raw))
			}
		}
		if _, err := k.Create(ctx, kubeSpec); err != nil {
			t.Fatal(err)
		}
		if _, err := k.SavedLogins(ctx, "img", kubeSpec.LoginVolume); err != nil {
			t.Fatal(err)
		}
		if err := k.EraseLogin(ctx, "img", kubeSpec.LoginVolume, protocol.SavedLogin{Agent: "claude"}); err != nil {
			t.Fatal(err)
		}
		if len(pods) != 3 {
			t.Fatalf("a sandbox e os dois auxiliares: %v", pods)
		}
		for _, pod := range pods {
			if strings.Contains(pod, prefers) != want || strings.Contains(pod, "requiredDuring") {
				t.Errorf("%s: %s", mode, pod)
			}
		}
		// Um pod que não usa o login pode ir para qualquer nó.
		if err := k.CopyVolume(ctx, "img", kubeSpec.WorkspaceVolume, "tpl"); err != nil {
			t.Fatal(err)
		}
		if copied := pods[len(pods)-1]; len(pods) != 4 || strings.Contains(copied, "affinity") {
			t.Errorf("%s: a cópia: %s", mode, copied)
		}
	}
}

func volumeEvent(uid, reason, message string) map[string]any {
	return map[string]any{"involvedObject": map[string]any{"uid": uid}, "reason": reason, "message": message}
}

func TestKubernetesExplicaOVolumePresoAOutroNo(t *testing.T) {
	ctx := context.Background()
	const uid = "uid-ra-sbx-1"
	held := func(uid, claim string) map[string]any {
		return volumeEvent(uid, "FailedAttachVolume", `Multi-Attach error for volume "pv-`+claim+`" Volume is already used by pod(s) ra-sbx-2-0`)
	}
	login, workspace := held(uid, kubeSpec.LoginVolume), held(uid, kubeSpec.WorkspaceVolume)
	for name, tc := range map[string]struct {
		events []map[string]any
		fail   string
		want   error
	}{
		"login":                 {events: []map[string]any{login}, want: errLoginHeld},
		"outro disco":           {events: []map[string]any{workspace}, want: errVolumeHeld},
		"disco sem nome":        {events: []map[string]any{volumeEvent(uid, "FailedAttachVolume", "Multi-Attach error")}, want: errVolumeHeld},
		"nada nos eventos":      {},
		"do pod anterior":       {events: []map[string]any{held("uid-antigo", kubeSpec.LoginVolume)}},
		"solto a tempo":         {events: []map[string]any{login, volumeEvent(uid, "SuccessfulAttachVolume", `AttachVolume.Attach succeeded for volume "pv-`+kubeSpec.LoginVolume+`" `)}},
		"outra falha ao anexar": {events: []map[string]any{volumeEvent(uid, "FailedAttachVolume", `AttachVolume.Attach failed for volume "pv-x"`)}},
		"sem permissão":         {events: []map[string]any{login}, fail: "GET events"},
	} {
		k, fake := setupKube(t)
		fake.waiting, fake.events, fake.failCall = "ContainerCreating", tc.events, tc.fail
		k.cfg.StartTimeout, k.cfg.StartLimit = 300*time.Millisecond, 300*time.Millisecond
		_, err := k.Create(ctx, kubeSpec)
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errLoginHeld) != (tc.want == errLoginHeld) || errors.Is(err, errVolumeHeld) != (tc.want == errVolumeHeld) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Outra falha não tem a ver com o volume, e não se pergunta nada.
	k, fake := setupKube(t)
	fake.waiting, fake.events = "ImagePullBackOff", []map[string]any{login}
	if _, err := k.Create(ctx, kubeSpec); err == nil || errors.Is(err, errLoginHeld) {
		t.Errorf("imagem ausente: %v", err)
	}
}

// A conferência do login vem antes da sandbox: é ela que encontra primeiro o volume preso.
func TestKubernetesExplicaOLoginPresoNaConferencia(t *testing.T) {
	k, fake := setupKube(t)
	if _, err := k.Create(context.Background(), kubeSpec); err != nil {
		t.Fatal(err)
	}
	fake.waiting = "ContainerCreating"
	fake.events = []map[string]any{volumeEvent("uid-ra-helper", "FailedAttachVolume", `Multi-Attach error for volume "pv-ra-home-u1" Volume is already exclusively attached to one node`)}
	for name, use := range map[string]func(context.Context) error{
		"ler": func(ctx context.Context) error {
			_, err := k.SavedLogins(ctx, "img", kubeSpec.LoginVolume)
			return err
		},
		"apagar": func(ctx context.Context) error {
			return k.EraseLogin(ctx, "img", kubeSpec.LoginVolume, protocol.SavedLogin{Agent: "claude"})
		},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		if err := use(ctx); !errors.Is(err, errLoginHeld) {
			t.Errorf("%s: %v", name, err)
		}
		cancel()
	}
}

// Sem saber de quem é o volume ou sem o pod que o lê, não se pode dizer que não há login.
func TestKubernetesFalhaAoLerOLoginNaoEhFaltaDeLogin(t *testing.T) {
	ctx := context.Background()
	for _, call := range []string{"GET persistentvolumeclaims", "GET pods/ra-helper"} {
		k, fake := setupKube(t)
		if _, err := k.Create(ctx, kubeSpec); err != nil {
			t.Fatal(err)
		}
		fake.failCall = call
		if logins, err := k.SavedLogins(ctx, "img", kubeSpec.LoginVolume); err == nil {
			t.Errorf("%s: %v", call, logins)
		}
		if err := k.EraseLogin(ctx, "img", kubeSpec.LoginVolume, protocol.SavedLogin{}); err == nil {
			t.Errorf("%s: apagar deveria falhar", call)
		}
	}
}

func TestKubernetesPrazoDaConferenciaDoLogin(t *testing.T) {
	for start, want := range map[time.Duration]time.Duration{0: loginsTimeout, time.Minute: loginsTimeout, 5 * time.Minute: loginsTimeout + 2*time.Minute} {
		if got := NewKubernetes(KubernetesConfig{StartTimeout: start}, nil).loginsWait(); got != want {
			t.Errorf("%v: %v", start, got)
		}
	}
}
