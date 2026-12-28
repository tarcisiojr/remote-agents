package guides

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxQuery é o maior pedido de busca, em caracteres.
	MaxQuery = 200
	// maxHits e maxSections limitam os guias e as seções de cada um numa resposta.
	maxHits     = 5
	maxSections = 3
	maxExcerpt  = 240
)

// Results é o que search_guides devolve.
type Results struct {
	Version string `json:"version" jsonschema:"versão da plataforma a que os guias correspondem"`
	Guides  []Hit  `json:"guides"`
	Note    string `json:"note,omitempty"`
}

// Hit é um guia achado.
type Hit struct {
	Guide
	Sections []Match `json:"sections,omitempty" jsonschema:"as seções que casam com a busca"`
}

// Match é uma seção que casa, com um trecho dela.
type Match struct {
	Section
	Excerpt string `json:"excerpt"`
}

// weights é onde uma palavra aparece num guia.
type weights struct{ title, summary, heading, body int }

// stopWords não dizem do que é a pergunta. Já sem acento.
var stopWords = func() map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(`a o as os um uma uns umas de do da dos das em no na nos nas num numa por pelo pela pelos pelas
		para pra com sem que se e ou ao aos eu me meu minha quero queria posso consigo da como fazer faco faz ter tem quando onde
		qual quais isso esse essa este esta ser sao foi ja mais toda todo cada plataforma agente`) {
		out[w] = true
	}
	return out
}()

// synonyms são os outros nomes que as pessoas dão ao que os guias escrevem de um jeito só.
var synonyms = map[string]string{
	"etiqueta": "label", "tag": "label", "kanban": "quadro", "board": "quadro", "card": "cartao", "ticket": "issue",
	"pipeline": "ci", "senha": "login", "segredo": "variaveis", "secret": "variaveis", "cron": "agendamento", "noite": "agendamento",
	"diariamente": "agendamento", "pr": "mr", "review": "revisao", "teams": "chat", "2fa": "fator", "custo": "orcamento",
}

var accents = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "é", "e", "ê", "e", "è", "e", "í", "i",
	"ó", "o", "ô", "o", "õ", "o", "ö", "o", "ú", "u", "ü", "u", "ç", "c")

// fold tira a maiúscula e o acento, também o que vem separado da letra.
func fold(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, accents.Replace(strings.ToLower(text)))
}

func words(text string) []string {
	return strings.FieldsFunc(fold(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// stem junta as formas de uma palavra: "revisar", "revisor" e "revisão" viram "revis".
func stem(word string) string {
	n := utf8.RuneCountInString(word)
	if n < 5 {
		return strings.TrimSuffix(word, "s")
	}
	return string([]rune(word)[:max(4, min(n-2, 6))])
}

func termsOf(g *guide) map[string]weights {
	out := map[string]weights{}
	count := func(text string, add func(*weights)) {
		for _, w := range words(text) {
			t := out[stem(w)]
			add(&t)
			out[stem(w)] = t
		}
	}
	count(g.Title, func(w *weights) { w.title++ })
	count(g.Summary, func(w *weights) { w.summary++ })
	for _, s := range g.sections {
		count(s.Title, func(w *weights) { w.heading++ })
	}
	count(g.text, func(w *weights) { w.body++ })
	return out
}

func (w weights) score() float64 {
	some := func(n int, points float64) float64 {
		if n > 0 {
			return points
		}
		return 0
	}
	return some(w.title, 6) + some(w.summary, 3) + some(w.heading, 3) + math.Log2(float64(1+w.body))
}

// queryStems são as palavras que contam na pergunta, cada uma com os sinônimos dela.
func queryStems(query string) [][]string {
	var out [][]string
	for _, w := range words(query) {
		if stopWords[w] {
			continue
		}
		alternatives := []string{stem(w)}
		if same := synonyms[w]; same != "" {
			alternatives = append(alternatives, stem(same))
		}
		out = append(out, alternatives)
	}
	return out
}

// Search acha os guias que respondem à pergunta, do mais ao menos provável. Sem query, devolve o
// índice.
func (l *Library) Search(query string) Results {
	out := Results{Version: l.version, Guides: []Hit{}}
	query = strings.TrimSpace(query)
	if runes := []rune(query); len(runes) > MaxQuery {
		query = string(runes[:MaxQuery])
	}
	if query == "" {
		for _, g := range l.guides {
			out.Guides = append(out.Guides, Hit{Guide: g.Guide})
		}
		return out
	}
	stems := queryStems(query)
	type ranked struct {
		*guide
		score float64
	}
	var found []ranked
	for _, g := range l.guides {
		total := 0.0
		for _, alternatives := range stems {
			best := 0.0
			for _, s := range alternatives {
				if w, ok := g.terms[s]; ok {
					best = max(best, w.score()*l.rarity(s))
				}
			}
			total += best
		}
		if total > 0 {
			found = append(found, ranked{g, total})
		}
	}
	slices.SortStableFunc(found, func(a, b ranked) int { return cmp.Compare(b.score, a.score) })
	for _, r := range found[:min(len(found), maxHits)] {
		out.Guides = append(out.Guides, Hit{Guide: r.Guide, Sections: r.matches(stems)})
	}
	if len(found) == 0 {
		out.Note = "Nenhum guia fala disso. Tente outras palavras ou chame sem query para ver o índice."
	}
	return out
}

// rarity vale mais para a palavra que está em poucos guias.
func (l *Library) rarity(stem string) float64 {
	n := 0
	for _, g := range l.guides {
		if _, ok := g.terms[stem]; ok {
			n++
		}
	}
	return math.Log(1 + float64(len(l.guides))/float64(max(n, 1)))
}

// matches são as seções do guia com mais palavras da pergunta.
func (g *guide) matches(stems [][]string) []Match {
	type ranked struct {
		Match
		score int
	}
	var found []ranked
	for i, s := range g.sections {
		end := s.end
		if i+1 < len(g.sections) {
			end = min(end, g.sections[i+1].start) // a subseção conta por si
		}
		in, titled := stemsOf(g.text[s.body:end]), stemsOf(s.Title)
		score := 0
		for _, alternatives := range stems {
			hit := func(in map[string]bool) bool {
				return slices.ContainsFunc(alternatives, func(s string) bool { return in[s] })
			}
			if hit(titled) {
				score += 3
			}
			if hit(in) {
				score++
			}
		}
		if score > 0 {
			found = append(found, ranked{Match{s.Section, excerpt(g.text[s.body:end], stems)}, score})
		}
	}
	slices.SortStableFunc(found, func(a, b ranked) int { return cmp.Compare(b.score, a.score) })
	out := []Match{}
	for _, r := range found[:min(len(found), maxSections)] {
		out = append(out, r.Match)
	}
	return out
}

func stemsOf(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range words(text) {
		out[stem(w)] = true
	}
	return out
}

// excerpt é a linha da seção com mais palavras da pergunta.
func excerpt(text string, stems [][]string) string {
	best, most := "", -1
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "|--") {
			continue
		}
		in, hits := stemsOf(line), 0
		for _, alternatives := range stems {
			if slices.ContainsFunc(alternatives, func(s string) bool { return in[s] }) {
				hits++
			}
		}
		if hits > most {
			best, most = line, hits
		}
	}
	best = plainLinks(best)
	if runes := []rune(best); len(runes) > maxExcerpt {
		return string(runes[:maxExcerpt-1]) + "…"
	}
	return best
}
