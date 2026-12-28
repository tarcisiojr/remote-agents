package controlplane

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"remote-agents/internal/protocol"
)

// HiddenRune diz se r é de controle ou de formatação. Sozinha, só serve para os nomes que vêm
// do diretório da empresa; para o resto, a regra é a de HasHidden.
func HiddenRune(r rune) bool {
	return r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
}

// colored é o que pede a versão colorida do emoji antes dele.
const colored = '\ufe0f'

// takesColor diz se r é um símbolo que pode ter a versão colorida. Depois de outro
// caractere, ou repetido, colored não aparece.
func takesColor(r rune) bool {
	return strings.ContainsRune("©®‼⁉ℹ〰", r) || r >= '\u2000' && !protocol.Invisible(r) && unicode.In(r, unicode.So, unicode.Sm)
}

// colors diz se o colored entre before e after aparece: depois de um símbolo ou no meio de um
// emoji de tecla, como 1️⃣.
func colors(before rune, after string) bool {
	return takesColor(before) || strings.ContainsRune("0123456789#*", before) && strings.HasPrefix(after, "\u20e3")
}

// EachHidden chama found com cada runa de s que quem lê não veria, até ela devolver false. Um
// byte que não é UTF-8 vem como utf8.RuneError. É a única regra do que se esconde num texto.
func EachHidden(s string, found func(at int, r rune) bool) {
	var last rune
	for i, r := range s {
		_, size := utf8.DecodeRuneInString(s[i:])
		hidden := HiddenRune(r) || protocol.Invisible(r) || r == utf8.RuneError && size == 1
		if hidden && (r != colored || !colors(last, s[i+size:])) && !found(i, r) {
			return
		}
		last = r
	}
}

// HasHidden diz se o texto tem algo que quem lê não veria.
func HasHidden(s string) bool {
	hidden := false
	EachHidden(s, func(int, rune) bool { hidden = true; return false })
	return hidden
}

// StripHidden tira de um texto de fora o que quem o revisa não veria, para que não chegue
// escondido a um prompt ou a um registro. O que separa linhas vira uma quebra, para não
// juntá-las, e o que não é UTF-8, um �.
func StripHidden(s string) string {
	return replaceHidden(strings.ReplaceAll(s, "\r\n", "\n"), func(r rune) string {
		if strings.ContainsRune("\r\v\f\u0085\u2028\u2029", r) {
			return "\n"
		}
		return ""
	})
}

// StripHiddenLine é StripHidden para o que ocupa uma linha só, como um título ou um nome.
func StripHiddenLine(s string) string {
	line := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	return line(StripHidden(line(s))) // de novo: o que saiu pode ter deixado espaços nas pontas
}

// ShowHidden troca o que não se vê pelo código, como <U+200B>.
func ShowHidden(s string) string {
	return replaceHidden(s, func(r rune) string { return "<" + RuneCode(r) + ">" })
}

// RuneCode é o código de uma runa, como U+200B.
func RuneCode(r rune) string { return fmt.Sprintf("%U", r) }

// replaceHidden troca cada runa que não se vê, e o que não é UTF-8 por �, que se vê.
func replaceHidden(s string, with func(r rune) string) string {
	var b strings.Builder
	next := 0
	EachHidden(s, func(at int, r rune) bool {
		b.WriteString(s[next:at])
		if r == utf8.RuneError {
			b.WriteRune(r)
		} else {
			b.WriteString(with(r))
		}
		_, size := utf8.DecodeRuneInString(s[at:])
		next = at + size
		return true
	})
	b.WriteString(s[next:])
	return b.String()
}

// JoinContext junta as instruções entregues ao agente, sem as vazias.
func JoinContext(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// ValidateRepoURL aceita só o endereço HTTPS de um repositório, sem
// credencial; vazio é aceito, porque nem tudo tem um.
func ValidateRepoURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.Count(strings.Trim(u.Path, "/"), "/") < 1 {
		return fmt.Errorf("%w: use a URL HTTPS do repositório (ex.: https://gitlab.com/grupo/projeto.git)", ErrInvalidInput)
	}
	return nil
}

var branchPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,100}$`)

func validateBranch(name string) error {
	if name != "" && (!branchPattern.MatchString(name) || strings.Contains(name, "..")) {
		return fmt.Errorf("%w: nome de branch inválido", ErrInvalidInput)
	}
	return nil
}

// RepoKey identifica um repositório sem depender de como a URL foi escrita.
func RepoKey(repoURL string) string {
	u, err := url.Parse(strings.TrimSpace(repoURL))
	if err != nil || u.Host == "" {
		return ""
	}
	path := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if path == "" {
		return ""
	}
	return strings.ToLower(u.Hostname() + "/" + path)
}

// secretPattern reconhece os formatos de credencial mais comuns.
var secretPattern = regexp.MustCompile(`r(?:at|sc)_[0-9a-f]{20}|whsec_[\w+/]{20}|glpat-[\w-]{10}|gh[pousr]_\w{20}|github_pat_\w{20}|sk-ant-[\w-]{10}|AKIA[0-9A-Z]{16}|xox[abprs]-[\w-]{10}|-----BEGIN [A-Z ]*PRIVATE KEY`)

// LooksLikeSecret diz se o texto tem algo no formato de uma credencial.
func LooksLikeSecret(text string) bool { return secretPattern.MatchString(text) }

// minSecretLength evita recusar textos por valores curtos e comuns ("true", "8080").
const minSecretLength = 8
