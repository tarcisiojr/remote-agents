package provider

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"
)

// Cada vaga tem dois pods, porque o lugar e os discos saem em momentos diferentes: o primeiro
// cede o espaço à sandbox, e o segundo segura os discos no nó até ela estar lá.
//
// Os pods NUNCA levam o rótulo de uma sandbox: é por ele que a rede e o proxy de saída
// reconhecem uma.
const (
	slotLabel     = labelPrefix + "slot"
	slotPartLabel = labelPrefix + "slot-part"
	slotPlace     = "place"
	slotDisk      = "disk"
)

const (
	// slotVacated é quanto se espera o pod do lugar sair. Enquanto ele está lá, o cluster conta
	// o espaço dele como ocupado e poria a sandbox em outro nó que tivesse lugar.
	slotVacated = 5 * time.Second
	// slotPlaced é quanto a sandbox espera por um nó antes de desistir da vaga.
	slotPlaced = 25 * time.Second
	// slotUndone limita desfazer a vaga que não serviu. O pod da sandbox sai sem prazo para
	// encerrar, então o que se espera são só os discos.
	slotUndone = 20 * time.Second
)

// slotEvictable deixa o autoscaler do cluster tirar o nó em que só há vagas. Sem isto, um pod
// sem controlador o prenderia ligado.
const slotEvictable = "cluster-autoscaler.kubernetes.io/safe-to-evict"

func slotPod(id, part string) string { return "ra-slot-" + part + "-" + id }

type slotClaim struct{ name, mount, volume, size string }

// slotClaims são os discos com que uma vaga nasce, os mesmos de uma sandbox de tamanho padrão.
func (k *Kubernetes) slotClaims(spec SlotSpec) []slotClaim {
	return []slotClaim{
		{"workspace", "/disks/workspace", spec.WorkspaceVolume, k.cfg.WorkspaceSize},
		{"home", "/disks/home", spec.HomeVolume, k.cfg.HomeSize},
	}
}

// slotPods são o lugar e o disco, nesta ordem.
func (k *Kubernetes) slotPods(spec SlotSpec) []object {
	place := k.podSpec(object{
		"name": slotPlace, "image": spec.Image, "imagePullPolicy": "IfNotPresent", "command": []string{"sleep", "infinity"},
		// O mesmo de uma sandbox: é o tamanho do buraco que ele deixa.
		"resources": k.agentResources(Size{MemoryMB: spec.MemoryMB, CPUs: spec.CPUs}),
	}, []object{})
	if k.cfg.SlotPriorityClass != "" {
		place["priorityClassName"] = k.cfg.SlotPriorityClass
	}
	volumes, mounts := []object{}, []object{}
	for _, c := range k.slotClaims(spec) {
		volumes = append(volumes, claimVolume(c.name, c.volume))
		mounts = append(mounts, object{"name": c.name, "mountPath": c.mount, "readOnly": true}) // ele só os segura
	}
	disk := k.podSpec(object{
		"name": slotDisk, "image": spec.Image, "imagePullPolicy": "IfNotPresent", "command": []string{"sleep", "infinity"},
		"volumeMounts": mounts,
		"resources": object{
			"requests": object{"cpu": "10m", "memory": "32Mi"},
			"limits":   object{"cpu": "100m", "memory": "128Mi", "ephemeral-storage": "64Mi"},
		},
	}, volumes)
	addImages(disk, Spec{Agents: spec.Agents}.imageMounts())
	disk["affinity"] = object{"podAffinity": object{"requiredDuringSchedulingIgnoredDuringExecution": []object{{
		"topologyKey":   nodeTopology,
		"labelSelector": object{"matchLabels": map[string]string{slotLabel: spec.ID, slotPartLabel: slotPlace}},
	}}}}
	pods := []object{}
	for _, part := range []struct {
		name string
		spec object
	}{{slotPlace, place}, {slotDisk, disk}} {
		part.spec["dnsPolicy"] = "None"
		part.spec["dnsConfig"] = object{"nameservers": []string{"127.0.0.1"}}
		// Não há nada a salvar, e a sandbox espera o lugar. Zero tiraria o pod da API antes de
		// ele sair do nó.
		part.spec["terminationGracePeriodSeconds"] = 1
		pods = append(pods, object{
			"apiVersion": "v1", "kind": "Pod",
			"metadata": object{
				"name": slotPod(spec.ID, part.name), "labels": map[string]string{slotLabel: spec.ID, slotPartLabel: part.name},
				"annotations": map[string]string{slotEvictable: "true"},
			},
			"spec": part.spec,
		})
	}
	return pods
}

