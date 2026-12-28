package screens

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Uma seção que mudou de nome na interface deixaria os links do agente sem destino.
func TestSecoesExistemNaInterface(t *testing.T) {
	source, err := os.ReadFile("../../../web/src/features/settings/sections.ts")
	if err != nil {
		t.Fatal(err)
	}
	union, _, _ := strings.Cut(string(source), "export interface")
	known := map[string]bool{}
	for _, m := range regexp.MustCompile(`\| "([a-z-]+)"`).FindAllStringSubmatch(union, -1) {
		known[m[1]] = true
	}
	if len(known) < len(All()) {
		t.Fatalf("seções lidas da interface: %v", known)
	}
	for _, s := range All() {
		if !known[string(s)] {
			t.Errorf("a interface não tem a seção %q", s)
		}
	}
	link, err := os.ReadFile("../../../web/src/lib/session-link.ts")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(link), "`"+Path+"${") {
		t.Errorf("a interface não monta o endereço das seções com %s", Path)
	}
}

func TestEndereco(t *testing.T) {
	for _, base := range []string{"https://agentes.example.com", "https://agentes.example.com/"} {
		if got := (Links{base}).To(Automation); got != "https://agentes.example.com/#/configuracoes/automation" {
			t.Errorf("%s: %s", base, got)
		}
	}
	if (Links{}).To(Automation) != "" || (Links{"https://agentes.example.com"}).To("") != "" {
		t.Error("sem endereço público ou sem seção não há link")
	}
}
