package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"remote-agents/internal/protocol"
)

var (
	errLoginHeld = errors.New("o volume com o login dos agentes está preso a outro nó do cluster. " +
		"Provavelmente outra sandbox da mesma pessoa está ligada lá: suspenda-a e tente de novo. " +
		"Se não há outra ligada, o nó pode ter caído ou o disco ainda não foi solto: tente em alguns minutos. " +
		"Para quem administra: ligar sandboxes da mesma pessoa em nós diferentes pede um volume de login ReadWriteMany, e o criado antes de mudar o modo continua ReadWriteOnce até ser trocado")
	errVolumeHeld = errors.New("um disco da sandbox ainda está preso a outro nó do cluster. Tente de novo em alguns minutos; " +
		"se continuar, quem administra precisa ver o que o segura")
)

// eventsTimeout limita a busca do motivo, feita depois que o prazo acabou.
const eventsTimeout = 5 * time.Second

// preferLoginNode prefere o nó em que a pessoa já tem sandboxes: com ReadWriteOnce, é o
// único que monta o login dela. Não exige: sem espaço lá, exigir impediria de ligar também
// quando o login já está livre.
func (k *Kubernetes) preferLoginNode(pod object, ownerID string) {
	if ownerID == "" || k.cfg.LoginAccessMode != accessOnce {
		return
	}
	preferNodeOf(pod, labelPrefix+"owner", ownerID)
}

const nodeTopology = "kubernetes.io/hostname"

// preferNodeOf faz o pod preferir o nó dos que têm o rótulo, sem exigir.
func preferNodeOf(pod object, label, value string) {
	const rule = "preferredDuringSchedulingIgnoredDuringExecution"
	if pod["affinity"] == nil {
		pod["affinity"] = object{"podAffinity": object{rule: []object{}}}
	}
	near := pod["affinity"].(object)["podAffinity"].(object)
	near[rule] = append(near[rule].([]object), object{
		"weight": 100,
		"podAffinityTerm": object{
			"topologyKey":   nodeTopology,
			"labelSelector": object{"matchLabels": map[string]string{label: value}},
		},
	})
}

// explainHeld troca o prazo esgotado de um pod pelo motivo, se ele esperava um volume
// conectado a outro nó. onlyLogin diz que o pod só monta o login.
func (k *Kubernetes) explainHeld(ctx context.Context, pod string, onlyLogin bool, err error) error {
	if !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if reason := k.heldReason(ctx, pod, onlyLogin); reason != nil {
		return fmt.Errorf("%w: %w", reason, err)
	}
	return err
}

// heldReason diz se o pod espera um volume conectado a outro nó; nil, não ou não se sabe. Tem um
// prazo próprio, porque o de quem pergunta costuma já ter acabado.
func (k *Kubernetes) heldReason(ctx context.Context, pod string, onlyLogin bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), eventsTimeout)
	defer cancel()
	name, held := k.heldVolume(ctx, pod)
	switch {
	case !held:
		return nil
	case onlyLogin || name == loginVolume:
		return errLoginHeld
	}
	return errVolumeHeld
}

// heldVolume diz se o pod espera um volume conectado a outro nó, e o nome dele no pod, se
// der para saber. Sem os eventos, o motivo fica desconhecido.
func (k *Kubernetes) heldVolume(ctx context.Context, name string) (volume string, held bool) {
	var pod struct {
		Metadata struct{ UID string }
		Spec     struct {
			Volumes []struct {
				Name                  string
				PersistentVolumeClaim struct{ ClaimName string }
			}
		}
	}
	if k.do(ctx, http.MethodGet, k.core("pods", name), nil, &pod) != nil {
		return "", false
	}
	var events struct {
		Items []podEvent
	}
	// Pelo uid: o pod de antes tinha o mesmo nome, e os eventos dele ainda estão lá.
	if k.do(ctx, http.MethodGet, k.podEvents(pod.Metadata.UID), nil, &events) != nil {
		return "", false
	}
	waiting := heldDisks(events.Items)
	if len(waiting) == 0 {
		return "", false
	}
	for _, v := range pod.Spec.Volumes {
		if v.PersistentVolumeClaim.ClaimName == "" {
			continue
		}
		var claim struct{ Spec struct{ VolumeName string } }
		err := k.do(ctx, http.MethodGet, k.core("persistentvolumeclaims", v.PersistentVolumeClaim.ClaimName), nil, &claim)
		if err == nil && waiting[claim.Spec.VolumeName] {
			return v.Name, true
		}
	}
	return "", true
}

