package cptest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"remote-agents/internal/controlplane/provider"
)

// Slots é um provider que guarda vagas prontas.
type Slots struct {
	*Provider
	mu sync.Mutex
	// Live são as vagas no cluster, e Disks, os volumes que existem e quem os criou: SlotDisk
	// ou o tamanho que a sandbox pediu.
	Live  map[string]provider.Slot
	Disks map[string]string
	// Login é o nó em que o login das pessoas está preso.
	Login string
	// Config é o que resume a configuração, além da imagem.
	Config string
	// Missed faz a próxima sandbox não caber na vaga dela.
	Missed bool
}

// SlotDisk é o disco que nasceu com uma vaga.
const SlotDisk = "vaga"

// NewSlots é o provider sem nenhuma vaga.
func NewSlots(inner *Provider) *Slots {
	return &Slots{Provider: inner, Live: map[string]provider.Slot{}, Disks: map[string]string{}}
}

// PrepareSlot cria a vaga e os discos dela, ainda sem nó.
func (f *Slots) PrepareSlot(_ context.Context, spec provider.SlotSpec) error {
	err := f.Record("prepare " + spec.ID)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Disks[spec.WorkspaceVolume] = SlotDisk // o que falha no meio deixa um disco
	if err != nil {
		return err
	}
	f.Disks[spec.HomeVolume] = SlotDisk
	f.Live[spec.ID] = provider.Slot{ID: spec.ID, Whole: true, Unused: true}
	return nil
}

// SlotConfig resume a imagem, a memória, os agentes e Config.
func (f *Slots) SlotConfig(spec provider.SlotSpec) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fmt.Sprintf("%s %d %v %s", spec.Image, spec.MemoryMB, spec.Agents, f.Config)
}

// Slots lista Live.
func (f *Slots) Slots(context.Context) ([]provider.Slot, error) {
	if err := f.Record("slots"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Collect(maps.Values(f.Live)), nil
}

// DropSlot tira a vaga do cluster; os discos ficam.
func (f *Slots) DropSlot(_ context.Context, id string) error {
	if err := f.Record("drop " + id); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.Live, id)
	return nil
}

// LoginNode é Login.
func (f *Slots) LoginNode(context.Context, string) (string, error) {
	if err := f.Record("login-node"); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Login, nil
}

// Create imita o cluster: com a vaga, o lugar dela sai antes; a que não serve é desfeita com os
// discos. Sem ela, usa os discos que achar e cria os que faltam. Duas falhas são só daqui:
// "undo-set", em que a sandbox fica criada, e "undo", em que ela sai e os discos não.
func (f *Slots) Create(ctx context.Context, s provider.Spec) (string, error) {
	if s.SlotNode != "" {
		f.Change(func(live map[string]provider.Slot) {
			if slot, ok := live[s.SandboxID]; ok {
				slot.Whole, slot.Ready, slot.Unused = false, false, false
				live[s.SandboxID] = slot
			}
		})
		if f.Missed || !s.FitsSlot() {
			return f.undo(s)
		}
	}
	ref, err := f.Provider.Create(ctx, s)
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, name := range []string{s.WorkspaceVolume, s.HomeVolume} {
		if err == nil && f.Disks[name] == "" {
			f.Disks[name] = fmt.Sprintf("%d GB", s.DiskGB)
		}
	}
	return ref, err
}

func (f *Slots) undo(s provider.Spec) (string, error) {
	if err := f.Record("undo-set " + s.SandboxID); err != nil {
		ref := "ref-" + s.SandboxID
		f.Provider.mu.Lock()
		defer f.Provider.mu.Unlock()
		f.Named[s.SandboxID] = ref
		return ref, err
	}
	if err := f.Record("undo " + s.SandboxID); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.Live, s.SandboxID)
	delete(f.Disks, s.WorkspaceVolume)
	delete(f.Disks, s.HomeVolume)
	return "", provider.ErrSlotMissed
}

// DeleteVolume apaga também o disco de uma vaga.
func (f *Slots) DeleteVolume(ctx context.Context, name string) error {
	err := f.Provider.DeleteVolume(ctx, name)
	if err == nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.Disks, name)
	}
	return err
}

// Change muda as vagas do cluster.
func (f *Slots) Change(change func(live map[string]provider.Slot)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.Live)
}

// Settle deixa prontas em node as vagas que se preparam.
func (f *Slots) Settle(node string) {
	f.Change(func(live map[string]provider.Slot) {
		for id, slot := range live {
			if slot.Whole && !slot.Ready {
				slot.Node, slot.Ready = node, true
				live[id] = slot
			}
		}
	})
}

// Left é o que existe no cluster com o id: a vaga e os discos dela.
func (f *Slots) Left(id string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	if _, ok := f.Live[id]; ok {
		out = append(out, "vaga")
	}
	for name := range f.Disks {
		if strings.HasSuffix(name, id) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
