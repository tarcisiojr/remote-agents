package provider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const (
	// loginCheckName é o initContainer que confere o login. A política de admissão do chart só
	// aceita este nome.
	loginCheckName = "login"
	loginCheckKey  = "known"
	// loginCheckStamp é a anotação com LoginCheck.stamp.
	loginCheckStamp = labelPrefix + "login-check"
	// loginWithdrawn limita desligar a sandbox recusada.
	loginWithdrawn = 20 * time.Second
)

const checkLoginsScript = "exec " + agentdPath + " " + protocol.CheckLoginsCommand + " /from > /dev/termination-log"

// errPodDenied é a política do cluster que não deixou o pod nascer.
var errPodDenied = errors.New("o cluster recusou o pod da sandbox. Se a plataforma está sendo atualizada, tente de novo em alguns minutos; " +
	"se continuar, quem administra precisa ver a política que o recusou")

// loginSecret é à parte do Secret do ambiente, que o agente recebe inteiro.
func loginSecret(ref string) string { return ref + "-login" }

// ChecksLogins é sempre verdadeiro no Kubernetes.
func (k *Kubernetes) ChecksLogins() bool { return true }

// stamped é a conferência com uma marca nova. Sem volume de login não há o que conferir.
func (s Spec) stamped() Spec {
	if s.LoginVolume == "" {
		s.LoginCheck = nil
	}
	s.LoginCheck = s.LoginCheck.stamped()
	return s
}

func (c *LoginCheck) stamped() *LoginCheck {
	if c == nil {
		return nil
	}
	return &LoginCheck{Image: c.Image, Known: c.Known, stamp: ids.Hex(8)}
}

// loginContainer monta só o login, e só para leitura. Ele não recebe o Secret do ambiente.
func loginContainer(ref string, check *LoginCheck) object {
	return object{
		"name": loginCheckName, "image": check.Image, "imagePullPolicy": "IfNotPresent",
		"command": []string{"sh", "-c", checkLoginsScript},
		"env": []object{{"name": protocol.KnownLoginsEnv, "valueFrom": object{
			"secretKeyRef": object{"name": loginSecret(ref), "key": loginCheckKey}}}},
		"volumeMounts":    []object{{"name": loginVolume, "mountPath": "/from", "readOnly": true}},
		"securityContext": unprivileged(),
		"resources":       helperResources(),
	}
}

// addLoginCheck põe a conferência na definição de uma sandbox nova.
func addLoginCheck(template object, ref string, check *LoginCheck) {
	if check == nil {
		return
	}
	template["metadata"].(object)["annotations"] = map[string]string{loginCheckStamp: check.stamp}
	template["spec"].(object)["initContainers"] = []object{loginContainer(ref, check)}
}

