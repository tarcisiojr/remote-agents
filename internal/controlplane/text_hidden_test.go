package controlplane

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"
)

// Cada classe do que não se vê some, e o texto em volta fica.
func TestStripHiddenPorClasse(t *testing.T) {
	for name, hidden := range map[string]string{
		"controle": "\x1b", "largura zero": "\u200b", "junção": "\u200d", "não junção": "\u200c", "direção": "\u202e", "BOM": "\ufeff",
		"hífen invisível": "\u00ad", "marca de letra": "\U000e0061", "variação": "\ufe01", "variação de texto": "\ufe0e",
		"variação extra": "\U000e0100", "última variação": "\U000e01ef", "cor sem emoji": "\ufe0f", "junta grafemas": "\u034f",
		"hangul inicial": "\u115f", "hangul medial": "\u1160", "hangul vazio": "\u3164", "hangul estreito": "\uffa0",
		"braile vazio": "\u2800", "khmer": "\u17b4", "khitan": "\U00016fe4", "nota vazia": "\U0001d159",
		"uso privado": "\ue000", "uso privado extra": "\U000f0000", "não atribuído": "\u0378", "não é caractere": "\uffff",
		"várias": "\u200b\ufe0f\U000e0100\u3164",
	} {
		in := "a" + hidden + "ção"
		if got := StripHidden(in); got != "ação" {
			t.Errorf("%s: %q", name, got)
		}
		if !HasHidden(in) {
			t.Errorf("%s: não foi reconhecido", name)
		}
		if got := ShowHidden(in); !strings.HasPrefix(got, "a<U+") || !strings.HasSuffix(got, ">ção") || HasHidden(got) {
			t.Errorf("%s: mostrado como %q", name, got)
		}
	}
}

func TestStripHiddenPreservaOLegitimo(t *testing.T) {
	for name, text := range map[string]string{
		"emoji com cor": "pronto ❤\ufe0f ⚠\ufe0f ↔\ufe0f ©\ufe0f ‼\ufe0f 🎉", "tecla": "1\ufe0f\u20e3 #\ufe0f\u20e3 *\ufe0f\u20e3", "substituto": "a\ufffdb", "tom de pele": "👍🏽", "bandeira": "🇧🇷",
		"acentos": "ação, coração", "acento separado": "cafe\u0301", "japonês": "日本語のテスト", "chinês": "修复登录",
		"árabe": "شغّل الاختبارات", "hindi": "परीक्षण चलाएँ", "coreano": "로그인 수정", "hebraico": "שָׁלוֹם", "tailandês": "ทดสอบ",
		"quebras e tabulações": "a\n\tb", "espaço sem quebra": "a\u00a0b",
	} {
		if got := StripHidden(text); got != text || ShowHidden(text) != text {
			t.Errorf("%s: %q virou %q", name, text, got)
		}
	}
	for in, want := range map[string]string{
		"❤\ufe0f\ufe0f": "❤\ufe0f", "❤ \ufe0f": "❤ ", "1\ufe0f": "1", "a\ufe0f\u20e3": "a\u20e3", "1\ufe0f\u200b\u20e3": "1\u20e3", "👁\ufe0f\u200d🗨\ufe0f": "👁\ufe0f🗨\ufe0f",
		"❤\u200b\ufe0f": "❤", "葛\U000e0100": "葛", "a\u2028b\u2029c": "a\nb\nc",
		"a\rb\vc\fd\u0085e": "a\nb\nc\nd\ne", "a\r\nb": "a\nb", "a\r\rb": "a\n\nb", "a\xffb\xc3": "a\ufffdb\ufffd",
	} {
		if got := StripHidden(in); got != want {
			t.Errorf("%q: %q, esperava %q", in, got, want)
		}
	}
}

func TestStripHiddenLine(t *testing.T) {
	for in, want := range map[string]string{
		"Corrige\u2028Ordens": "Corrige Ordens", "a\r\nb\tc": "a b c", " \u200b a \u3164 ": "a", "\u200b": "", "pronto ❤\ufe0f": "pronto ❤\ufe0f",
	} {
		if got := StripHiddenLine(in); got != want {
			t.Errorf("%q: %q, esperava %q", in, got, want)
		}
	}
}

// Nada do que HasHidden acusa sobra depois de StripHidden: toda runa, sozinha e depois das
// que mudam a regra, e misturas ao acaso.
func TestStripHiddenNaoDeixaNadaEscondido(t *testing.T) {
	check := func(text string) {
		if got := StripHidden(text); HasHidden(got) || !utf8.ValidString(got) || StripHidden(got) != got || !HasHidden(text) && got != text {
			t.Fatalf("%+q virou %+q", text, got)
		}
		if line := StripHiddenLine(text); HasHidden(line) || strings.ContainsAny(line, "\n\t\r") {
			t.Fatalf("%+q virou a linha %+q", text, line)
		}
	}
	for r := rune(0); r <= utf8.MaxRune; r++ {
		check("a" + string(r) + "\ufe0f")
	}
	parts := []string{"a", " ", "\n", "❤", "\ufe0f", "\u200b", "\u200d", "\u2028", "\u3164", "\xff", "\ufffd", "\U000e0100", "é", "1", "\u20e3", "\r"}
	random := rand.New(rand.NewPCG(1, 2))
	for range 20_000 {
		var b strings.Builder
		for range random.IntN(8) {
			b.WriteString(parts[random.IntN(len(parts))])
		}
		check(b.String())
	}
}
