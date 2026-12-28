// Package guides responde ao agente com os guias da plataforma, na versão instalada: o índice, a
// busca e a leitura. Os textos vêm de docs/, dentro do binário (docs/docs.go), e são públicos: não
// há nada da instalação aqui além do endereço das telas.
package guides

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/screens"
)

const (
	// maxText é o maior texto de uma resposta, em bytes. Toda seção cabe nele, sem as subseções.
	maxText = 12_000
	// openingText é quanto do começo de um guia longo vem com a lista de seções.
	openingText = 4_000
	// indexFile é o índice dos guias, de onde vem o resumo de cada um.
	indexFile = "README.md"
)

// Guide é um guia no índice.
type Guide struct {
	ID      string `json:"id" jsonschema:"use em read_guide"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	// Screen é o endereço da tela de que ele fala.
	Screen string `json:"screen,omitempty" jsonschema:"endereço da tela na plataforma"`
}

// Section é uma parte de um guia.
type Section struct {
	ID    string `json:"id" jsonschema:"use em section, no read_guide"`
	Title string `json:"title"`
}

// Library são os guias de uma versão da plataforma.
type Library struct {
	version string
	guides  []*guide
	byID    map[string]*guide
}

type guide struct {
	Guide
	text     string
	sections []section
	terms    map[string]weights
}

// section vai de start a end no texto do guia, com as subseções dela.
type section struct {
	Section
	level      int
	start, end int
	// body é onde acaba o título.
	body int
}

var summaryRow = regexp.MustCompile(`(?m)^\| \[[^\]]+\]\(([a-z-]+/[a-z0-9-]+\.md)\) \| (.+) \|$`)

// New lê os guias. Falha se um deles não tem título, resumo no índice ou uma tela conhecida.
func New(files fs.FS, links screens.Links, version string) (*Library, error) {
	index, err := fs.ReadFile(files, indexFile)
	if err != nil {
		return nil, fmt.Errorf("lendo o índice dos guias: %w", err)
	}
	found, err := fs.Glob(files, "*/*.md")
	if err != nil {
		return nil, err
	}
	l := &Library{version: version, byID: map[string]*guide{}}
	embedded := map[string]bool{}
	for _, name := range found {
		embedded[name] = true
	}
	for _, row := range summaryRow.FindAllStringSubmatch(string(index), -1) {
		name, summary := row[1], row[2]
		if !embedded[name] {
			continue // um documento que não é guia de uso
		}
		text, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		g := &guide{text: string(text)}
		title, _, _ := strings.Cut(g.text, "\n")
		title, ok := strings.CutPrefix(title, "# ")
		if !ok {
			return nil, fmt.Errorf("o guia %s não começa com um título", name)
		}
		id := idOf(name)
		if l.byID[id] != nil {
			return nil, fmt.Errorf("há dois guias com o id %s", id)
		}
		g.Guide = Guide{ID: id, Title: title, Summary: plainLinks(summary), Screen: links.To(screenOf[id])}
		l.guides, l.byID[id] = append(l.guides, g), g
		delete(embedded, name)
	}
	if len(l.guides) == 0 {
		return nil, fmt.Errorf("nenhum guia no índice")
	}
	for name := range embedded {
		return nil, fmt.Errorf("o guia %s não está em docs/README.md", name)
	}
	for _, g := range l.guides {
		g.text = l.guideLinks(g.ID, g.text)
		g.sections = sectionsOf(g.text)
		g.terms = termsOf(g)
	}
	return l, nil
}

func idOf(name string) string { return strings.TrimSuffix(path.Base(name), ".md") }

var link = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)\)`)

// guideLinks troca o destino dos links: para outro guia, o id que read_guide aceita; para um
// documento que não vai no binário, só o texto. Os da internet ficam.
func (l *Library) guideLinks(id, text string) string {
	return link.ReplaceAllStringFunc(text, func(found string) string {
		m := link.FindStringSubmatch(found)
		label, target := m[1], m[2]
		if strings.Contains(target, "://") {
			return found
		}
		file, anchor, anchored := strings.Cut(target, "#")
		to := id
		if file != "" {
			to = idOf(file)
		}
		// api-rest.md não é um guia; um README.md de outra pasta, também não.
		if l.byID[to] == nil || file != "" && !strings.HasSuffix(file, ".md") {
			return label
		}
		if anchored {
			to += "#" + anchor
		}
		return "[" + label + "](" + to + ")"
	})
}

