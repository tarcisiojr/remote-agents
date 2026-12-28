package provider

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/ids"
)

const (
	serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"
	sandboxUID        = 1000 // usuário "dev" da imagem
	helperTimeoutSec  = 1800 // o prazo da maior cópia, a de um workspace salvo
	// O que se grava fora dos volumes (/tmp, registros) também ocupa o disco do
	// host: acima disso o cluster reinicia a sandbox.
	agentScratch  = "10Gi"
	dockerScratch = "1Gi"
	cloneTimeout  = 90 * time.Second
	snapshotLabel = labelPrefix + "snapshots"
	accessOnce    = "ReadWriteOnce"
	loginVolume   = "login" // o nome do volume de login no pod da sandbox
)

// DefaultStartTimeout é quanto se espera uma sandbox iniciar no cluster.
const DefaultStartTimeout = 3 * time.Minute

// KubernetesConfig descreve onde e como criar as sandboxes.
type KubernetesConfig struct {
	URL       string // ex.: https://kubernetes.default.svc
	Namespace string
	// TokenFile é relido a cada chamada, porque o token do cluster é rotativo.
	TokenFile string
	// RuntimeClass isola o pod numa VM (ex.: "kata"). Vazio usa o padrão do cluster.
	RuntimeClass string
	StorageClass string
	// LoginStorageClass é a classe do volume de login. Vazia, vale StorageClass.
	LoginStorageClass string
	// SnapshotClass copia volumes na hora, sem duplicar os dados; exige um disco
	// que restaure snapshots. Vazia, a cópia é feita arquivo a arquivo.
	SnapshotClass string
	// ImagePullSecret dá acesso a um registry privado; fica no mesmo namespace.
	ImagePullSecret string
	WorkspaceSize   string
	HomeSize        string
	// LoginSize pode ser pequeno, porque guarda só o login. Aumente se o disco
	// recusar volumes abaixo de um mínimo.
	LoginSize string
	// LoginAccessMode precisa ser ReadWriteMany para um usuário ter sandboxes em
	// nós diferentes, porque o login é o mesmo em todas.
	LoginAccessMode string
	// DockerImage é a imagem do dockerd das sandboxes com Docker. Vazia, ou sem
	// RuntimeClass, o recurso fica desligado.
	DockerImage string
	DockerSize  string
	// Registry é o nome (com porta) do registry do cluster, como os nós o
	// conhecem; RegistryIP, o endereço do serviço. Com os dois, mais o
	// DockerImage, a plataforma constrói as imagens dos blueprints.
	Registry   string
	RegistryIP string
	// RegistryNamespace é onde roda o Deployment do registry, se a plataforma pode
	// pará-lo para recuperar o disco. Vazio, não pode.
	RegistryNamespace string
	// Scan é como as imagens são verificadas; o volume da base é um PVC que a
	// instalação cria.
	Scan ScanConfig
	// Hosts são os nomes que a sandbox alcança (Relay e proxy de saída). Eles são
	// gravados no pod, que fica sem DNS: consultas serviriam para vazar dados.
	Hosts []string
	// SlotPriorityClass é a prioridade do lugar de uma vaga pronta, abaixo da de uma sandbox:
	// é o que o faz ceder. Vazia, ele tem a mesma.
	SlotPriorityClass string
	// StartTimeout limita a espera pelo pod pronto. Zero usa DefaultStartTimeout.
	StartTimeout time.Duration
}

// Kubernetes implementa Provider: cada sandbox é um StatefulSet de uma réplica,
// que vai a zero ao suspender. Os volumes são PVCs independentes dele.
type Kubernetes struct {
	cfg    KubernetesConfig
	client *http.Client
	poll   time.Duration
	// noRoom é quanto o editor espera por espaço no nó.
	noRoom time.Duration
	// slotVacated, slotPlaced e slotUndone são os prazos das constantes de mesmo nome.
	slotVacated, slotPlaced, slotUndone time.Duration
	// loginCheck é quanto a conferência do login soma ao prazo de iniciar.
	loginCheck time.Duration
	// lookup resolve um nome na rede do control plane.
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)
	// registry é de quem usa o registry; parar o registry o pede só para si.
	registry sync.RWMutex
}

var _ Provider = (*Kubernetes)(nil)

// NewKubernetes cria o provider. client define TLS e transporte.
func NewKubernetes(cfg KubernetesConfig, client *http.Client) *Kubernetes {
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	for field, value := range map[*string]string{&cfg.WorkspaceSize: "20Gi", &cfg.HomeSize: "5Gi", &cfg.LoginSize: "1Gi", &cfg.LoginAccessMode: accessOnce, &cfg.DockerSize: "20Gi"} {
		if *field == "" {
			*field = value
		}
	}
	if cfg.StartTimeout == 0 {
		cfg.StartTimeout = DefaultStartTimeout
	}
	cfg.LoginStorageClass = cmp.Or(cfg.LoginStorageClass, cfg.StorageClass)
	return &Kubernetes{cfg: cfg, client: client, poll: 500 * time.Millisecond, noRoom: webEditorNoRoom, slotVacated: slotVacated, slotPlaced: slotPlaced, slotUndone: slotUndone, loginCheck: loginsTimeout, lookup: net.DefaultResolver.LookupNetIP}
}