// PrepareSlot cria os discos e os dois pods. Os discos levam o rótulo da sandbox futura; o do
// dono fica de fora, porque ainda não há um.
func (k *Kubernetes) PrepareSlot(ctx context.Context, spec SlotSpec) error {
	for _, c := range k.slotClaims(spec) {
		if err := k.ensureClaim(ctx, c.volume, c.size, map[string]string{labelPrefix + "sandbox": spec.ID}); err != nil {
			return err
		}
	}
	for _, pod := range k.slotPods(spec) {
		if err := k.do(ctx, http.MethodPost, k.core("pods", ""), pod, nil); err != nil {
			return err
		}
	}
	return nil
}

// SlotConfig resume os pods e os discos como seriam criados agora.
func (k *Kubernetes) SlotConfig(spec SlotSpec) string {
	spec.ID, spec.WorkspaceVolume, spec.HomeVolume = "", "", ""
	sizes := []string{k.cfg.StorageClass, k.cfg.SnapshotClass}
	for _, c := range k.slotClaims(spec) {
		sizes = append(sizes, c.size)
	}
	data, _ := json.Marshal([]any{k.slotPods(spec), sizes}) // só textos e números: não falha
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type slotPodStatus struct {
	Metadata struct {
		Labels            map[string]string
		DeletionTimestamp string
	}
	Spec struct {
		NodeName string
		Volumes  []struct {
			PersistentVolumeClaim struct{ ClaimName string }
		}
	}
	podStatus
}

// Slots junta os dois pods de cada vaga e confere os discos dela.
func (k *Kubernetes) Slots(ctx context.Context) ([]Slot, error) {
	var list struct{ Items []slotPodStatus }
	if err := k.do(ctx, http.MethodGet, k.core("pods", "")+"?labelSelector="+url.QueryEscape(slotLabel), nil, &list); err != nil {
		return nil, err
	}
	parts := map[string]map[string]slotPodStatus{}
	for _, p := range list.Items {
		id := p.Metadata.Labels[slotLabel]
		if id == "" || p.Metadata.DeletionTimestamp != "" || p.Status.Phase == "Failed" || p.Status.Phase == "Succeeded" {
			continue
		}
		if parts[id] == nil {
			parts[id] = map[string]slotPodStatus{}
		}
		parts[id][p.Metadata.Labels[slotPartLabel]] = p
	}
	var out []Slot
	for id, pods := range parts {
		place, hasPlace := pods[slotPlace]
		disk, hasDisk := pods[slotDisk]
		slot := Slot{ID: id, Node: disk.Spec.NodeName, Unused: hasPlace, Problem: cmp.Or(place.problem(), disk.problem())}
		slot.Whole = hasPlace && hasDisk && (place.Spec.NodeName == slot.Node || slot.Node == "")
		if slot.Whole {
			lost, err := k.slotDiskLost(ctx, disk)
			if err != nil {
				return nil, err
			}
			if lost != "" {
				slot.Whole, slot.Problem = false, lost
			}
		}
		slot.Ready = slot.Whole && slot.Node != "" && place.ready() && disk.ready()
		out = append(out, slot)
	}
	slices.SortFunc(out, func(a, b Slot) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// slotDiskLost diz que disco da vaga sumiu ou está saindo; vazio, nenhum. O pod que o segura
// adia a saída, e quem o recebesse o perderia ao soltá-lo.
func (k *Kubernetes) slotDiskLost(ctx context.Context, disk slotPodStatus) (string, error) {
	for _, v := range disk.Spec.Volumes {
		name := v.PersistentVolumeClaim.ClaimName
		if name == "" {
			continue
		}
		_, _, err := k.claim(ctx, name)
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrRemoving) {
			return "o disco " + name + " foi apagado", nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", nil
}

// ready olha também a condição do pod: num nó que caiu, o cluster muda só ela, e os containers
// continuam como o nó os deixou.
func (p podStatus) ready() bool {
	for _, c := range p.Status.Conditions {
		if c.Type == "Ready" && c.Status != "True" {
			return false
		}
	}
	ready := len(p.Status.ContainerStatuses) > 0
	for _, c := range p.Status.ContainerStatuses {
		ready = ready && c.Ready
	}
	return ready
}

// problem é o que segura o pod, se o cluster disser.
func (p podStatus) problem() string {
	for _, c := range p.Status.Conditions {
		if c.Type == "PodScheduled" && c.Reason == "Unschedulable" {
			return c.Message
		}
	}
	for _, c := range p.Status.ContainerStatuses {
		if w := c.State.Waiting; w != nil && fatalWait(w.Reason) {
			return w.Reason + ": " + w.Message
		}
	}
	return ""
}

// DropSlot apaga os dois pods, sem esperar que o nó confirme: eles não têm nada a salvar, e num
// nó que caiu a confirmação nunca viria, e os discos nunca sairiam.
func (k *Kubernetes) DropSlot(ctx context.Context, id string) error {
	now := object{"gracePeriodSeconds": 0}
	return errors.Join(k.dropSlotPod(ctx, id, slotPlace, now), k.dropSlotPod(ctx, id, slotDisk, now))
}

func (k *Kubernetes) dropSlotPod(ctx context.Context, id, part string, options any) error {
	err := k.do(ctx, http.MethodDelete, k.core("pods", slotPod(id, part)), options, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// LoginNode é o nó em que a pessoa tem uma sandbox, se o login dela só monta em um. Uma vaga
// noutro nó a deixaria sem login.
func (k *Kubernetes) LoginNode(ctx context.Context, ownerID string) (string, error) {
	if k.cfg.LoginAccessMode != accessOnce {
		return "", nil
	}
	var list struct{ Items []slotPodStatus }
	selector := labelPrefix + "owner=" + ownerID + "," + labelPrefix + "sandbox"
	if err := k.do(ctx, http.MethodGet, k.core("pods", "")+"?labelSelector="+url.QueryEscape(selector), nil, &list); err != nil {
		return "", err
	}
	for _, p := range list.Items {
		if p.Metadata.Labels[labelPrefix+"owner"] == ownerID && p.Metadata.Labels[labelPrefix+"sandbox"] != "" && p.Spec.NodeName != "" {
			return p.Spec.NodeName, nil
		}
	}
	return "", nil
}

// createOnSlot sobe a sandbox na vaga tomada. O disco só é solto com ela já no nó: em nenhum
// instante ele fica sem uso, e o cluster não o desconecta.
//
// A vaga que falha em qualquer passo é desfeita com os discos, e o erro é ErrSlotMissed: quem a
// tomou segue pelo caminho comum, e uma falha que não é dela se repete lá.
func (k *Kubernetes) createOnSlot(ctx context.Context, spec Spec, aliases []object) (string, error) {
	// Nada abaixo pode tocar nos discos de uma sandbox que já existe.
	ref, err := k.Find(ctx, spec.SandboxID)
	if err == nil { // uma queda não deixou guardar a referência
		return ref, k.start(ctx, ref, spec.size(), spec.LoginCheck)
	}
	if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	landed, born := false, birth{}
	if spec.FitsSlot() {
		ref, born, landed, err = k.launchOnSlot(ctx, spec, aliases)
	}
	if !landed {
		if ctx.Err() != nil {
			return ref, cmp.Or(err, ctx.Err())
		}
		slog.WarnContext(ctx, "a vaga pronta não serviu à sandbox; desfazendo", "sandbox", spec.SandboxID, "erro", err)
		return k.undoMissed(ctx, containerName(spec.SandboxID), spec)
	}
	if err := k.dropSlotPod(ctx, spec.SandboxID, slotDisk, nil); err != nil {
		slog.WarnContext(ctx, "o disco da vaga pronta não foi solto", "sandbox", spec.SandboxID, "erro", err)
	}
	// Daqui em diante, a falha é da sandbox, e não da vaga.
	return ref, k.settle(ctx, ref, k.waitReady(ctx, ref, born))
}

// launchOnSlot troca o lugar pela sandbox e diz se ela caiu no nó da vaga. A referência vem vazia
// se ela não chegou a ser criada.
func (k *Kubernetes) launchOnSlot(ctx context.Context, spec Spec, aliases []object) (ref string, born birth, landed bool, err error) {
	if err := k.vacate(ctx, spec.SandboxID); err != nil {
		slog.WarnContext(ctx, "o lugar da vaga pronta não ficou livre", "sandbox", spec.SandboxID, "erro", err)
	}
	for _, volume := range []string{spec.WorkspaceVolume, spec.HomeVolume} {
		if _, _, err := k.claim(ctx, volume); err != nil {
			return "", born, false, err
		}
	}
	if ref, born, err = k.launch(ctx, spec, aliases); err != nil {
		return "", born, false, err
	}
	landed, err = k.landed(ctx, ref, spec.SlotNode, born)
	return ref, born, landed, err
}

// vacate solta o lugar. Que ele demore a sair não impede nada: a sandbox tenta assim mesmo.
func (k *Kubernetes) vacate(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, k.slotVacated)
	defer cancel()
	if err := k.dropSlotPod(ctx, id, slotPlace, nil); err != nil {
		return err
	}
	return k.waitGone(ctx, slotPod(id, slotPlace))
}

// landed espera o cluster escolher o nó da sandbox e diz se é node.
func (k *Kubernetes) landed(parent context.Context, ref, node string, born birth) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, k.slotPlaced)
	defer cancel()
	at := ""
	err := k.waitFor(ctx, "um nó para a sandbox", func() (bool, error) {
		var pod podStatus
		err := k.do(ctx, http.MethodGet, k.core("pods", ref+"-0"), nil, &pod)
		if errors.Is(err, ErrNotFound) {
			_, err := k.deniedNow(ctx, born)
			return false, err // o caminho comum diz o motivo
		}
		at = pod.Spec.NodeName
		return at != "", err
	})
	if errors.Is(err, context.DeadlineExceeded) && parent.Err() == nil {
		return false, nil
	}
	return at == node, err
}

// undoMissed apaga a sandbox que não ficou na vaga e os discos, que podem estar presos a outro
// nó. Ela nunca chegou a usá-los: outros, novos, custam menos que esperar que se soltem.
//
// O erro é ErrSlotMissed com tudo desfeito. Noutro, a referência diz de onde retomar: a sandbox,
// se ela ficou, ou nenhuma, e retomar a cria de novo.
func (k *Kubernetes) undoMissed(ctx context.Context, ref string, spec Spec) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, k.slotUndone)
	defer cancel()
	failed := func(err error) error {
		return fmt.Errorf("desfazendo a vaga pronta que não serviu: %w", err)
	}
	gone := func(path string, options any) error {
		if err := k.do(ctx, http.MethodDelete, path, options, nil); !errors.Is(err, ErrNotFound) {
			return err
		}
		return nil
	}
	if err := gone(k.statefulSet(ref), object{"propagationPolicy": "Background"}); err != nil {
		return ref, failed(err)
	}
	// O pod tem 30 segundos para encerrar, mas não há nada a salvar nele.
	err := cmp.Or(gone(k.core("secrets", ref), nil), k.dropLoginSecret(ctx, ref), gone(k.core("pods", ref+"-0"), object{"gracePeriodSeconds": 0}))
	if err == nil {
		err = k.waitGone(ctx, ref+"-0")
	}
	if err == nil {
		err = k.DropSlot(ctx, spec.SandboxID)
	}
	for _, volume := range []string{spec.WorkspaceVolume, spec.HomeVolume} {
		if err == nil {
			err = k.dropClaim(ctx, volume)
		}
	}
	if err != nil {
		return "", failed(err)
	}
	return "", ErrSlotMissed
}
