package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
)

// Uma vaga pronta é o lugar num nó e os discos novos de uma sandbox que ainda não existe (ADR
// 0070). Ela nasce com o id que a sandbox terá, e quem a toma nasce com ele. Não confundir com
// as reservas dos gatilhos, que são sandboxes inteiras, nem com a vaga no limite de ligadas.

// ReadySlotState é em que ponto está uma vaga pronta.
type ReadySlotState string

const (
	SlotPreparing ReadySlotState = "preparing"
	SlotReady     ReadySlotState = "ready"
	SlotTaken     ReadySlotState = "taken"    // a sandbox com o id dela existe ou está para existir
	SlotDropping  ReadySlotState = "dropping" // os discos estão sendo apagados
)

// ReadySlot é uma vaga pronta como está no banco.
type ReadySlot struct {
	ID    string
	State ReadySlotState
	// Node é o nó em que os discos estão conectados.
	Node string
	// Config resume com que imagens, recursos e discos ela nasceu.
	Config    string
	CreatedAt time.Time
	ReadyAt   *time.Time
	TakenAt   *time.Time
}

// MaxReadySlots é o máximo de vagas prontas de uma instalação.
const MaxReadySlots = 10

const (
	// slotClaim é o prazo entre tomar a vaga e gravar a sandbox.
	slotClaim = time.Minute
	// slotAbandoned é quando a vaga tomada que não tem sandbox não terá mais: passa com folga
	// de slotClaim.
	slotAbandoned = 5 * time.Minute
	// slotPreparing é quanto se espera uma vaga ficar pronta. É bem mais que uma sandbox
	// espera: ninguém está esperando, e conectar os discos já passou de quatro minutos.
	slotPreparing = 15 * time.Minute
	// slotSettled é por quanto tempo uma vaga precisa durar para as falhas de antes não contarem.
	slotSettled = 10 * time.Minute
	// slotRetryMin e slotRetryMax são a espera para tentar de novo, que dobra a cada falha: cada
	// tentativa cria discos.
	slotRetryMin = time.Minute
	slotRetryMax = time.Hour
	slotRound    = 2 * time.Minute
)

// Como nasceu uma sandbox.
const (
	SlotUsed   = "used"   // numa vaga pronta
	SlotMissed = "missed" // tomou uma vaga, mas não coube no nó dela
	SlotNone   = "none"   // pelo caminho comum
)

// SlotMeter recebe as medidas das vagas prontas.
type SlotMeter interface {
	// ReadySlots recebe quantas há para usar e quantas deveria haver.
	ReadySlots(ready, wanted int)
	// SandboxBorn recebe quanto o provider levou para criar uma sandbox, por SlotUsed,
	// SlotMissed ou SlotNone.
	SandboxBorn(slot string, took time.Duration)
}

// readySlots é a parte do Service que cuida das vagas prontas. O valor zero não tem nenhuma.
type readySlots struct {
	runner provider.SlotRunner // nil se o provider não as oferece
	want   int
	meter  SlotMeter
	kick   chan struct{}
	// checked diz que as vagas do banco já foram comparadas com o cluster. Antes disso,
	// nenhuma é usada: o banco pode ter voltado de um backup.
	checked atomic.Bool
	// used diz que uma foi tomada desde a última rodada: elas funcionam.
	used atomic.Bool

	mu    sync.Mutex // uma rodada por vez; protege o resto
	fails int
	retry time.Time
}

// UseReadySlots liga as vagas prontas. want é quantas manter; com zero, as que houver são
// desfeitas. Chame antes de atender.
func (s *Service) UseReadySlots(runner provider.SlotRunner, want int, meter SlotMeter) {
	s.slots.runner, s.slots.want, s.slots.meter, s.slots.kick = runner, want, meter, make(chan struct{}, 1)
}

// ReadySlotsView é o que quem administra vê das vagas prontas.
type ReadySlotsView struct {
	// Wanted é quantas a instalação mantém; zero, nenhuma.
	Wanted int `json:"wanted"`
	Ready  int `json:"ready"`
}

// ReadySlots diz quantas vagas prontas há.
func (s *Service) ReadySlots(ctx context.Context, user User) (ReadySlotsView, error) {
	if err := Authorize(user, ManageLimits, OrgWide); err != nil {
		return ReadySlotsView{}, err
	}
	if s.slots.runner == nil || s.slots.want == 0 {
		return ReadySlotsView{}, nil
	}
	list, err := s.store.ReadySlots(ctx)
	return ReadySlotsView{Wanted: s.slots.want, Ready: countReady(list)}, err
}

func countReady(list []ReadySlot) int {
	n := 0
	for _, slot := range list {
		if slot.State == SlotReady {
			n++
		}
	}
	return n
}