// plainLinks deixa só o texto dos links.
func plainLinks(text string) string { return link.ReplaceAllString(text, "$1") }

// sectionsOf são os títulos de segundo e terceiro nível, fora dos blocos de código.
func sectionsOf(text string) []section {
	var out []section
	used := map[string]int{}
	fenced, at := false, 0
	for line := range strings.Lines(text) {
		start := at
		at += len(line)
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
		}
		marks, title, _ := strings.Cut(line, " ")
		if fenced || marks != "##" && marks != "###" {
			continue
		}
		title = strings.TrimSpace(strings.NewReplacer("`", "", "**", "").Replace(plainLinks(title)))
		id := anchorOf(title)
		used[id]++
		if n := used[id]; n > 1 {
			id = fmt.Sprintf("%s-%d", id, n-1)
		}
		for i := range out {
			if out[i].end == 0 && out[i].level >= len(marks) {
				out[i].end = start
			}
		}
		out = append(out, section{Section: Section{ID: id, Title: title}, level: len(marks), start: start, body: at})
	}
	for i := range out {
		if out[i].end == 0 {
			out[i].end = len(text)
		}
	}
	return out
}

var notInAnchor = regexp.MustCompile(`[^\p{L}\p{N}\p{M} _-]`)

// anchorOf é a âncora que o GitHub e o GitLab dão ao título.
func anchorOf(title string) string {
	return strings.ReplaceAll(notInAnchor.ReplaceAllString(strings.ToLower(title), ""), " ", "-")
}

// Page é o que read_guide devolve.
type Page struct {
	Version string `json:"version" jsonschema:"versão da plataforma a que o guia corresponde"`
	Guide
	Section string `json:"section,omitempty"`
	Text    string `json:"text" jsonschema:"Markdown; os links para outros guias trazem o id e, depois de #, a seção"`
	// Truncated diz que o texto não veio inteiro.
	Truncated bool      `json:"truncated" jsonschema:"o texto foi cortado: leia o resto por section"`
	Sections  []Section `json:"sections,omitempty" jsonschema:"as seções do guia, quando o texto não veio inteiro"`
}

// Read devolve um guia ou uma seção dele. O id sai de uma lista fechada: nunca vira um caminho.
// Aceita também "guia#seção", como nos links dos textos.
func (l *Library) Read(id, wanted string) (Page, error) {
	id, anchor, _ := strings.Cut(strings.TrimSpace(id), "#")
	if wanted = strings.TrimPrefix(strings.TrimSpace(wanted), "#"); wanted == "" {
		wanted = anchor
	}
	g := l.byID[id]
	if g == nil {
		return Page{}, fmt.Errorf("%w: não há um guia com esse id; use search_guides para ver os que existem", cp.ErrNotFound)
	}
	page := Page{Version: l.version, Guide: g.Guide}
	if wanted == "" {
		page.Text = g.text
		if len(g.text) > maxText {
			page.Text, page.Truncated, page.Sections = cut(g.text, openingText), true, g.list()
		}
		return page, nil
	}
	s := g.find(wanted)
	if s == nil {
		return Page{}, fmt.Errorf("%w: o guia %s não tem essa seção; as dele são: %s", cp.ErrNotFound, id, g.sectionIDs())
	}
	page.Section, page.Text = s.ID, g.text[s.start:s.end]
	if len(page.Text) > maxText {
		page.Text, page.Truncated, page.Sections = cut(page.Text, maxText), true, g.list()
	}
	return page, nil
}

// find acha a seção pela âncora ou pelo título, sem acento nem maiúscula.
func (g *guide) find(wanted string) *section {
	for i := range g.sections {
		if s := &g.sections[i]; s.ID == wanted || fold(s.Title) == fold(wanted) || fold(s.ID) == fold(wanted) {
			return s
		}
	}
	return nil
}

func (g *guide) list() []Section {
	out := make([]Section, len(g.sections))
	for i, s := range g.sections {
		out[i] = s.Section
	}
	return out
}

func (g *guide) sectionIDs() string {
	ids := make([]string, len(g.sections))
	for i, s := range g.sections {
		ids[i] = s.ID
	}
	return strings.Join(ids, ", ")
}

// cut corta no fim de uma linha, em até limit bytes.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	text = text[:limit]
	if i := strings.LastIndexByte(text, '\n'); i > 0 {
		return text[:i+1]
	}
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text
}