// NewKubernetesInCluster usa a service account do pod do control plane.
func NewKubernetesInCluster(cfg KubernetesConfig) (*Kubernetes, error) {
	ca, err := os.ReadFile(serviceAccountDir + "/ca.crt")
	if err != nil {
		return nil, fmt.Errorf("lendo a CA do cluster: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("a CA do cluster não tem certificados válidos")
	}
	if cfg.URL == "" {
		cfg.URL = "https://kubernetes.default.svc"
	}
	cfg.TokenFile = serviceAccountDir + "/token"
	return NewKubernetes(cfg, &http.Client{Transport: clusterTransport(pool), Timeout: 30 * time.Second}), nil
}

// clusterTransport confia só na CA do cluster e conecta como o transporte padrão, que é
// onde fica a guarda da vez quando há reserva.
func clusterTransport(ca *x509.CertPool) *http.Transport {
	return &http.Transport{
		DialContext:     http.DefaultTransport.(*http.Transport).DialContext,
		TLSClientConfig: &tls.Config{RootCAs: ca, MinVersion: tls.VersionTLS12},
	}
}

var (
	errAlreadyExists = errors.New("já existe")
	errNoAddress     = errors.New("o nome não tem endereço")
)

type object = map[string]any

func (k *Kubernetes) core(resource, name string) string {
	return "/api/v1/namespaces/" + url.PathEscape(k.cfg.Namespace) + "/" + resource + suffix(name)
}

func (k *Kubernetes) statefulSet(name string) string {
	return "/apis/apps/v1/namespaces/" + url.PathEscape(k.cfg.Namespace) + "/statefulsets" + suffix(name)
}

func suffix(name string) string {
	if name == "" {
		return ""
	}
	return "/" + url.PathEscape(name)
}

func (k *Kubernetes) do(ctx context.Context, method, path string, body, out any) error {
	media := "application/json"
	if method == http.MethodPatch {
		media = "application/merge-patch+json"
	}
	return k.send(ctx, method, path, media, body, out)
}

func (k *Kubernetes) send(ctx context.Context, method, path, media string, body, out any) error {
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, k.cfg.URL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", media)
	if k.cfg.TokenFile != "" {
		token, err := os.ReadFile(k.cfg.TokenFile)
		if err != nil {
			return fmt.Errorf("lendo o token do cluster: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return fmt.Errorf("kubernetes %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var status struct{ Message, Reason string }
		_ = json.NewDecoder(resp.Body).Decode(&status)
		switch {
		case resp.StatusCode == http.StatusNotFound:
			return fmt.Errorf("%w: %s", ErrNotFound, path)
		case status.Reason == "AlreadyExists":
			return fmt.Errorf("%w: %s", errAlreadyExists, path)
		}
		return fmt.Errorf("kubernetes %s %s: %d %s", method, path, resp.StatusCode, status.Message)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// waitFor repete check até ele terminar, falhar ou o contexto acabar.
func (k *Kubernetes) waitFor(ctx context.Context, what string, check func() (bool, error)) error {
	ticker := time.NewTicker(k.poll)
	defer ticker.Stop()
	for {
		done, err := check()
		if err != nil || done {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("esperando %s: %w", what, ctx.Err())
		case <-ticker.C:
		}
	}
}

// ensureClaim cria o disco de uma sandbox; se já existir, usa o que está lá.
func (k *Kubernetes) ensureClaim(ctx context.Context, name, size string, labels map[string]string) error {
	return k.createDisk(ctx, name, size, labels, nil)
}

// createDisk cria um disco na classe geral, vazio ou a partir de source.
func (k *Kubernetes) createDisk(ctx context.Context, name, size string, labels map[string]string, source object) error {
	if k.cfg.SnapshotClass != "" {
		// Só os volumes desta classe de disco aceitam a cópia instantânea.
		labels = maps.Clone(labels)
		if labels == nil {
			labels = map[string]string{}
		}
		labels[snapshotLabel] = k.cfg.SnapshotClass
	}
	return k.createClaim(ctx, name, size, accessOnce, k.cfg.StorageClass, labels, source)
}

// createClaim cria o PVC, vazio ou a partir de source.
func (k *Kubernetes) createClaim(ctx context.Context, name, size, mode, class string, labels map[string]string, source object) error {
	spec := object{"accessModes": []string{mode}, "resources": object{"requests": object{"storage": size}}}
	if class != "" {
		spec["storageClassName"] = class
	}
	if source != nil {
		spec["dataSource"] = source
	}
	err := k.do(ctx, http.MethodPost, k.core("persistentvolumeclaims", ""), object{
		"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": object{"name": name, "labels": labels}, "spec": spec,
	}, nil)
	if errors.Is(err, errAlreadyExists) {
		// O que está sendo removido ainda ocupa o nome, e sumiria debaixo da sandbox.
		if _, _, err = k.claim(ctx, name); errors.Is(err, ErrNotFound) {
			return fmt.Errorf("%w: %s", ErrRemoving, name)
		}
	}
	return err
}

// claim lê o tamanho de um volume, porque a cópia precisa caber no destino, e se
// ele aceita a cópia instantânea. ErrRemoving é o que só espera quem o usa parar.
func (k *Kubernetes) claim(ctx context.Context, name string) (size string, snapshots bool, err error) {
	var claim struct {
		Metadata struct {
			Labels            map[string]string
			DeletionTimestamp string
		}
		Spec struct {
			Resources struct{ Requests struct{ Storage string } }
		}
	}
	err = k.do(ctx, http.MethodGet, k.core("persistentvolumeclaims", name), nil, &claim)
	if err == nil && claim.Metadata.DeletionTimestamp != "" {
		err = fmt.Errorf("%w: %s", ErrRemoving, name)
	}
	snapshots = k.cfg.SnapshotClass != "" && claim.Metadata.Labels[snapshotLabel] == k.cfg.SnapshotClass
	return claim.Spec.Resources.Requests.Storage, snapshots, err
}

// unprivileged são as travas de todo contêiner da plataforma, menos o dockerd.
func unprivileged() object {
	return object{"allowPrivilegeEscalation": false, "capabilities": object{"drop": []string{"ALL"}}}
}

// podSpec é a base endurecida (perfil "restricted") de todo pod da plataforma.
func (k *Kubernetes) podSpec(container object, volumes []object) object {
	container["securityContext"] = unprivileged()
	spec := object{
		"containers": []object{container}, "volumes": volumes,
		"automountServiceAccountToken": false,
		"enableServiceLinks":           false,
		"securityContext": object{
			"runAsNonRoot": true, "runAsUser": sandboxUID, "runAsGroup": sandboxUID, "fsGroup": sandboxUID,
			"fsGroupChangePolicy": "OnRootMismatch",
			"seccompProfile":      object{"type": "RuntimeDefault"},
		},
	}
	if k.cfg.ImagePullSecret != "" {
		spec["imagePullSecrets"] = []object{{"name": k.cfg.ImagePullSecret}}
	}
	if k.cfg.RuntimeClass != "" {
		spec["runtimeClassName"] = k.cfg.RuntimeClass
	}
	return spec
}

// addImages monta cada imagem só para leitura (volume de imagem).
func addImages(pod object, images []imageMount) {
	agent := pod["containers"].([]object)[0]
	for _, m := range images {
		pod["volumes"] = append(pod["volumes"].([]object), object{"name": m.name, "image": object{"reference": m.image, "pullPolicy": "IfNotPresent"}})
		agent["volumeMounts"] = append(agent["volumeMounts"].([]object), object{"name": m.name, "mountPath": m.path, "readOnly": true})
	}
}

func claimVolume(name, claim string) object {
	return object{"name": name, "persistentVolumeClaim": object{"claimName": claim}}
}

// hostAliases resolve os nomes de que a sandbox precisa, na hora de iniciá-la.
func (k *Kubernetes) hostAliases(ctx context.Context) ([]object, error) {
	aliases := []object{}
	for _, host := range k.cfg.Hosts {
		addrs, err := k.lookup(ctx, "ip4", host)
		if err != nil || len(addrs) == 0 {
			return nil, fmt.Errorf("resolvendo %s para a sandbox: %w", host, cmp.Or(err, errNoAddress))
		}
		aliases = append(aliases, object{"ip": addrs[0].Unmap().String(), "hostnames": []string{host}})
	}
	return aliases, nil
}

// memoryRequest é o que o cluster reserva. A microVM ocupa aos poucos toda a
// memória que recebeu e não a devolve: prometer menos que o limite deixaria uma
// sandbox derrubar as outras do mesmo nó.
func (k *Kubernetes) memoryRequest(limitMB int) string {
	if k.cfg.RuntimeClass == "" {
		limitMB /= 2
	}
	return fmt.Sprintf("%dMi", limitMB)
}

// agentResources é o que o agente reserva e pode usar.
func (k *Kubernetes) agentResources(size Size) object {
	cpu, memory, request := k.share(size)
	return object{
		"requests": object{"cpu": "250m", "memory": request},
		"limits":   object{"cpu": cpu, "memory": memory, "ephemeral-storage": agentScratch},
	}
}

func (k *Kubernetes) sandbox(ref string, spec Spec, labels map[string]string, aliases []object) object {
	pod := k.podSpec(object{
		"name": "agentd", "image": spec.Image, "imagePullPolicy": "IfNotPresent",
		"envFrom": []object{{"secretRef": object{"name": ref}}},
		"volumeMounts": []object{
			{"name": "workspace", "mountPath": spec.WorkspaceMount},
			{"name": "home", "mountPath": spec.HomeMount},
		},
		"resources": k.agentResources(spec.size()),
	}, []object{claimVolume("workspace", spec.WorkspaceVolume), claimVolume("home", spec.HomeVolume)})
	if spec.LoginVolume != "" {
		agent := pod["containers"].([]object)[0]
		agent["volumeMounts"] = append(agent["volumeMounts"].([]object), object{"name": loginVolume, "mountPath": spec.LoginMount})
		pod["volumes"] = append(pod["volumes"].([]object), claimVolume(loginVolume, spec.LoginVolume))
		k.preferLoginNode(pod, spec.OwnerID)
	}
	if spec.SlotNode != "" {
		// Depois de criada, não há mais pod com este rótulo, e a preferência não pesa.
		preferNodeOf(pod, slotLabel, spec.SandboxID)
	}
	addImages(pod, spec.imageMounts())
	pod["hostname"] = spec.SandboxID
	pod["hostAliases"] = aliases
	// Nada escuta ali: a consulta falha na hora, em vez de esperar o bloqueio.
	pod["dnsPolicy"] = "None"
	pod["dnsConfig"] = object{"nameservers": []string{"127.0.0.1"}}
	pod["terminationGracePeriodSeconds"] = stopTimeoutSec
	// O processo "pause" vira o PID 1 e recolhe os processos órfãos do agente.
	pod["shareProcessNamespace"] = true
	selector := map[string]string{labelPrefix + "sandbox": spec.SandboxID}
	template := object{"metadata": object{"labels": labels}, "spec": pod}
	addLoginCheck(template, ref, spec.LoginCheck)
	set := object{
		"replicas": 1, "serviceName": ref, "selector": object{"matchLabels": selector}, "template": template,
	}
	if spec.Docker {
		k.addDocker(set, pod, spec)
	}
	return object{
		"apiVersion": "apps/v1", "kind": "StatefulSet",
		"metadata": object{"name": ref, "labels": labels}, "spec": set,
	}
}

const (
	dockerSocketDir = "/run/docker"
	dockerDisk      = "docker"
)

// diskMB é o tamanho de cada disco da sandbox: com Docker são dois.
func diskMB(spec Spec) int {
	if spec.Docker {
		return spec.DiskGB * 512
	}
	return spec.DiskGB * 1024
}

func diskSize(spec Spec) string { return fmt.Sprintf("%dMi", diskMB(spec)) }

// addDocker põe um dockerd ao lado do agente, na mesma microVM. Ele é
// privilegiado, mas só dentro dela: o kernel é o da VM e nenhum dispositivo do
// host é repassado. A política de admissão do chart recusa este pod fora da
// RuntimeClass da plataforma. O agente continua sem root, só com o soquete.
func (k *Kubernetes) addDocker(set, pod object, spec Spec) {
	agent := pod["containers"].([]object)[0]
	socket := object{"name": "docker-socket", "mountPath": dockerSocketDir}
	agent["volumeMounts"] = append(agent["volumeMounts"].([]object), socket)
	agent["env"] = []object{{"name": "DOCKER_HOST", "value": "unix://" + dockerSocketDir + "/docker.sock"}}
	cpu, memory, request := k.share(Size{MemoryMB: spec.MemoryMB, CPUs: spec.CPUs, Docker: true})

	// Só o proxy: as credenciais da sandbox não vão para o dockerd.
	env := []object{}
	for _, name := range []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY"} {
		if v := spec.Env[name]; v != "" {
			env = append(env, object{"name": name, "value": v})
		}
	}
	size := k.cfg.DockerSize
	if spec.DiskGB > 0 {
		size = diskSize(spec)
		env = append(env, object{"name": "MAX_DISK_MB", "value": fmt.Sprint(diskMB(spec))})
	}
	pod["containers"] = []object{agent, {
		"name": "dockerd", "image": k.cfg.DockerImage, "imagePullPolicy": "IfNotPresent", "env": env,
		"securityContext": object{"privileged": true, "runAsNonRoot": false, "runAsUser": 0, "runAsGroup": 0},
		"volumeMounts": []object{
			socket,
			{"name": dockerDisk, "mountPath": "/disk"},
			// No mesmo caminho do agente, para "docker run -v $PWD:..." funcionar.
			{"name": "workspace", "mountPath": spec.WorkspaceMount},
		},
		"readinessProbe": object{
			"exec":          object{"command": []string{"docker", "-H", "unix://" + dockerSocketDir + "/docker.sock", "version"}},
			"periodSeconds": 2, "timeoutSeconds": 5, "failureThreshold": 60,
		},
		"resources": object{
			"requests": object{"cpu": "250m", "memory": request},
			"limits":   object{"cpu": cpu, "memory": memory, "ephemeral-storage": dockerScratch},
		},
	}}
	// Em memória, o soquete existe só dentro da microVM; num volume comum ele
	// passaria pelo host e não funcionaria entre os containers.
	pod["volumes"] = append(pod["volumes"].([]object), object{"name": "docker-socket", "emptyDir": object{"medium": "Memory", "sizeLimit": "1Mi"}})

	// O disco sobrevive à suspensão e é apagado junto com a sandbox.
	claim := object{"accessModes": []string{accessOnce}, "resources": object{"requests": object{"storage": size}}}
	if k.cfg.StorageClass != "" {
		claim["storageClassName"] = k.cfg.StorageClass
	}
	set["volumeClaimTemplates"] = []object{{"metadata": object{"name": dockerDisk}, "spec": claim}}
	set["persistentVolumeClaimRetentionPolicy"] = object{"whenDeleted": "Delete", "whenScaled": "Retain"}
}

// Create cria os volumes (copiando o template, se houver) e sobe a sandbox.
func (k *Kubernetes) Create(ctx context.Context, spec Spec) (string, error) {
	if spec.Docker && (k.cfg.DockerImage == "" || k.cfg.RuntimeClass == "") {
		return "", ErrDockerUnavailable
	}
	spec = spec.stamped()
	aliases, err := k.hostAliases(ctx)
	if err != nil {
		return "", err
	}
	if spec.SlotNode != "" {
		return k.createOnSlot(ctx, spec, aliases)
	}
	labels := sandboxLabels(spec)
	size := k.cfg.WorkspaceSize
	if spec.DiskGB > 0 {
		size = diskSize(spec)
	}
	if spec.TemplateVolume != "" {
		if err := k.copyVolume(ctx, spec.HelperImage, spec.TemplateVolume, spec.WorkspaceVolume, size, labels, ""); err != nil {
			return "", fmt.Errorf("copiando o workspace do blueprint: %w", err)
		}
	} else if err := k.ensureClaim(ctx, spec.WorkspaceVolume, size, labels); err != nil {
		return "", err
	}
	return k.run(ctx, spec, aliases)
}

// Recreate refaz o StatefulSet e o Secret sobre o workspace que já existe. O
// Secret pode ter ficado, com os valores de antes: ele é trocado.
func (k *Kubernetes) Recreate(ctx context.Context, spec Spec) (string, error) {
	if spec.Docker && (k.cfg.DockerImage == "" || k.cfg.RuntimeClass == "") {
		return "", ErrDockerUnavailable
	}
	spec = spec.stamped()
	if err := requireVolume(ctx, k, spec.WorkspaceVolume); err != nil {
		return "", err
	}
	ref, err := k.Find(ctx, spec.SandboxID)
	switch {
	case err == nil: // só os volumes dela sumiram
		if err := k.ensureHomes(ctx, spec); err != nil {
			return ref, err
		}
		return ref, k.start(ctx, ref, spec.size(), spec.LoginCheck)
	case !errors.Is(err, ErrNotFound):
		return "", err
	}
	aliases, err := k.hostAliases(ctx)
	if err != nil {
		return "", err
	}
	secret := k.core("secrets", containerName(spec.SandboxID))
	if err := k.do(ctx, http.MethodDelete, secret, nil, nil); err != nil && !errors.Is(err, ErrNotFound) {
		return "", err
	}
	return k.run(ctx, spec, aliases)
}

// Find confere se o StatefulSet com o nome da sandbox é dela. O namespace já
// separa as instalações.
func (k *Kubernetes) Find(ctx context.Context, sandboxID string) (string, error) {
	ref := containerName(sandboxID)
	var set struct {
		Metadata struct{ Labels map[string]string }
	}
	if err := k.do(ctx, http.MethodGet, k.statefulSet(ref), nil, &set); err != nil {
		return "", err
	}
	if set.Metadata.Labels[labelPrefix+"sandbox"] != sandboxID {
		return "", fmt.Errorf("%w: %s", ErrNameTaken, ref)
	}
	return ref, nil
}

// ensureHomes cria a home e o login, se faltarem.
func (k *Kubernetes) ensureHomes(ctx context.Context, spec Spec) error {
	if err := k.ensureClaim(ctx, spec.HomeVolume, k.cfg.HomeSize, sandboxLabels(spec)); err != nil {
		return err
	}
	if spec.LoginVolume == "" {
		return nil
	}
	owner := map[string]string{labelPrefix + "owner": spec.OwnerID}
	return k.createClaim(ctx, spec.LoginVolume, k.cfg.LoginSize, k.cfg.LoginAccessMode, k.cfg.LoginStorageClass, owner, nil)
}

// run cria a home e o login, se faltarem, e sobe a sandbox.
func (k *Kubernetes) run(ctx context.Context, spec Spec, aliases []object) (string, error) {
	ref, born, err := k.launch(ctx, spec, aliases)
	if err != nil {
		return "", err
	}
	return k.settle(ctx, ref, false, k.waitReady(ctx, ref, born))
}

// launch é run sem esperar.
func (k *Kubernetes) launch(ctx context.Context, spec Spec, aliases []object) (string, birth, error) {
	ref, labels := containerName(spec.SandboxID), sandboxLabels(spec)
	if err := k.ensureHomes(ctx, spec); err != nil {
		return "", birth{}, err
	}
	// As variáveis têm credenciais: ficam num Secret, não na definição do pod.
	secret := object{
		"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
		"metadata": object{"name": ref, "labels": labels}, "stringData": spec.Env,
	}
	err := k.do(ctx, http.MethodPost, k.core("secrets", ""), secret, nil)
	if errors.Is(err, errAlreadyExists) {
		// Sem o StatefulSet, é o resto de uma criação que uma queda interrompeu, com credenciais
		// que não valem mais.
		if _, findErr := k.Find(ctx, spec.SandboxID); errors.Is(findErr, ErrNotFound) {
			if err = k.do(ctx, http.MethodDelete, k.core("secrets", ref), nil, nil); err == nil {
				err = k.do(ctx, http.MethodPost, k.core("secrets", ""), secret, nil)
			}
		}
	}
	if err != nil {
		return "", birth{}, err
	}
	var set setState
	if spec.LoginCheck != nil {
		err = k.putLoginSecret(ctx, ref, labels, spec.LoginCheck)
	}
	if err == nil {
		err = k.do(ctx, http.MethodPost, k.statefulSet(""), k.sandbox(ref, spec, labels, aliases), &set)
	}
	if err != nil {
		undo := context.WithoutCancel(ctx)
		_ = k.do(undo, http.MethodDelete, k.core("secrets", ref), nil, nil)
		_ = k.dropLoginSecret(undo, ref)
		return "", birth{}, err
	}
	return ref, birth{check: spec.LoginCheck, uid: set.Metadata.UID}, nil
}

type terminated struct {
	ExitCode int
	Message  string
}

type containerState struct {
	Waiting    *struct{ Reason, Message string }
	Terminated *terminated
}

type containerStatus struct {
	Name             string
	Ready            bool
	State, LastState containerState
}

type podStatus struct {
	Metadata struct {
		DeletionTimestamp string
		Annotations       map[string]string
	}
	Spec   struct{ NodeName string }
	Status struct {
		Phase                 string
		Conditions            []struct{ Type, Status, Reason, Message string }
		InitContainerStatuses []containerStatus
		ContainerStatuses     []containerStatus
	}
}

// fatalWait diz se a espera de um container não se resolve sozinha.
func fatalWait(reason string) bool {
	switch reason {
	case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull", "CreateContainerConfigError", "CrashLoopBackOff":
		return true
	}
	return false
}

// waitReady espera o pod; erros que não se resolvem sozinhos falham na hora.
//
// Com a conferência do login, só vale o pod que nasceu dela. O StatefulSet não troca sozinho um
// que está parado numa conferência antiga: por isso ele é apagado aqui.
func (k *Kubernetes) waitReady(ctx context.Context, ref string, born birth) error {
	limit := k.cfg.StartTimeout
	if born.check != nil {
		limit += k.loginCheck
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	noRoom := ""
	err := k.waitFor(ctx, "a sandbox iniciar", func() (bool, error) {
		var pod podStatus
		err := k.do(ctx, http.MethodGet, k.core("pods", ref+"-0"), nil, &pod)
		if errors.Is(err, ErrNotFound) {
			return false, k.deniedNow(ctx, born)
		}
		if err != nil {
			return false, err
		}
		noRoom = ""
		if pod.Metadata.DeletionTimestamp != "" {
			return false, nil // é o anterior, que ainda está saindo
		}
		if born.check != nil {
			if pod.Metadata.Annotations[loginCheckStamp] != born.check.stamp {
				err := k.do(ctx, http.MethodDelete, k.core("pods", ref+"-0"), nil, nil)
				if errors.Is(err, ErrNotFound) {
					err = nil
				}
				return false, err
			}
			if err := pod.loginProblem(); err != nil {
				return false, err
			}
		}
		for _, c := range pod.Status.Conditions {
			if c.Type == "PodScheduled" && c.Reason == "Unschedulable" {
				noRoom = c.Message
			}
		}
		ready := len(pod.Status.ContainerStatuses) > 0
		for _, c := range pod.Status.ContainerStatuses {
			ready = ready && c.Ready
			if w := c.State.Waiting; w != nil {
				if fatalWait(w.Reason) {
					return false, fmt.Errorf("a sandbox não iniciou: %s: %s", w.Reason, w.Message)
				}
			}
		}
		return ready, nil
	})
	if err != nil && noRoom != "" {
		return fmt.Errorf("o cluster não tem espaço para a sandbox (%s): %w", noRoom, err)
	}
	return k.explainHeld(ctx, ref+"-0", false, err)
}

func (k *Kubernetes) waitGone(ctx context.Context, pod string) error {
	return k.waitFor(ctx, "a sandbox parar", func() (bool, error) {
		err := k.do(ctx, http.MethodGet, k.core("pods", pod), nil, nil)
		if errors.Is(err, ErrNotFound) {
			return true, nil
		}
		return false, err
	})
}

func (k *Kubernetes) patchSet(ctx context.Context, ref string, spec object) error {
	return k.do(ctx, http.MethodPatch, k.statefulSet(ref), object{"spec": spec}, nil)
}

// share é o que cada container recebe: com Docker, o agente e o dockerd ficam com
// metade cada um.
func (k *Kubernetes) share(size Size) (cpu, memory, request string) {
	cpu, mb := fmt.Sprint(size.CPUs), size.MemoryMB
	if size.Docker {
		cpu, mb = fmt.Sprintf("%dm", size.CPUs*500), mb/2
	}
	return cpu, fmt.Sprintf("%dMi", mb), k.memoryRequest(mb)
}

// resize muda os recursos da sandbox parada. O strategic merge junta os
// containers pelo nome; o merge patch trocaria a lista inteira.
func (k *Kubernetes) resize(ctx context.Context, ref string, size Size) error {
	cpu, memory, request := k.share(size)
	resources := object{"requests": object{"memory": request}, "limits": object{"cpu": cpu, "memory": memory}}
	containers := []object{{"name": "agentd", "resources": resources}}
	if size.Docker {
		containers = append(containers, object{"name": "dockerd", "resources": resources})
	}
	spec := object{"template": object{"spec": object{"containers": containers}}}
	return k.send(ctx, http.MethodPatch, k.statefulSet(ref), "application/strategic-merge-patch+json", object{"spec": spec}, nil)
}

func (k *Kubernetes) Start(ctx context.Context, ref string, size Size) error {
	return k.start(ctx, ref, size, nil)
}

// start liga a sandbox com a conferência do login, ou, com nil, sem nenhuma. A que é recusada
// fica parada, e o disco do Docker, que sairia com o StatefulSet, continua lá.
func (k *Kubernetes) start(ctx context.Context, ref string, size Size, check *LoginCheck) error {
	if size != (Size{}) {
		if err := k.resize(ctx, ref, size); err != nil {
			return fmt.Errorf("mudando os recursos da sandbox: %w", err)
		}
	}
	// Os endereços podem ter mudado enquanto a sandbox estava suspensa.
	aliases, err := k.hostAliases(ctx)
	if err != nil {
		return err
	}
	var set setState
	if err := k.do(ctx, http.MethodGet, k.statefulSet(ref), nil, &set); err != nil {
		return err
	}
	born := birth{uid: set.Metadata.UID}
	if set.hasLogin() {
		born.check = check.stamped()
	}
	if err := k.patchLoginCheck(ctx, ref, set, born.check); err != nil {
		return err
	}
	born.denied, _ = k.denials(ctx, born.uid)
	template := object{"spec": object{"hostAliases": aliases}}
	if err := k.patchSet(ctx, ref, object{"replicas": 1, "template": template}); err != nil {
		return err
	}
	_, err = k.settle(ctx, ref, true, k.waitReady(ctx, ref, born))
	return err
}

// Stop encerra o pod com SIGTERM e espera: o agentd usa esse tempo para salvar o WIP.
func (k *Kubernetes) Stop(ctx context.Context, ref string) error {
	if err := k.patchSet(ctx, ref, object{"replicas": 0}); err != nil {
		return err
	}
	if err := k.waitGone(ctx, ref+"-0"); err != nil {
		return err
	}
	k.uncheck(ctx, ref)
	return nil
}

// Delete remove o StatefulSet e o Secret; só volta quando o pod liberou os volumes.
func (k *Kubernetes) Delete(ctx context.Context, ref string) error {
	secretErr := cmp.Or(k.dropLoginSecret(ctx, ref), k.do(ctx, http.MethodDelete, k.core("secrets", ref), nil, nil))
	if err := k.do(ctx, http.MethodDelete, k.statefulSet(ref), object{"propagationPolicy": "Background"}, nil); err != nil {
		return err
	}
	if secretErr != nil && !errors.Is(secretErr, ErrNotFound) {
		return secretErr
	}
	return k.waitGone(ctx, ref+"-0")
}

func (k *Kubernetes) DeleteVolume(ctx context.Context, name string) error {
	err := k.do(ctx, http.MethodDelete, k.core("persistentvolumeclaims", name), nil, nil)
	if k.cfg.SnapshotClass == "" {
		return err
	}
	// O snapshot de uma cópia que uma queda interrompeu: sem isto, ninguém o apagaria.
	left := k.do(ctx, http.MethodDelete, k.snapshots(copySnapshot(name)), nil, nil)
	if left != nil && !errors.Is(left, ErrNotFound) {
		return fmt.Errorf("apagando o snapshot da cópia: %w", left)
	}
	return err
}

// copySnapshot é o snapshot de onde nasce a cópia instantânea chamada volume.
func copySnapshot(volume string) string { return "ra-copy-" + volume }

// VolumeExists informa se o PVC existe.
func (k *Kubernetes) VolumeExists(ctx context.Context, name string) (bool, error) {
	_, _, err := k.claim(ctx, name)
	return exists(err)
}

// Stopped olha o que foi pedido, e não os pods: o cluster repõe um que sumiu, e
// isso pode demorar.
func (k *Kubernetes) Stopped(ctx context.Context, ref string) (bool, error) {
	var set struct{ Spec struct{ Replicas *int } }
	if err := k.do(ctx, http.MethodGet, k.statefulSet(ref), nil, &set); err != nil {
		return false, err
	}
	return set.Spec.Replicas != nil && *set.Spec.Replicas == 0, nil
}

func (k *Kubernetes) Running(ctx context.Context, ref string) (bool, error) {
	var set struct{ Status struct{ ReadyReplicas int } }
	if err := k.do(ctx, http.MethodGet, k.statefulSet(ref), nil, &set); err != nil {
		return false, err
	}
	return set.Status.ReadyReplicas > 0, nil
}

// kubeCopyScript copia item a item: sem ser root, não dá para preservar os
// atributos da raiz do volume, que pertence ao cluster.
const kubeCopyScript = `cd /from && find . -mindepth 1 -maxdepth 1 ! -name lost+found -exec cp -a -t /to {} +`

// InstantCopy informa se copiar um volume não gasta tempo nem disco.
func (k *Kubernetes) InstantCopy() bool { return k.cfg.SnapshotClass != "" }

// CopyVolume copia from → to.
func (k *Kubernetes) CopyVolume(ctx context.Context, image, from, to string) error {
	return k.copyVolume(ctx, image, from, to, "", nil, "")
}

// SnapshotVolume verifica credenciais e copia from → to. Em caso de falha, o
// volume de destino é removido.
func (k *Kubernetes) SnapshotVolume(ctx context.Context, image, from, to string) error {
	err := k.copyVolume(ctx, image, from, to, "", map[string]string{labelPrefix + "template": "true"}, scanScript)
	if err != nil {
		_ = k.DeleteVolume(context.WithoutCancel(ctx), to)
	}
	return err
}

// VolumeSize é o tamanho do disco pedido para o volume.
func (k *Kubernetes) VolumeSize(ctx context.Context, _, name string) (int64, error) {
	size, _, err := k.claim(ctx, name)
	if errors.Is(err, ErrNotFound) {
		return 0, fmt.Errorf("%w: %s", ErrVolumeMissing, name)
	}
	if err != nil {
		return 0, err
	}
	return quantity(size)
}

// quantity lê um tamanho do Kubernetes, como 10Gi.
func quantity(s string) (int64, error) {
	units := map[string]float64{"": 1, "k": 1e3, "M": 1e6, "G": 1e9, "T": 1e12, "Ki": 1 << 10, "Mi": 1 << 20, "Gi": 1 << 30, "Ti": 1 << 40}
	number := strings.TrimRight(s, "kKMGTi")
	n, err := strconv.ParseFloat(number, 64)
	unit, ok := units[s[len(number):]]
	if err != nil || !ok {
		return 0, fmt.Errorf("tamanho de volume ilegível: %q", s)
	}
	return int64(n * unit), nil
}

// copyVolume copia from → to, com size (vazio, o da origem), depois que check
// aprova o conteúdo. Usa a cópia instantânea quando o disco aceita e, se ela
// falhar, copia os arquivos.
func (k *Kubernetes) copyVolume(ctx context.Context, image, from, to, size string, labels map[string]string, check string) error {
	fromSize, snapshots, err := k.claim(ctx, from)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: %s", ErrVolumeMissing, from)
	}
	if err != nil {
		return err
	}
	if size == "" {
		size = fromSize
	}
	if snapshots && size == fromSize {
		code, err := k.cloneVolume(ctx, image, from, to, size, labels, check)
		if err == nil {
			return copyResult(code)
		}
		slog.WarnContext(ctx, "cópia instantânea falhou; copiando os arquivos", "origem", from, "erro", err)
		if err := k.dropClaim(ctx, to); err != nil {
			return err
		}
	}
	if err := k.ensureClaim(ctx, to, size, labels); err != nil {
		return err
	}
	if check != "" {
		check += spaceScript(1, 0) // o destino é um disco só dele
	}
	code, err := k.runHelper(ctx, image, check+kubeCopyScript, from, to)
	if err != nil {
		return err
	}
	return copyResult(code)
}

func copyResult(code int) error {
	switch code {
	case 0:
		return nil
	case credentialsExit:
		return ErrCredentialsFound
	case noSpaceExit:
		return ErrNoSpace
	}
	return fmt.Errorf("cópia do volume terminou com código %d", code)
}

// cloneVolume cria to a partir de um snapshot de from: os dois dividem os mesmos
// blocos no disco, e só o que mudar depois ocupa espaço novo.
func (k *Kubernetes) cloneVolume(ctx context.Context, image, from, to, size string, labels map[string]string, check string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	snapshot := copySnapshot(to)
	err := k.do(ctx, http.MethodPost, k.snapshots(""), object{
		"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshot", "metadata": object{"name": snapshot},
		"spec": object{"volumeSnapshotClassName": k.cfg.SnapshotClass, "source": object{"persistentVolumeClaimName": from}},
	}, nil)
	if err != nil && !errors.Is(err, errAlreadyExists) {
		return 0, err
	}
	defer func() { _ = k.do(context.WithoutCancel(ctx), http.MethodDelete, k.snapshots(snapshot), nil, nil) }()
	err = k.waitFor(ctx, "o snapshot do volume", func() (bool, error) {
		var s struct{ Status struct{ ReadyToUse bool } }
		err := k.do(ctx, http.MethodGet, k.snapshots(snapshot), nil, &s)
		return s.Status.ReadyToUse, err
	})
	if err != nil {
		return 0, err
	}
	source := object{"apiGroup": "snapshot.storage.k8s.io", "kind": "VolumeSnapshot", "name": snapshot}
	if err := k.createDisk(ctx, to, size, labels, source); err != nil {
		return 0, err
	}
	// O disco só é criado quando um pod o usa. Aproveita para conferir a cópia.
	return k.runHelper(ctx, image, check+"true", to, "")
}

// dropClaim apaga um volume e espera ele sumir, para o nome poder ser usado.
func (k *Kubernetes) dropClaim(ctx context.Context, name string) error {
	if err := k.DeleteVolume(ctx, name); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return k.waitFor(ctx, "o volume ser removido", func() (bool, error) {
		_, _, err := k.claim(ctx, name)
		if errors.Is(err, ErrNotFound) {
			return true, nil
		}
		if errors.Is(err, ErrRemoving) {
			err = nil
		}
		return false, err
	})
}

func (k *Kubernetes) snapshots(name string) string {
	return "/apis/snapshot.storage.k8s.io/v1/namespaces/" + url.PathEscape(k.cfg.Namespace) + "/volumesnapshots" + suffix(name)
}

func helperResources() object {
	return object{
		"requests": object{"cpu": "100m", "memory": "64Mi"},
		"limits":   object{"cpu": "1", "memory": "512Mi"},
	}
}

// runHelper roda um script num pod temporário com os volumes em /from (somente
// leitura) e /to, se houver. Sem o rótulo de sandbox, a política de rede o deixa isolado.
func (k *Kubernetes) runHelper(ctx context.Context, image, script, from, to string) (int, error) {
	code, _, err := k.runHelperOutput(ctx, image, script, from, to, "")
	return code, err
}

// runHelperOutput é runHelper com o que o script escreveu em /dev/termination-log. Com
// loginOwner, prefere o nó das sandboxes dessa pessoa.
func (k *Kubernetes) runHelperOutput(ctx context.Context, image, script, from, to, loginOwner string) (int, string, error) {
	name := "ra-helper-" + ids.Hex(5)
	volumes, mounts := []object{claimVolume("from", from)}, []object{{"name": "from", "mountPath": "/from", "readOnly": true}}
	if to != "" {
		volumes, mounts = append(volumes, claimVolume("to", to)), append(mounts, object{"name": "to", "mountPath": "/to"})
	}
	pod := k.podSpec(object{
		"name": "helper", "image": image, "imagePullPolicy": "IfNotPresent",
		"command":      []string{"sh", "-c", script},
		"volumeMounts": mounts,
		"resources":    helperResources(),
	}, volumes)
	pod["restartPolicy"] = "Never"
	pod["activeDeadlineSeconds"] = helperTimeoutSec
	k.preferLoginNode(pod, loginOwner)
	err := k.do(ctx, http.MethodPost, k.core("pods", ""), object{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": object{"name": name, "labels": map[string]string{labelPrefix + "helper": "copy-volume"}}, "spec": pod,
	}, nil)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = k.do(context.WithoutCancel(ctx), http.MethodDelete, k.core("pods", name), nil, nil) }()

	code, message := 0, ""
	err = k.waitFor(ctx, "o pod auxiliar", func() (bool, error) {
		var p podStatus
		if err := k.do(ctx, http.MethodGet, k.core("pods", name), nil, &p); err != nil {
			return false, err
		}
		if cs := p.Status.ContainerStatuses; len(cs) > 0 && cs[0].State.Terminated != nil {
			message = cs[0].State.Terminated.Message
		}
		switch p.Status.Phase {
		case "Succeeded":
			return true, nil
		case "Failed":
			code = 1
			if cs := p.Status.ContainerStatuses; len(cs) > 0 && cs[0].State.Terminated != nil {
				code = cs[0].State.Terminated.ExitCode
			}
			return true, nil
		}
		return false, nil
	})
	return code, message, k.explainHeld(ctx, name, loginOwner != "", err)
}
