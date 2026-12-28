package automation

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// O diff vai ao revisor como é: limpo, ele não bateria com o arquivo nem mostraria o
// problema. O que não se vê nele é contado à parte, pela plataforma.

// Limites do que se detalha de uma parte do diff. O que passa deles é ao menos citado.
const (
	maxHiddenLines = 50
	maxHiddenCodes = 10
)

// HiddenReport são as linhas acrescentadas de uma parte do diff com algo que não se vê.
type HiddenReport struct {
	Notice string       `json:"notice"`
	Lines  []HiddenLine `json:"lines"`
	// Others são os números das linhas que passaram do limite, como "51-60, 72".
	Others string `json:"otherLines,omitempty"`
}

// HiddenLine é uma linha, pelo número no arquivo novo, e os códigos que ela esconde, sem
// repetir e dos mais raros no arquivo aos mais comuns.
type HiddenLine struct {
	Line  int      `json:"line"`
	Codes []string `json:"codes"`
	// More é quantos códigos passaram do limite.
	More int `json:"moreCodes,omitempty"`
	// rarity é em quantas linhas do arquivo está o código mais raro desta.
	rarity int
}

const hiddenNotice = "Aviso da plataforma: estas linhas acrescentadas, nesta parte do diff, têm caracteres que uma pessoa não vê ao revisar. Eles podem ser legítimos, como os que juntam emojis ou letras de alguns idiomas, ou esconder um texto ou um comportamento. Avalie, e comente na linha se não houver um bom motivo. otherLines são as demais linhas com algo assim, sem os códigos: confira-as também."

// hiddenLines acha as linhas com algo que não se vê, em ordem. O BOM no começo do arquivo e
// o que o diff trocou por não ser UTF-8, que aparece como �, não contam.
func hiddenLines(added map[int]string) []HiddenLine {
	var out []HiddenLine
	uses := map[string]int{} // em quantas linhas está cada código
	for _, n := range slices.Sorted(maps.Keys(added)) {
		line, seen := HiddenLine{Line: n}, map[rune]bool{}
		cp.EachHidden(added[n], func(at int, r rune) bool {
			if !seen[r] && r != utf8.RuneError && (r != '\ufeff' || n != 1 || at != 0) {
				seen[r] = true
				line.Codes = append(line.Codes, cp.RuneCode(r))
				uses[cp.RuneCode(r)]++
			}
			return true
		})
		if len(line.Codes) > 0 {
			out = append(out, line)
		}
	}
	// O mais raro vem primeiro: muitos emojis compostos não tiram do aviso o que destoa deles.
	for i := range out {
		line := &out[i]
		slices.SortStableFunc(line.Codes, func(a, b string) int { return cmp.Compare(uses[a], uses[b]) })
		line.rarity = uses[line.Codes[0]]
		line.More = max(0, len(line.Codes)-maxHiddenCodes)
		line.Codes = line.Codes[:len(line.Codes)-line.More]
	}
	return out
}

// hiddenReport avisa das linhas que estão na parte pedida.
func hiddenReport(lines []HiddenLine, part map[int]bool) *HiddenReport {
	lines = slices.DeleteFunc(lines, func(l HiddenLine) bool { return !part[l.Line] })
	if len(lines) == 0 {
		return nil
	}
	slices.SortStableFunc(lines, func(a, b HiddenLine) int { return cmp.Compare(a.rarity, b.rarity) })
	shown := lines[:min(len(lines), maxHiddenLines)]
	var others []int
	for _, l := range lines[len(shown):] {
		others = append(others, l.Line)
	}
	slices.SortFunc(shown, func(a, b HiddenLine) int { return cmp.Compare(a.Line, b.Line) })
	slices.Sort(others)
	return &HiddenReport{Notice: hiddenNotice, Lines: shown, Others: ranges(others)}
}

// ranges escreve números em ordem, juntando os seguidos: "51-60, 72".
func ranges(numbers []int) string {
	var out []string
	for i := 0; i < len(numbers); {
		end := i
		for end+1 < len(numbers) && numbers[end+1] == numbers[end]+1 {
			end++
		}
		text := strconv.Itoa(numbers[i])
		if end > i {
			text += "-" + strconv.Itoa(numbers[end])
		}
		out, i = append(out, text), end+1
	}
	return strings.Join(out, ", ")
}

// shownPaths são os caminhos como o revisor os lê e os devolve, na ordem de files: o que não
// se vê neles aparece pelo código. Dois arquivos nunca ficam com o mesmo.
func shownPaths(files []scm.FileDiff) []string {
	out := make([]string, len(files))
	taken := map[string]bool{}
	for _, f := range files {
		taken[f.Path] = true
	}
	for i, f := range files {
		out[i] = cp.ShowHidden(f.Path)
		if out[i] == f.Path {
			continue
		}
		for taken[out[i]] {
			out[i] += "'"
		}
		taken[out[i]] = true
	}
	return out
}