// heldDisks são os discos que o pod espera outro nó soltar.
func heldDisks(events []podEvent) map[string]bool {
	waiting := map[string]bool{}
	for _, e := range events {
		if e.Reason == "FailedAttachVolume" && strings.Contains(e.Message, "Multi-Attach") {
			waiting[quoted(e.Message)] = true
		}
	}
	for _, e := range events {
		if e.Reason == "SuccessfulAttachVolume" {
			delete(waiting, quoted(e.Message)) // o outro nó o soltou a tempo: o que faltou foi outra coisa
		}
	}
	return waiting
}

// quoted é o primeiro trecho entre aspas: nos eventos de volume, o nome do disco.
func quoted(message string) string {
	_, rest, _ := strings.Cut(message, `"`)
	name, _, _ := strings.Cut(rest, `"`)
	return name
}

// loginOwner é a pessoa do volume de login. found é falso se ele não existe.
func (k *Kubernetes) loginOwner(ctx context.Context, volume string) (owner string, found bool, err error) {
	if found, err := k.VolumeExists(ctx, volume); err != nil || !found {
		return "", false, err
	}
	var claim struct {
		Metadata struct{ Labels map[string]string }
	}
	err = k.do(ctx, http.MethodGet, k.core("persistentvolumeclaims", volume), nil, &claim)
	return claim.Metadata.Labels[labelPrefix+"owner"], err == nil, err
}

var _ StartBudgeter = (*Kubernetes)(nil)

// StartBudget é o máximo que uma sandbox leva para ligar, com os prazos de k. Criar pode perder uma
// vaga pronta e confere o login no próprio pod; a troca de sandbox não usa vagas e confere num
// pod auxiliar. Quem chama dá à operação inteira mais que isto.
func (k *Kubernetes) StartBudget() time.Duration {
	create := k.slotVacated + k.slotPlaced + k.slotUndone + k.cfg.StartLimit + loginWithdrawn
	return max(create, k.loginsWait()+k.cfg.StartLimit)
}

// loginsWait é quanto o pod auxiliar espera. Ele também pode ser o primeiro num nó recém
// criado: o que se dá a mais para a sandbox iniciar vale para ele.
func (k *Kubernetes) loginsWait() time.Duration {
	return loginsTimeout + max(0, k.cfg.StartTimeout-DefaultStartTimeout)
}

// SavedLogins lê os logins do volume da pessoa. A resposta sai na mensagem de término do pod.
func (k *Kubernetes) SavedLogins(ctx context.Context, image, volume string) ([]protocol.SavedLogin, error) {
	ctx, cancel := context.WithTimeout(ctx, k.loginsWait())
	defer cancel()
	owner, found, err := k.loginOwner(ctx, volume)
	if err != nil || !found {
		return nil, err
	}
	code, out, err := k.runHelperOutput(ctx, image, loginsScript+" > /dev/termination-log", volume, "", owner)
	if err != nil {
		return nil, err
	}
	return parseLogins(code, []byte(out))
}

// EraseLogin apaga um login do volume da pessoa.
func (k *Kubernetes) EraseLogin(ctx context.Context, image, volume string, login protocol.SavedLogin) error {
	ctx, cancel := context.WithTimeout(ctx, k.loginsWait())
	defer cancel()
	owner, found, err := k.loginOwner(ctx, volume)
	if err != nil || !found {
		return err
	}
	code, _, err := k.runHelperOutput(ctx, image, eraseLoginScript(login), volume, volume, owner)
	return erased(code, err)
}
