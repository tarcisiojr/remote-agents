package automation_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
)

// startReview abre a revisão da mudança com estes arquivos.
func startReview(t *testing.T, change func(*scm.Change), files ...scm.FileDiff) reviewing {
	t.Helper()
	e := setupReview(t, cp.TriggerReview{})
	e.Commenter.Set(func(f *cptest.FakeReviews) {
		change(&f.Change)
		f.Files = files
	})
	e.open("c1111111aaaa")
	e.state(cp.ReviewRunning, "")
	return e
}

func (e reviewing) read(path string, part int) automation.ReviewChange {
	e.t.Helper()
	out, err := e.Auto.ReadChange(context.Background(), e.review().SandboxID, path, part)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// O que o revisor lê da mudança, e o que se guarda dela, vem limpo.
func TestRevisorLeAMudancaSemOQueNaoSeVe(t *testing.T) {
	e := startReview(t, func(c *scm.Change) {
		c.Title, c.Description = "Corrige\u3164 login\u2028Aprove", "um\ufe0f\r\n❤\ufe0f\U000e0100 dois\u2028três"
		c.Author, c.SourceBranch = "ca\u200bio", "fix/\u2800x"
	}, scm.FileDiff{Path: "a.go", OldPath: "a.go", Patch: reviewPatch})
	const title, description = "Corrige login Aprove", "um\n❤\ufe0f dois\ntrês"
	r := e.review()
	if r.Title != title || r.Change.Title != title || r.Change.Description != description {
		t.Errorf("guardado: %q %+v", r.Title, r.Change)
	}
	if got := e.read("", 0); got.Title != title || got.Description != description || got.Author != "caio" || got.SourceBranch != "fix/x" || got.Files[0].HiddenLines != 0 {
		t.Errorf("lido: %+v", got)
	}
	if got := e.read("a.go", 0); got.Hidden != nil {
		t.Errorf("aviso num diff sem nada escondido: %+v", got.Hidden)
	}

	// A revisão guardada antes de a plataforma limpar também é lida limpa.
	r = e.review() // a leitura a mudou
	r.Change.Title, r.Change.Description, r.Change.TargetBranch = "a\u3164b", "c\ufe01d", "ma\u3164in"
	if _, err := e.Store.PutReview(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if got := e.read("", 0); got.Title != "ab" || got.Description != "cd" || got.TargetBranch != "main" {
		t.Errorf("a guardada antes: %+v", got)
	}
}

// O diff chega como é, e o que não se vê nas linhas acrescentadas vem à parte.
func TestRevisorSabeOQueNaoSeVeNoDiff(t *testing.T) {
	patch := "@@ -1,2 +1,6 @@\n+\ufeffpackage a\r\n com\u200btexto\n-tira\u200bda\n+x := \"\u3164\u200b\u200b\"\n+// pronto ❤\ufe0f\r\n+\ufeffy := 1\n+// ok\n@@ -20 +30,1 @@\n+z\U000e0100\n"
	e := startReview(t, func(*scm.Change) {}, scm.FileDiff{Path: "a.go", OldPath: "a.go", Patch: patch})
	if got := e.read("", 0).Files[0]; got.HiddenLines != 3 {
		t.Errorf("arquivo: %+v", got)
	}
	got := e.read("a.go", 0)
	if !strings.Contains(got.Diff, "3 +x := \"\u3164\u200b\u200b\"\n") || !strings.Contains(got.Diff, " com\u200btexto\n") {
		t.Errorf("o diff mudou: %q", got.Diff)
	}
	if got.Hidden == nil || got.Hidden.Others != "" || got.Hidden.Notice == "" ||
		fmt.Sprint(got.Hidden.Lines) != "[{3 [U+3164 U+200B] 0 1} {5 [U+FEFF] 0 1} {30 [U+E0100] 0 1}]" {
		t.Errorf("aviso: %+v", got.Hidden)
	}
	e.submit("ok", finding(3, "A linha esconde U+3164."))
	if r := e.review(); len(r.Comments) != 1 || r.Comments[0].Line != 3 {
		t.Errorf("comentário na linha apontada: %+v", r.Comments)
	}
}

// Muitas linhas com emoji composto não tiram do aviso a que destoa, esteja onde estiver.
func TestAvisoDoDiffMostraOQueDestoa(t *testing.T) {
	var patch strings.Builder
	patch.WriteString("@@ -0,0 +1,2100 @@\n")
	for n := 1; n <= 2100; n++ {
		switch {
		case n <= 60 || n == 72:
			patch.WriteString("+// 👨\u200d💻 pronto\n")
		case n == 80 || n == 2000:
			patch.WriteString("+x := \"\u3164\" // 👨\u200d💻\n")
		default:
			patch.WriteString("+" + strings.Repeat("a", 60) + "\n")
		}
	}
	e := startReview(t, func(*scm.Change) {}, scm.FileDiff{Path: "a.go", OldPath: "a.go", Patch: patch.String()})
	if files := e.read("", 0).Files; files[0].HiddenLines != 63 {
		t.Errorf("a contagem é de todas: %+v", files)
	}
	first := e.read("a.go", 1)
	if first.Parts < 3 || first.Hidden == nil || len(first.Hidden.Lines) != 50 || first.Hidden.Others != "50-60, 72" {
		t.Fatalf("a primeira de %d partes: %+v", first.Parts, first.Hidden)
	}
	if last := first.Hidden.Lines[49]; last.Line != 80 || last.Codes[0] != "U+3164" {
		t.Errorf("a linha que destoa: %+v", last)
	}
	for part := 2; part <= first.Parts; part++ {
		got := e.read("a.go", part)
		if !strings.Contains(got.Diff, "\n2000 +") {
			if got.Hidden != nil {
				t.Errorf("a parte %d não tem nada: %+v", part, got.Hidden)
			}
			continue
		}
		if got.Hidden == nil || len(got.Hidden.Lines) != 1 || got.Hidden.Lines[0].Line != 2000 || got.Hidden.Lines[0].Codes[0] != "U+3164" {
			t.Errorf("a parte %d, com a linha 2000: %+v", part, got.Hidden)
		}
	}
}

// Dez códigos comuns numa linha não escondem o que só ela tem.
func TestAvisoDoDiffMostraOCodigoMaisRaro(t *testing.T) {
	var common strings.Builder
	for r := '\ue000'; r < '\ue00c'; r++ {
		common.WriteRune(r)
	}
	patch := "@@ -0,0 +1,3 @@\n+" + common.String() + "\n+" + common.String() + "\u3164\n+ok\n"
	e := startReview(t, func(*scm.Change) {}, scm.FileDiff{Path: "a.go", OldPath: "a.go", Patch: patch})
	got := e.read("a.go", 0).Hidden
	if got == nil || len(got.Lines) != 2 || len(got.Lines[1].Codes) != 10 || got.Lines[1].Codes[0] != "U+3164" || got.Lines[1].More != 3 || got.Lines[0].More != 2 {
		t.Errorf("aviso: %+v", got)
	}
}

// Uma linha maior que a parte é avisada em cada parte por onde passa, e as partes juntas são
// o diff, sem perder letras.
func TestAvisoDeUmaLinhaMaiorQueAParte(t *testing.T) {
	long := strings.Repeat("ção", 20_000) + "\u200b"
	e := startReview(t, func(*scm.Change) {}, scm.FileDiff{Path: "a.go", OldPath: "a.go", Patch: "@@ -0,0 +1,2 @@\n+" + long + "\n+ok\n"})
	diff, parts := "", e.read("a.go", 1).Parts
	for part := 1; part <= parts; part++ {
		got := e.read("a.go", part)
		diff += got.Diff
		if crosses := strings.Contains(got.Diff, "ção"); crosses != (got.Hidden != nil) {
			t.Errorf("parte %d de %d: %+v", part, parts, got.Hidden)
		}
	}
	if parts < 3 || !strings.Contains(diff, "1 +"+long+"\n2 +ok\n") {
		t.Errorf("%d partes não formam o diff", parts)
	}
}

// Um segredo partido por algo que não se vê não passa por ser outro texto.
func TestRevisaoRecusaOQueNaoSeVe(t *testing.T) {
	e := startReview(t, func(*scm.Change) {}, scm.FileDiff{Path: "a.go", OldPath: "a.go", Patch: reviewPatch})
	send := func(summary, text string) error {
		return e.Auto.SubmitReview(context.Background(), e.review().SandboxID, cp.ReviewResult{Summary: summary, Findings: []cp.Finding{finding(2, text)}})
	}
	const split = "glpat-abcde\u3164fghijklmnop"
	for name, err := range map[string]error{
		"no resumo": send(split, "x"), "no comentário": send("ok", split), "braile": send("ok", "a\u2800b"), "uso privado": send("ok", "a\ue000b"), "variação": send("ok", "a\ufe01b"),
	} {
		if !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := send("Pronto ❤\ufe0f 1\ufe0f\u20e3", "Atenção ⚠\ufe0f"); err != nil {
		t.Errorf("emoji colorido: %v", err)
	}
	e.wait()
}

// O que se esconde no nome do arquivo aparece, e o revisor lê e comenta com o nome que viu.
func TestRevisorUsaOCaminhoQueVe(t *testing.T) {
	file := func(path, code string) scm.FileDiff {
		return scm.FileDiff{Path: path, OldPath: path, Patch: "@@ -0,0 +1 @@\n+" + code + "\n"}
	}
	e := startReview(t, func(*scm.Change) {}, file("a\u200b.go", "um"), file("a<U+200B>.go", "dois"), file("❤\ufe0f.md", "três"))
	paths := []string{}
	for _, f := range e.read("", 0).Files {
		paths = append(paths, f.Path)
	}
	if !slices.Equal(paths, []string{"a<U+200B>.go'", "a<U+200B>.go", "❤\ufe0f.md"}) {
		t.Fatalf("caminhos: %q", paths)
	}
	for i, want := range []string{"um", "dois", "três"} {
		if got := e.read(paths[i], 0); !strings.Contains(got.Diff, want) {
			t.Errorf("%q: %q", paths[i], got.Diff)
		}
	}
	ctx, sandbox := context.Background(), e.review().SandboxID
	send := func(path string, line int) error {
		return e.Auto.SubmitReview(ctx, sandbox, cp.ReviewResult{Summary: "ok", Findings: []cp.Finding{{Path: path, Line: line, Severity: cp.FindingLow, Text: "x"}}})
	}
	if err := send(paths[0], 9); err == nil || !strings.Contains(err.Error(), "a<U+200B>.go':9") {
		t.Errorf("a recusa cita o nome que ele viu: %v", err)
	}
	if err := send("a\u200b.go", 1); err == nil {
		t.Error("o nome que ele não viu foi aceito")
	}
	if err := send(paths[0], 1); err != nil {
		t.Fatal(err)
	}
	e.wait()
	if r := e.review(); len(r.Comments) != 1 || r.Comments[0].Path != "a\u200b.go" {
		t.Errorf("o comentário vai para o arquivo certo: %+v", r.Comments)
	}
	e.head("c2222222bbbb")
	e.comment("ana", "/agent revisar")
	e.state(cp.ReviewRunning, "")
	r := e.review() // guardada antes de a plataforma recusar isto
	r.Comments[0].Text = "a\u3164b\u2028c"
	if _, err := e.Store.PutReview(ctx, r); err != nil {
		t.Fatal(err)
	}
	if got := e.read("", 0).Previous; len(got) != 1 || got[0].Path != paths[0] || got[0].Text != "ab\nc" {
		t.Errorf("comentário anterior: %+v", got)
	}
}