// sandboxVolumes são os discos que nascem e são apagados com uma sandbox.
func sandboxVolumes(id string) []string { return []string{WorkspaceVolume(id), HomeVolume(id)} }

// fitsSlot diz se a sandbox do blueprint usaria os discos de uma vaga como eles são: vazios e
// do tamanho padrão.
func fitsSlot(bp Blueprint) bool { return bp.DiskGB == 0 && !bp.Docker && bp.TemplateVolume == "" }

// sandboxID é o id de uma sandbox nova: o de uma vaga pronta, que passa a ser dela, ou um
// sorteado. Uma falha aqui só faz a criação seguir o caminho comum.
func (s *Service) sandboxID(ctx context.Context, ownerID string, bp Blueprint) (id string, slotted bool) {
	k := &s.slots
	if k.runner == nil || k.want == 0 || !k.checked.Load() || !fitsSlot(bp) {
		return ids.New("sbx-"), false
	}
	node, err := k.runner.LoginNode(ctx, ownerID)
	var slot ReadySlot
	if err == nil {
		slot, err = s.store.TakeReadySlot(ctx, node, s.now().UTC())
	}
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			s.log.WarnContext(ctx, "nenhuma vaga pronta foi tomada", "erro", err)
		}
		return ids.New("sbx-"), false
	}
	k.used.Store(true)
	return slot.ID, true
}

// returnSlot devolve a vaga cuja criação foi recusada antes de o provider ser chamado. Só com a
// recusa certa: noutra falha a sandbox ainda pode aparecer no banco, e KeepReadySlots decide
// depois.
func (s *Service) returnSlot(ctx context.Context, id string, refusal error) {
	if !errors.Is(refusal, ErrConflict) && !errors.Is(refusal, ErrInvalidInput) && !errors.Is(refusal, ErrForbidden) && !errors.Is(refusal, ErrNotFound) {
		return
	}
	ctx, cancel := ending(ctx)
	defer cancel()
	if err := s.store.ReturnReadySlot(ctx, id); err != nil {
		s.log.WarnContext(ctx, "a vaga pronta não foi devolvida", "vaga", id, "erro", err)
	}
}

// slotOf é a vaga que a sandbox tomou, também numa criação que uma queda interrompeu; sem ela,
// o valor zero.
func (s *Service) slotOf(ctx context.Context, sandboxID string) (ReadySlot, error) {
	if s.slots.runner == nil {
		return ReadySlot{}, nil
	}
	slot, err := s.store.ReadySlot(ctx, sandboxID)
	if errors.Is(err, ErrNotFound) {
		return ReadySlot{}, nil
	}
	return slot, err
}

// born pede a sandbox ao provider, na vaga pronta dela, se houver uma. A vaga acaba aqui, dê
// certo ou não: daqui em diante os discos são da sandbox.
func (s *Service) born(ctx context.Context, spec provider.Spec) (string, error) {
	slot, err := s.slotOf(ctx, spec.SandboxID)
	if err != nil {
		return "", fmt.Errorf("procurando a vaga pronta da sandbox: %w", err)
	}
	start, how := time.Now(), SlotNone
	if slot.ID != "" && (spec.DiskGB > 0 || spec.Docker || spec.TemplateVolume != "") {
		// O blueprint mudou entre uma queda e a pessoa retomar: os discos da vaga não servem mais.
		if err := s.releaseSlot(ctx, slot.ID); err != nil {
			return "", fmt.Errorf("soltando a vaga pronta da sandbox: %w", err)
		}
		slot = ReadySlot{}
	}
	if slot.ID != "" {
		how, spec.SlotNode = SlotUsed, slot.Node
		defer func() {
			ctx, cancel := ending(ctx)
			defer cancel()
			if err := s.releaseSlot(ctx, slot.ID); err != nil {
				s.log.WarnContext(ctx, "a vaga pronta não foi solta; a próxima conferência a solta", "sandbox", slot.ID, "erro", err)
			}
			s.wakeSlots()
		}()
	}
	ref, err := s.prov.Create(ctx, spec)
	if errors.Is(err, provider.ErrSlotMissed) {
		s.log.InfoContext(ctx, "a sandbox não coube no nó da vaga pronta; criando pelo caminho comum", "sandbox", spec.SandboxID)
		how, spec.SlotNode = SlotMissed, ""
		ref, err = s.prov.Create(ctx, spec)
	}
	if err == nil && s.slots.meter != nil {
		s.slots.meter.SandboxBorn(how, time.Since(start))
	}
	return ref, err
}

