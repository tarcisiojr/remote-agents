package controlplane

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// ErrRevisionChanged recusa a gravação de quem viu uma política que não é mais a que
// está guardada.
var ErrRevisionChanged = fmt.Errorf("%w: estas opções mudaram desde que você as leu; confira como estão e mude de novo", ErrConflict)

// revisionOf resume o conteúdo guardado: quem grava com ela só troca o que viu.
func revisionOf(v any) string {
	data, _ := json.Marshal(v) // só números, textos e listas: não falha
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// CheckRevision confere se now ainda é o que a pessoa viu; seen vazio aceita qualquer
// um. Só protege com now travado até a gravação.
func CheckRevision(seen string, now interface{ Revision() string }) error {
	if seen != "" && seen != now.Revision() {
		return ErrRevisionChanged
	}
	return nil
}

// Revision é a dos limites guardados; nil, os da instalação, também tem a sua.
func (l *Limits) Revision() string { return revisionOf(l) }

// Revision é a das regras guardadas, ou das de fábrica.
func (p APITokenPolicy) Revision() string { return revisionOf(p) }

// Revision é a das regras guardadas, ou das de fábrica.
func (p WebhookPolicy) Revision() string { return revisionOf(p) }

// Revision é a das regras guardadas, ou das de fábrica.
func (p ProfilePolicy) Revision() string { return revisionOf(p) }

// Revision é a da escolha guardada, ou da de fábrica.
func (p TeamProfilePolicy) Revision() string { return revisionOf(p) }
