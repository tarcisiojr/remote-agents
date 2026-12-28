package controlplane_test

import (
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestRepoKey(t *testing.T) {
	for in, want := range map[string]string{
		"https://GitLab.com/Grupo/API.git": "gitlab.com/grupo/api",
		"https://gitlab.com/grupo/api/":    "gitlab.com/grupo/api",
		"https://gitlab.com/":              "",
		"":                                 "",
		"grupo/api":                        "",
	} {
		if got := cp.RepoKey(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestStripHidden(t *testing.T) {
	for _, c := range []struct{ nome, in, want string }{
		{"espaço de largura zero", "a\u200bb", "ab"},
		{"não-juntor de largura zero", "a\u200cb", "ab"},
		{"marca de ordem de bytes", "\ufeffab", "ab"},
		{"inversão de direção", "a\u202eb", "ab"},
		{"controles", "a\x00\x07\x1b\r\x7fb", "a\nb"},
		{"várias seguidas", "\u200b\u200c\ufeff", ""},
		{"quebra de linha e tabulação ficam", "a\n\tb", "a\n\tb"},
		{"texto comum fica", "Corrigir o login (#42)", "Corrigir o login (#42)"},
		{"acentos ficam", "ação, coração e pão", "ação, coração e pão"},
		{"outros alfabetos ficam", "日本語 и кириллица", "日本語 и кириллица"},
		{"vazio", "", ""},
	} {
		if got := cp.StripHidden(c.in); got != c.want {
			t.Errorf("%s: %q, esperava %q", c.nome, got, c.want)
		}
	}
}
