package guides

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"remote-agents/docs"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/screens"
)

func library(t *testing.T) *Library {
	t.Helper()
	l, err := New(docs.Files, screens.Links{PublicURL: "https://agentes.example.com"}, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func ids(r Results) []string {
	out := []string{}
	for _, h := range r.Guides {
		out = append(out, h.ID)
	}
	return out
}

func TestPerguntaAchaOGuia(t *testing.T) {
	l := library(t)
	for query, want := range map[string]string{
		"etiqueta na issue abre MR":                  "montar-um-fluxo",
		"revisar MR":                                 "revisor-de-codigo",
		"revisão de código":                          "revisor-de-codigo",
		"revisao de codigo":                          "revisor-de-codigo",
		"toda noite":                                 "montar-um-fluxo",
		"rodar todo dia de manhã":                    "montar-um-fluxo",
		"rodar todo dia de manha":                    "montar-um-fluxo",
		"diário":                                     "montar-um-fluxo",
		"diario":                                     "montar-um-fluxo",
		"responder ao agente pelo chat":              "conversa-pelo-chat",
		"slack":                                      "conversa-pelo-chat",
		"quero receber um aviso no chat":             "conversa-pelo-chat",
		"mover cartão no quadro":                     "trabalhar-pelo-quadro",
		"mover cartao no quadro":                     "trabalhar-pelo-quadro",
		"o CI falhou":                                "correcao-do-ci",
		"corrigir a pipeline":                        "correcao-do-ci",
		"mandar evento para um sistema meu":          "webhooks",
		"variável de ambiente":                       "variaveis",
		"VARIAVEL DE AMBIENTE":                       "variaveis",
		"liberar um destino na rede":                 "rede",
		"conectar conta sem token":                   "conectar-por-oauth",
		"segundo fator":                              "segundo-fator",
		"dividir uma tarefa":                         "tarefas-divididas",
		"abrir no VS Code":                           "editor",
		"por que a tarefa não começa, está na fila?": "tarefas-em-espera",
		"docker":                                     "politicas-de-seguranca",
		"como faço um script que usa a API com um token": "api-tokens",
	} {
		got := ids(l.Search(query))
		if !slices.Contains(got[:min(3, len(got))], want) {
			t.Errorf("%q deveria achar %s entre os três primeiros: %v", query, want, got)
		}
	}
}

// O guia manda abrir a tela que o agente aponta, com o nome que ela tem na interface.
func TestGuiaCitaATelaDele(t *testing.T) {
	source, err := os.ReadFile("../../../web/src/features/settings/sections.ts")
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{}
	for _, m := range regexp.MustCompile(`id: "([a-z-]+)", label: "([^"]+)"`).FindAllStringSubmatch(string(source), -1) {
		labels[m[1]] = m[2]
	}
	l := library(t)
	for id, section := range screenOf {
		i := slices.IndexFunc(l.guides, func(g *guide) bool { return g.ID == id })
		if i < 0 {
			t.Errorf("%s tem tela, mas não é um guia", id)
			continue
		}
		label := labels[string(section)]
		if label == "" || !strings.Contains(l.guides[i].text, "Configurações → "+label) {
			t.Errorf("%s aponta %q, mas o guia não cita Configurações → %s", id, section, label)
		}
	}
}

func TestBuscaMostraASecao(t *testing.T) {
	got := library(t).Search("toda noite")
	i := slices.IndexFunc(got.Guides, func(h Hit) bool { return h.ID == "montar-um-fluxo" })
	if i < 0 || !slices.ContainsFunc(got.Guides[i].Sections, func(m Match) bool { return m.ID == "uma-tarefa-toda-noite" && m.Excerpt != "" }) {
		t.Fatalf("a seção do agendamento deveria aparecer: %+v", got.Guides)
	}
	if got.Version != "1.2.3" || got.Guides[i].Screen != "https://agentes.example.com/#/configuracoes/automation" {
		t.Errorf("versão %q e tela %q", got.Version, got.Guides[i].Screen)
	}
}

func TestSemPerguntaVemOIndice(t *testing.T) {
	l := library(t)
	all := l.Search("  ")
	if len(all.Guides) != len(l.guides) || all.Guides[0].Sections != nil {
		t.Fatalf("índice com %d de %d guias", len(all.Guides), len(l.guides))
	}
	for _, query := range []string{"xyzzyqux", "como faz isso?", strings.Repeat("x", 10_000)} {
		if r := l.Search(query); len(r.Guides) != 0 || r.Note == "" {
			t.Errorf("%.20q não deveria achar nada: %v", query, ids(r))
		}
	}
}

// Um guia novo entra sozinho no binário; sem linha no índice, New recusa, e o control plane não sobe.
func TestTodoGuiaTemTituloEResumo(t *testing.T) {
	l := library(t)
	files, _ := fs.Glob(docs.Files, "*/*.md")
	if len(files) != len(l.guides) || len(files) < 40 {
		t.Fatalf("%d arquivos e %d guias", len(files), len(l.guides))
	}
	for _, g := range l.guides {
		if g.Title == "" || len(g.Summary) < 20 || strings.Contains(g.Summary, "](") {
			t.Errorf("%s sem título ou resumo: %+v", g.ID, g.Guide)
		}
		for i, s := range g.sections {
			end := s.end
			if i+1 < len(g.sections) {
				end = min(end, g.sections[i+1].start)
			}
			if end-s.start > maxText {
				t.Errorf("%s#%s não cabe numa resposta, e o fim dela não teria como ser lido: divida-a", g.ID, s.ID)
			}
			if s.body > s.end || !strings.HasPrefix(g.text[s.start:], "##") {
				t.Errorf("%s#%s com limites errados", g.ID, s.ID)
			}
		}
	}
	for id := range screenOf {
		if l.byID[id] == nil {
			t.Errorf("a tela de %s é de um guia que não existe", id)
		}
	}
}

func TestLinksEntreGuiasResolvem(t *testing.T) {
	l := library(t)
	between := regexp.MustCompile(`\]\(([^)\s]+)\)`)
	checked := 0
	for _, g := range l.guides {
		original, err := docs.Files.ReadFile("operations/" + g.ID + ".md")
		if err != nil {
			original, _ = docs.Files.ReadFile("development/" + g.ID + ".md")
		}
		for _, m := range link.FindAllStringSubmatch(string(original), -1) {
			file, _, _ := strings.Cut(m[2], "#")
			outside := strings.Contains(m[2], "://") || strings.HasPrefix(file, "../adr/") || strings.HasPrefix(file, "../architecture/") ||
				strings.HasPrefix(file, "../api/") || strings.HasPrefix(file, "../../") || strings.HasSuffix(file, "README.md") ||
				slices.Contains([]string{"ambiente-local", "api-rest", "testes-e2e", "testes-instaveis", "organizacao-do-codigo"}, idOf(file))
			if file != "" && !outside && l.byID[idOf(file)] == nil {
				t.Errorf("%s aponta para %s, que não existe", g.ID, m[2])
			}
		}
		for _, m := range between.FindAllStringSubmatch(g.text, -1) {
			if strings.Contains(m[1], "://") {
				continue
			}
			checked++
			page, err := l.Read(m[1], "")
			if err != nil {
				t.Errorf("%s: o link %s não abre: %v", g.ID, m[1], err)
			}
			if _, anchor, ok := strings.Cut(m[1], "#"); ok && page.Section != anchor {
				t.Errorf("%s: o link %s abriu %q", g.ID, m[1], page.Section)
			}
		}
	}
	if checked < 100 {
		t.Errorf("só %d links conferidos", checked)
	}
}

func TestLerGuia(t *testing.T) {
	l := library(t)
	short, err := l.Read("uso", "")
	if err != nil || short.Truncated || short.Sections != nil || short.Version != "1.2.3" || !strings.HasPrefix(short.Text, "# Painel de uso") {
		t.Fatalf("guia curto: %+v %v", short, err)
	}
	long, err := l.Read("backup", "")
	if err != nil || !long.Truncated || len(long.Sections) < 10 || len(long.Text) > openingText || !strings.HasSuffix(long.Text, "\n") {
		t.Fatalf("guia longo: %d bytes, %d seções, %v", len(long.Text), len(long.Sections), err)
	}
	for _, wanted := range []string{"#uma-tarefa-toda-noite", "Uma tarefa TODA noite"} {
		s, err := l.Read("montar-um-fluxo", wanted)
		if err != nil || s.Section != "uma-tarefa-toda-noite" || !strings.HasPrefix(s.Text, "## Uma tarefa toda noite") || strings.Contains(s.Text, "## Um alerta") {
			t.Errorf("%s: %+v %v", wanted, s, err)
		}
	}
	if _, err := l.Read("uso", "nada-disso"); !errors.Is(err, cp.ErrNotFound) || !strings.Contains(err.Error(), "as dele são") {
		t.Errorf("seção desconhecida: %v", err)
	}
}

func TestIdNuncaViraCaminho(t *testing.T) {
	l := library(t)
	for _, id := range []string{"", "../operations/uso", "../../etc/passwd", "/etc/passwd", "operations/uso.md", "uso.md", "README", "nada", "uso\x00", "..", "%2e%2e/uso"} {
		if page, err := l.Read(id, ""); !errors.Is(err, cp.ErrNotFound) || page.Text != "" {
			t.Errorf("%q deveria ser recusado: %v", id, err)
		}
	}
}

func TestSecaoGrandeDemaisECortada(t *testing.T) {
	big := "# Guia\n\n## Grande\n\n" + strings.Repeat("ç", maxText) + "\n"
	l, err := New(fstest.MapFS{
		"README.md":          {Data: []byte("| [Guia](operations/guia.md) | Fala de uma coisa só |\n")},
		"operations/guia.md": {Data: []byte(big)},
	}, screens.Links{}, "dev")
	if err != nil {
		t.Fatal(err)
	}
	page, err := l.Read("guia", "grande")
	if err != nil || !page.Truncated || len(page.Text) > maxText || page.Sections[0].ID != "grande" {
		t.Fatalf("%d bytes, %v", len(page.Text), err)
	}
	if text := cut(strings.Repeat("ç", 10), 5); text != "çç" {
		t.Errorf("corte no meio de uma letra: %q", text)
	}
	if page.Screen != "" {
		t.Errorf("sem endereço público não há tela: %q", page.Screen)
	}
}

func TestSecoesForaDoCodigoEComNomeRepetido(t *testing.T) {
	got := sectionsOf("# T\n## Ligar `x`\n```\n## não\n```\n### Dentro\n## Ligar x\nfim\n")
	if len(got) != 3 || got[0].ID != "ligar-x" || got[1].ID != "dentro" || got[2].ID != "ligar-x-1" || got[0].end != got[2].start {
		t.Fatalf("%+v", got)
	}
}

func TestGuiaForaDoIndiceImpedeSubir(t *testing.T) {
	row := "| [Guia](operations/guia.md) | Fala de uma coisa |\n"
	file := func(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }
	for name, files := range map[string]fstest.MapFS{
		"sem índice":          {},
		"índice vazio":        {"README.md": file("nada")},
		"fora do índice":      {"README.md": file(row), "operations/guia.md": file("# G\n"), "operations/outro.md": file("# O\n")},
		"sem título":          {"README.md": file(row), "operations/guia.md": file("texto")},
		"dois com o mesmo id": {"README.md": file(row + strings.Replace(row, "operations", "development", 1)), "operations/guia.md": file("# G\n"), "development/guia.md": file("# G\n")},
		"guia que não existe": {"README.md": file(row)},
	} {
		if _, err := New(files, screens.Links{}, "dev"); err == nil {
			t.Errorf("%s deveria falhar", name)
		}
	}
}
