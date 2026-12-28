package provider

import (
	"context"
	"errors"
)

// Uma vaga pronta é o que uma sandbox futura mais espera para nascer: um lugar num nó e os
// discos dela, novos e já conectados a ele (ADR 0070).

// ErrSlotMissed é a vaga que não serviu à sandbox: ela não coube no nó, pede outros discos ou
// algo falhou no caminho. A vaga e os discos dela já foram desfeitos: criar de novo, sem
// SlotNode, segue o caminho comum.
var ErrSlotMissed = errors.New("a vaga pronta não serviu à sandbox")

// FitsSlot diz se a sandbox usa os discos de uma vaga como eles são: vazios e do tamanho padrão.
func (s Spec) FitsSlot() bool { return s.DiskGB == 0 && !s.Docker && s.TemplateVolume == "" }

// SlotSpec descreve uma vaga pronta.
type SlotSpec struct {
	// ID é o da sandbox que vai tomá-la.
	ID string
	// Image é a da plataforma, nunca a de um blueprint.
	Image           string
	MemoryMB        int
	CPUs            int
	WorkspaceVolume string
	HomeVolume      string
	// Agents são baixados para o nó junto com os discos.
	Agents []AgentImage
}

// Slot é uma vaga como está no provider.
type Slot struct {
	ID string
	// Node é o nó dos discos; vazio enquanto ela não tem um.
	Node string
	// Whole diz que ela ainda tem tudo, mesmo que não esteja pronta. O lugar pode ter sido
	// cedido a outra sandbox, e um disco, apagado.
	Whole bool
	Ready bool
	// Unused diz que o lugar ainda existe. Ele é a primeira coisa que sai quando uma sandbox
	// a toma: enquanto existe, os discos nunca foram de ninguém.
	Unused bool
	// Problem é por que ela não ficou pronta, se der para saber.
	Problem string
}

// SlotRunner é implementado pelos providers que guardam vagas prontas. Quem a toma é Create,
// com Spec.SlotNode.
type SlotRunner interface {
	// PrepareSlot cria os discos e reserva o lugar, sem esperar.
	PrepareSlot(ctx context.Context, spec SlotSpec) error
	// SlotConfig resume tudo com que a vaga nasceria agora, menos o id: a que tem outro é de
	// uma configuração antiga.
	SlotConfig(spec SlotSpec) string
	// Slots lista as vagas que existem, também as que nem todo mundo conhece mais.
	Slots(ctx context.Context) ([]Slot, error)
	// DropSlot solta o lugar e os discos, que ficam. O que já saiu não é erro.
	DropSlot(ctx context.Context, id string) error
	// LoginNode é o único nó que monta o login da pessoa agora; vazio, qualquer um.
	LoginNode(ctx context.Context, ownerID string) (string, error)
}

var _ SlotRunner = (*Kubernetes)(nil)