// releaseSlot apaga os pods da vaga e a esquece. Os discos ficam com a sandbox.
func (s *Service) releaseSlot(ctx context.Context, id string) error {
	if err := s.slots.runner.DropSlot(ctx, id); err != nil {
		return err
	}
	return s.store.DeleteReadySlot(ctx, id)
}

// wakeSlots faz WatchReadySlots repor agora.
func (s *Service) wakeSlots() {
	select {
	case s.slots.kick <- struct{}{}:
	default:
	}
}

// WatchReadySlots repõe as vagas prontas a cada interval, e logo que uma é usada, até ctx terminar.
// Sem elas, as rodadas não fazem nada, mas acontecem: há um alerta para a rotina que para.
func (s *Service) WatchReadySlots(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		s.routineDone(ctx, RoutineReadySlots, "as vagas prontas não foram repostas", s.KeepReadySlots(ctx))
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.slots.kick:
		}
	}
}

// KeepReadySlots compara as vagas do banco com as do cluster, desfaz as que não servem mais,
// solta as que uma queda deixou pela metade e cria uma, se faltar.
func (s *Service) KeepReadySlots(ctx context.Context) error {
	k := &s.slots
	if k.runner == nil {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, slotRound)
	defer cancel()
	// O banco primeiro: uma vaga só sai dele depois de sair do cluster.
	list, err := s.store.ReadySlots(ctx)
	if err != nil {
		return err
	}
	if k.want == 0 && len(list) == 0 && k.checked.Load() {
		return nil
	}
	live, err := k.runner.Slots(ctx)
	if err != nil {
		return err
	}
	if k.used.Swap(false) {
		k.fails, k.retry = 0, time.Time{}
	}
	var errs []error
	found := map[string]provider.Slot{}
	for _, l := range live {
		found[l.ID] = l
		if !slices.ContainsFunc(list, func(slot ReadySlot) bool { return slot.ID == l.ID }) {
			errs = append(errs, s.eraseSlot(ctx, l.ID, l.Unused))
		}
	}
	var spec provider.SlotSpec
	config := ""
	if k.want > 0 {
		var specErr error
		if spec, specErr = s.slotSpec(ctx); specErr == nil {
			config = k.runner.SlotConfig(spec)
		}
		errs = append(errs, specErr)
	}
	// As prontas primeiro: se sobram, são as outras que saem.
	slices.SortStableFunc(list, func(a, b ReadySlot) int { return strings.Compare(slotOrder(a), slotOrder(b)) })
	kept, ready, preparing := 0, 0, false
	for _, slot := range list {
		if slot.State == SlotTaken {
			errs = append(errs, s.settleTaken(ctx, slot))
			continue
		}
		stays, err := s.keepSlot(ctx, &slot, found[slot.ID], kept < k.want && (config == "" || slot.Config == config))
		errs = append(errs, err)
		if !stays {
			continue
		}
		kept++
		if slot.State == SlotReady {
			ready++
		} else {
			preparing = true
		}
	}
	// Uma por vez: com o cluster cheio, várias pediriam vários nós.
	if kept < k.want && config != "" && !preparing && !s.now().Before(k.retry) {
		errs = append(errs, s.addSlot(ctx, spec, config))
	}
	err = errors.Join(errs...)
	if k.meter != nil {
		k.meter.ReadySlots(ready, k.want)
	}
	if err == nil {
		k.checked.Store(true)
	}
	return err
}

func slotOrder(slot ReadySlot) string {
	if slot.State == SlotReady {
		return "0"
	}
	return "1"
}

// keepSlot confere uma vaga que ninguém tomou e diz se ela fica. wanted é falso na que sobra e
// na de uma configuração antiga.
func (s *Service) keepSlot(ctx context.Context, slot *ReadySlot, live provider.Slot, wanted bool) (bool, error) {
	now := s.now().UTC()
	switch {
	case slot.State == SlotDropping || !wanted:
		return false, s.undoSlot(ctx, *slot)
	case !live.Whole || slot.State == SlotReady && live.Node != slot.Node:
		// O lugar foi cedido a uma sandbox, ou alguém apagou um dos pods.
		s.slotFailed(ctx, *slot, "a vaga pronta perdeu o lugar ou os discos", live.Problem)
		return false, s.undoSlot(ctx, *slot)
	case slot.State == SlotReady:
		if slot.ReadyAt != nil && now.Sub(*slot.ReadyAt) >= slotSettled {
			s.slots.fails = 0
		}
		return true, nil
	case live.Ready:
		if err := s.store.FinishReadySlot(ctx, slot.ID, live.Node, now); err != nil {
			return true, err
		}
		slot.State = SlotReady
		return true, nil
	case now.Sub(slot.CreatedAt) >= slotPreparing:
		s.slotFailed(ctx, *slot, "a vaga não ficou pronta a tempo", live.Problem)
		return false, s.undoSlot(ctx, *slot)
	}
	return true, nil
}

