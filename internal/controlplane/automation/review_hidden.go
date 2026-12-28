package automation

import (
	"maps"
	"slices"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// O diff vai ao revisor como é: limpo, ele não bateria com o arquivo nem mostraria o
// problema. O que não se vê nele é contado à parte, pela plataforma.

// Limites do que se conta de um arquivo.
const (
	maxHiddenLines = 50
	maxHiddenCodes = 10
)

// HiddenReport são as linhas acrescentadas de um arquivo com algo que não se vê.
type HiddenReport struct {
	Notice string       `json:"notice"`
	Lines  []HiddenLine `json:"lines"`
	// More são as linhas que passaram do limite.
	More int `json:"moreLines,omitempty"`
}

// HiddenLine é uma linha, pelo número no arquivo novo, e os códigos que ela esconde, sem
// repetir.
type HiddenLine struct {
	Line  int      `json:"line"`
	Codes []string `json:"codes"`
	// More diz que há outros códigos.
	More bool `json:"moreCodes,omitempty"`
}

const hiddenNotice = "Aviso da plataforma: estas linhas acrescentadas têm caracteres que uma pessoa não vê ao revisar. Eles podem ser legítimos, como os que juntam emojis ou letras de alguns idiomas, ou esconder um texto ou um comportamento. Avalie, e comente na linha se não houver um bom motivo."

// hiddenLines acha as linhas com algo que não se vê, em ordem. O BOM no começo do arquivo e
// o que o diff trocou por não ser UTF-8, que aparece como �, não contam.
func hiddenLines(added map[int]string) []HiddenLine {
	var out []HiddenLine
	for _, n := range slices.Sorted(maps.Keys(added)) {
		line := HiddenLine{Line: n}
		cp.EachHidden(added[n], func(at int, r rune) bool {
			if r == utf8.RuneError || r == '\ufeff' && n == 1 && at == 0 {
				return true
			}
			code := cp.RuneCode(r)
			if slices.Contains(line.Codes, code) {
				return true
			}
			line.More = len(line.Codes) == maxHiddenCodes
			if !line.More {
				line.Codes = append(line.Codes, code)
			}
			return !line.More
		})
		if len(line.Codes) > 0 {
			out = append(out, line)
		}
	}
	return out
}

func hiddenReport(lines []HiddenLine) *HiddenReport {
	if len(lines) == 0 {
		return nil
	}
	shown := min(len(lines), maxHiddenLines)
	return &HiddenReport{Notice: hiddenNotice, Lines: lines[:shown], More: len(lines) - shown}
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
