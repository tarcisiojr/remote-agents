package agentlogin

import (
	"reflect"
	"strings"
	"testing"

	"remote-agents/internal/adapter"
	"remote-agents/internal/protocol"
)

func TestJulgarOLogin(t *testing.T) {
	claude, _ := adapter.ByID("claude")
	ana := Trust{Accounts: []string{"org-a/ana"}, Known: true}
	for name, c := range map[string]struct {
		trust    Trust
		login    protocol.SavedLogin
		want     Verdict
		accounts []string
	}{
		"a mesma":                      {ana, protocol.SavedLogin{Account: "org-a/ana"}, Accepted, ana.Accounts},
		"a mesma, com menos detalhe":   {ana, protocol.SavedLogin{Account: "org-a"}, Accepted, ana.Accounts},
		"a mesma, com mais detalhe":    {Trust{Accounts: []string{"org-b", "org-a"}, Known: true}, protocol.SavedLogin{Account: "org-a/ana"}, Accepted, []string{"org-b", "org-a/ana"}},
		"outra pessoa da organização":  {ana, protocol.SavedLogin{Account: "org-a/bia"}, Refused, ana.Accounts},
		"outra organização":            {ana, protocol.SavedLogin{Account: "org-b"}, Refused, ana.Accounts},
		"deixou de dizer":              {ana, protocol.SavedLogin{}, Refused, ana.Accounts},
		"não diz, e a pessoa aceitou":  {Trust{Accounts: []string{""}, Known: true}, protocol.SavedLogin{}, Accepted, []string{""}},
		"a primeira":                   {Trust{}, protocol.SavedLogin{Account: "org-a"}, First, nil},
		"a pessoa apagou a única":      {Trust{Known: true}, protocol.SavedLogin{Account: "org-a"}, Refused, nil},
		"um link, na primeira vez":     {Trust{}, protocol.SavedLogin{Odd: true}, Refused, nil},
		"um link no lugar do sem nome": {Trust{Accounts: []string{""}, Known: true}, protocol.SavedLogin{Odd: true}, Refused, []string{""}},
	} {
		if v, accounts := c.trust.Judge(claude, c.login); v != c.want || !reflect.DeepEqual(accounts, c.accounts) {
			t.Errorf("%s: %v %v", name, v, accounts)
		}
	}
}

func TestListaDeContasAceitas(t *testing.T) {
	logins := []protocol.SavedLogin{{Agent: "claude", Account: "org-a"}}
	trusts, err := Decode(Trusts{"claude": {Accounts: []string{"org-a"}, Known: true}}.Encode())
	if err != nil || !trusts.Allows(logins) || !trusts.Allows(nil) {
		t.Errorf("a aceita: %+v %v", trusts, err)
	}
	if trusts.Allows([]protocol.SavedLogin{logins[0], {Agent: "claude", Account: "org-b"}}) {
		t.Error("basta um fora da lista")
	}
	// Sem saber o que a pessoa aceitou, não é a primeira conta: é uma falha.
	if (Trusts{}).Allows(logins) || (Trusts{"inventado": {}}).Allows([]protocol.SavedLogin{{Agent: "inventado"}}) {
		t.Error("o agente que não está na lista não passa")
	}
	for _, bad := range []string{"", "null", "[]", `{"claude":{"accounts":["CONTA-X"]}`, `{"claude":"CONTA-X"}`} {
		if _, err := Decode(bad); err == nil || strings.Contains(err.Error(), "CONTA-X") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