// dropLoginSecret apaga as contas aceitas da sandbox, se houver.
func (k *Kubernetes) dropLoginSecret(ctx context.Context, ref string) error {
	err := k.do(ctx, http.MethodDelete, k.core("secrets", loginSecret(ref)), nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// putLoginSecret grava as contas aceitas de agora. O control plane não pode ler nem mudar
// Secrets: o de antes sai, e outro entra.
func (k *Kubernetes) putLoginSecret(ctx context.Context, ref string, labels map[string]string, check *LoginCheck) error {
	err := k.dropLoginSecret(ctx, ref)
	if err == nil {
		err = k.do(ctx, http.MethodPost, k.core("secrets", ""), object{
			"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
			"metadata": object{"name": loginSecret(ref), "labels": labels}, "stringData": map[string]string{loginCheckKey: check.Known},
		}, nil)
	}
	if err != nil {
		return fmt.Errorf("guardando as contas aceitas da sandbox: %w", err)
	}
	return nil
}

// setState é o que importa da definição de uma sandbox que já existe.
type setState struct {
	Metadata struct {
		UID    string
		Labels map[string]string
	}
	Spec struct {
		Template struct {
			Spec struct {
				Volumes        []struct{ Name string }
				InitContainers []struct{ Name string }
			}
		}
	}
}

func (s setState) hasLogin() bool {
	for _, v := range s.Spec.Template.Spec.Volumes {
		if v.Name == loginVolume {
			return true
		}
	}
	return false
}

func (s setState) checksLogin() bool {
	for _, c := range s.Spec.Template.Spec.InitContainers {
		if c.Name == loginCheckName {
			return true
		}
	}
	return false
}

// patchLoginCheck põe a conferência na sandbox que existe ou, com nil, a tira. O strategic merge
// junta os contêineres pelo nome.
func (k *Kubernetes) patchLoginCheck(ctx context.Context, ref string, set setState, check *LoginCheck) error {
	var stamp any
	container := object{"name": loginCheckName, "$patch": "delete"}
	if check != nil {
		stamp, container = check.stamp, loginContainer(ref, check)
		if err := k.putLoginSecret(ctx, ref, set.Metadata.Labels, check); err != nil {
			return err
		}
	} else if !set.checksLogin() {
		return nil
	}
	template := object{
		"metadata": object{"annotations": object{loginCheckStamp: stamp}},
		"spec":     object{"initContainers": []object{container}},
	}
	err := k.send(ctx, http.MethodPatch, k.statefulSet(ref), "application/strategic-merge-patch+json", object{"spec": object{"template": template}}, nil)
	if err != nil {
		return fmt.Errorf("mudando a conferência do login da sandbox: %w", err)
	}
	if check == nil {
		return k.dropLoginSecret(ctx, ref)
	}
	return nil
}

// uncheck tira a conferência da sandbox parada. Uma versão anterior da plataforma, depois de um
// rollback, não saberia trocar a lista de contas, e a política de admissão dela recusaria o pod.
func (k *Kubernetes) uncheck(ctx context.Context, ref string) {
	var set setState
	err := k.do(ctx, http.MethodGet, k.statefulSet(ref), nil, &set)
	if err == nil {
		err = k.patchLoginCheck(ctx, ref, set, nil)
	}
	if err != nil {
		slog.WarnContext(ctx, "a conferência do login ficou na sandbox parada; a próxima vez que ela ligar a troca", "sandbox", ref, "erro", err)
	}
}

// StartChecked é Start com a conferência do login.
func (k *Kubernetes) StartChecked(ctx context.Context, ref string, size Size, check LoginCheck) error {
	return k.start(ctx, ref, size, &check)
}

// loginState é o contêiner da conferência no pod.
func (p podStatus) loginState() (state containerState, found bool) {
	for _, c := range p.Status.InitContainerStatuses {
		if c.Name != loginCheckName {
			continue
		}
		// Depois de uma falha, o cluster o roda de novo, e o resultado passa para LastState.
		if c.State.Terminated == nil && c.LastState.Terminated != nil {
			c.State.Terminated = c.LastState.Terminated
		}
		return c.State, true
	}
	return containerState{}, false
}

// checkedLogins lê o resultado da conferência que terminou.
func (t *terminated) checkedLogins() ([]protocol.SavedLogin, error) {
	if t.ExitCode != 0 && t.ExitCode != protocol.LoginRefusedExit {
		return nil, fmt.Errorf("%w: terminou com código %d", ErrLoginUnread, t.ExitCode)
	}
	logins, err := parseLogins(0, []byte(t.Message))
	if err != nil || logins == nil { // o erro do JSON não vai adiante: pode citar o que foi lido
		return nil, fmt.Errorf("%w: o que ela escreveu falta ou está ilegível", ErrLoginUnread)
	}
	if t.ExitCode != 0 {
		return logins, &LoginRefusedError{Logins: logins}
	}
	return logins, nil
}

// loginProblem é a conferência que não aprovou, ou que não vai terminar.
func (p podStatus) loginProblem() error {
	state, _ := p.loginState()
	if t := state.Terminated; t != nil {
		if t.ExitCode == 0 {
			return nil // a mensagem é lida com o pod pronto
		}
		_, err := t.checkedLogins()
		return err
	}
	if w := state.Waiting; w != nil && fatalWait(w.Reason) {
		return fmt.Errorf("%w: %s: %s", ErrLoginUnread, w.Reason, w.Message)
	}
	return nil
}

// CheckedLogins lê a mensagem de término da conferência.
func (k *Kubernetes) CheckedLogins(ctx context.Context, ref string) ([]protocol.SavedLogin, bool, error) {
	var pod podStatus
	if err := k.do(ctx, http.MethodGet, k.core("pods", ref+"-0"), nil, &pod); err != nil {
		return nil, false, err
	}
	if pod.Metadata.Annotations[loginCheckStamp] == "" {
		return nil, false, nil
	}
	state, _ := pod.loginState()
	if state.Terminated == nil {
		return nil, true, fmt.Errorf("%w: ela não terminou", ErrLoginUnread)
	}
	logins, err := state.Terminated.checkedLogins()
	return logins, true, err
}

// Withdraw apaga o pod quase sem prazo: nada do que o agente fez ali interessa. Zero o tiraria
// da API antes de ele sair do nó.
func (k *Kubernetes) Withdraw(ctx context.Context, ref string, keep bool) error {
	// O prazo da operação pode ter acabado, e ela não pode ficar ligada por isso.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loginWithdrawn)
	defer cancel()
	gone := func(path string, options any) error {
		if err := k.do(ctx, http.MethodDelete, path, options, nil); !errors.Is(err, ErrNotFound) {
			return err
		}
		return nil
	}
	var err error
	if keep {
		err = k.patchSet(ctx, ref, object{"replicas": 0})
	} else {
		err = gone(k.statefulSet(ref), object{"propagationPolicy": "Background"})
	}
	if err == nil {
		err = gone(k.core("pods", ref+"-0"), object{"gracePeriodSeconds": 1})
	}
	if err == nil {
		err = k.waitGone(ctx, ref+"-0")
	}
	if err != nil {
		return fmt.Errorf("desligando a sandbox recusada: %w", err)
	}
	if keep {
		k.uncheck(ctx, ref)
		return nil
	}
	return cmp.Or(gone(k.core("secrets", ref), nil), k.dropLoginSecret(ctx, ref))
}

// settle desfaz a sandbox que a conferência ou o cluster recusou: sem isso, o cluster tentaria
// para sempre. As outras falhas a deixam como está. A referência vem vazia se ela não existe mais.
func (k *Kubernetes) settle(ctx context.Context, ref string, keep bool, err error) (string, error) {
	_, refused := errors.AsType[*LoginRefusedError](err)
	if !refused && !errors.Is(err, ErrLoginUnread) && !errors.Is(err, errPodDenied) {
		return ref, err
	}
	if undo := k.Withdraw(ctx, ref, keep); undo != nil {
		return ref, errors.Join(err, undo)
	}
	if keep {
		return ref, err
	}
	return "", err
}

// birth é o que se sabe do pod que se espera.
type birth struct {
	check *LoginCheck
	// uid é o do StatefulSet, e denied, as recusas de antes, que não são deste pod.
	uid    string
	denied map[string]int
}

// denials são os pods do StatefulSet que uma política recusou: a mensagem e a conta, por evento.
func (k *Kubernetes) denials(ctx context.Context, uid string) (counts map[string]int, messages map[string]string) {
	var events struct {
		Items []struct {
			Metadata        struct{ UID string }
			Reason, Message string
			Count           int
		}
	}
	counts, messages = map[string]int{}, map[string]string{}
	selector := url.QueryEscape("involvedObject.uid=" + uid)
	if uid == "" || k.do(ctx, http.MethodGet, k.core("events", "")+"?fieldSelector="+selector, nil, &events) != nil {
		return counts, messages // sem saber, vale o prazo
	}
	for _, e := range events.Items {
		// Uma cota cheia também recusa, mas pode abrir espaço: só a política diz "denied".
		if e.Reason == "FailedCreate" && strings.Contains(e.Message, " denied ") {
			counts[e.Metadata.UID], messages[e.Metadata.UID] = max(e.Count, 1), e.Message
		}
	}
	return counts, messages
}

// deniedNow é a recusa que apareceu depois de b, se houver.
func (k *Kubernetes) deniedNow(ctx context.Context, b birth) error {
	counts, messages := k.denials(ctx, b.uid)
	for id, n := range counts {
		if n > b.denied[id] {
			return fmt.Errorf("%w: %s", errPodDenied, messages[id])
		}
	}
	return nil
}
