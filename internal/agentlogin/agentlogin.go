// Package agentlogin decide se o login guardado de um agente pode entrar numa sandbox (ADR 0067).
// O control plane e o agentd que confere dentro do pod usam a mesma regra, que só existe aqui.
package agentlogin

import (
	"encoding/json"
	"errors"
	"slices"

	"remote-agents/internal/adapter"
	"remote-agents/internal/protocol"
)

// Trust é o que a pessoa já aceitou no login de um agente.
type Trust struct {
	// Accounts são as contas dela; vazia nelas é o login que não diz de quem é.
	Accounts []string `json:"accounts,omitempty"`
	// Known diz que já houve uma conta: daí em diante, uma que não está em Accounts é recusada.
	Known bool `json:"known,omitempty"`
}

// Verdict é o que se faz com um login.
type Verdict int

const (
	// Refused é o que só a pessoa pode aceitar, e o que ninguém pode, como um link.
	Refused Verdict = iota
	Accepted
	// First é o de quando não há com o que comparar.
	First
)

// Judge confere o login. accounts são as contas aceitas a guardar: na mesma conta, fica a forma
// que diz mais dela. A que só diz a organização, depois de se saber a pessoa, deixaria passar outra.
func (t Trust) Judge(a adapter.Adapter, login protocol.SavedLogin) (v Verdict, accounts []string) {
	switch {
	case login.Odd:
		return Refused, t.Accounts
	case slices.Contains(t.Accounts, login.Account):
		return Accepted, t.Accounts
	}
	for i, known := range t.Accounts {
		if full, same := a.SameAccount(known, login.Account); same {
			accounts = slices.Clone(t.Accounts)
			accounts[i] = full
			return Accepted, accounts
		}
	}
	if !t.Known && len(t.Accounts) == 0 {
		return First, nil
	}
	return Refused, t.Accounts
}

// Trusts é o Trust de cada agente, pelo id. Encode e Decode o levam ao pod.
type Trusts map[string]Trust

// Encode é o conteúdo de protocol.KnownLoginsEnv. Tem as contas: só pode ir num Secret.
func (t Trusts) Encode() string {
	data, _ := json.Marshal(t) // só textos: não falha
	return string(data)
}

// Decode lê Encode. Vazio ou null é um erro: passaria por não haver com o que comparar.
func Decode(text string) (Trusts, error) {
	var t Trusts
	// O erro do JSON pode citar o conteúdo, e o que sai daqui vai para o log do pod.
	if json.Unmarshal([]byte(text), &t) != nil || t == nil {
		return nil, errors.New("a lista de contas aceitas está ilegível")
	}
	return t, nil
}

// Allows diz se todos os logins podem entrar. O de um agente que não está em t não pode.
func (t Trusts) Allows(logins []protocol.SavedLogin) bool {
	for _, login := range logins {
		trust, listed := t[login.Agent]
		a, known := adapter.ByID(login.Agent)
		if !listed || !known {
			return false
		}
		if v, _ := trust.Judge(a, login); v == Refused {
			return false
		}
	}
	return true
}