// slotFailed adia a próxima tentativa.
func (s *Service) slotFailed(ctx context.Context, slot ReadySlot, message, problem string) {
	k := &s.slots
	wait := slotRetryMax
	if k.fails < 6 { // 32 min; a seguinte passaria do máximo
		wait = slotRetryMin << k.fails
		k.fails++
	}
	k.retry = s.now().Add(wait)
	s.log.WarnContext(ctx, message, "vaga", slot.ID, "motivo", problem, "nova tentativa em", wait)
}

// settleTaken termina o que uma queda interrompeu depois de a vaga ser tomada.
func (s *Service) settleTaken(ctx context.Context, slot ReadySlot) error {
	sb, err := s.store.GetSandbox(ctx, slot.ID)
	switch {
	case errors.Is(err, ErrNotFound):
		if slot.TakenAt != nil && s.now().Sub(*slot.TakenAt) < slotAbandoned {
			return nil // a criação ainda pode estar gravando a sandbox
		}
		return s.undoSlot(ctx, slot)
	case err != nil:
		return err
	case sb.State == StateProvisioning || sb.State == StateResuming:
		return nil // born a solta
	}
	return s.releaseSlot(ctx, slot.ID)
}

// undoSlot desfaz a vaga e os discos dela, se nada mudou desde que ela foi lida.
func (s *Service) undoSlot(ctx context.Context, slot ReadySlot) error {
	err := s.store.DropReadySlot(ctx, slot.ID, slot.State)
	if errors.Is(err, ErrNotFound) {
		return nil // foi tomada agora
	}
	if err == nil {
		err = s.eraseSlot(ctx, slot.ID, true)
	}
	if err == nil {
		err = s.store.DeleteReadySlot(ctx, slot.ID)
	}
	return err
}

// eraseSlot apaga a vaga do cluster. Com volumes, também os discos, que ninguém usou: se há uma
// sandbox com o nome dela, que o banco pode ter esquecido ao voltar de um backup, eles ficam.
func (s *Service) eraseSlot(ctx context.Context, id string, volumes bool) error {
	if err := s.slots.runner.DropSlot(ctx, id); err != nil || !volumes {
		return err
	}
	_, err := s.prov.Find(ctx, id)
	if err == nil || errors.Is(err, provider.ErrNameTaken) {
		s.log.WarnContext(ctx, "os discos da vaga pronta ficaram: há uma sandbox com o nome dela no cluster", "vaga", id)
		return nil
	}
	if !errors.Is(err, provider.ErrNotFound) {
		return err
	}
	for _, volume := range sandboxVolumes(id) {
		if err := s.prov.DeleteVolume(ctx, volume); err != nil && !errors.Is(err, provider.ErrNotFound) {
			return err
		}
	}
	return nil
}

// addSlot cria uma vaga, já no banco: o que uma queda deixar no meio é desfeito.
func (s *Service) addSlot(ctx context.Context, spec provider.SlotSpec, config string) error {
	id := ids.New("sbx-")
	slot := ReadySlot{ID: id, State: SlotPreparing, Config: config, CreatedAt: s.now().UTC()}
	if err := s.store.AddReadySlot(ctx, slot); err != nil {
		return err
	}
	spec.ID, spec.WorkspaceVolume, spec.HomeVolume = id, WorkspaceVolume(id), HomeVolume(id)
	err := s.slots.runner.PrepareSlot(ctx, spec)
	if err == nil {
		return nil
	}
	s.slotFailed(ctx, slot, "a vaga pronta não foi criada", err.Error())
	return errors.Join(err, s.undoSlot(ctx, slot))
}

// slotSpec é a vaga de uma sandbox padrão, com os agentes que a organização deixa usar.
func (s *Service) slotSpec(ctx context.Context) (provider.SlotSpec, error) {
	agents, err := s.Agents(ctx)
	if err != nil {
		return provider.SlotSpec{}, err
	}
	policy, err := s.PolicyFor(ctx, "")
	if err != nil {
		return provider.SlotSpec{}, err
	}
	images, _, err := s.agentImages(ctx, agents, policy.Rules)
	if err != nil {
		return provider.SlotSpec{}, err
	}
	slices.SortFunc(images, func(a, b provider.AgentImage) int { return strings.Compare(a.ID, b.ID) })
	memoryMB, cpus := resources(Blueprint{})
	return provider.SlotSpec{Image: s.cfg.SandboxImage, MemoryMB: memoryMB, CPUs: cpus, Agents: images}, nil
}
