package automation_test

import (
	"context"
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
	r.Change.Title, r.Change.Description = "a\u3164b", "c\ufe01d"
	if _, err := e.Store.PutReview(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if got := e.read("", 0); got.Title != "ab" || got.Description != "cd" {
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
	if got.Hidden == nil || got.Hidden.More != 0 || got.Hidden.Notice == "" ||
		fmt.Sprint(got.Hidden.Lines) != "[{3 [U+3164 U+200B] false} {5 [U+FEFF] false} {30 [U+E0100] false}]" {
		t.Errorf("aviso: %+v", got.Hidden)
	}
	e.submit("ok", finding(3, "A linha esconde U+3164."))
	if r := e.review(); len(r.Comments) != 1 || r.Comments[0].Line != 3 {
		t.Errorf("comentário na linha apontada: %+v", r.Comments)
	}
}

func TestAvisoDoDiffTemLimite(t *testing.T) {
	var patch strings.Builder
	patch.WriteString("@@ -0,0 +1,70 @@\n+")
	for r := '\ue000'; r < '\ue00b'; r++ { // onze códigos numa linha
		patch.WriteRune(r)
	}
	patch.WriteString("\n" + strings.Repeat("+a\u200b\n", 69))
	e := startReview(t, func(*scm.Change) {}, scm.FileDiff{Path: "a.go", OldPath: "a.go", Patch: patch.String()})
	got := e.read("a.go", 0).Hidden
	if got == nil || len(got.Lines) != 50 || got.More != 20 || len(got.Lines[0].Codes) != 10 || !got.Lines[0].More || got.Lines[1].More {
		t.Errorf("aviso: %+v", got)
	}
	if files := e.read("", 0).Files; files[0].HiddenLines != 70 {
		t.Errorf("a contagem é de todas: %+v", files)
	}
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
	if got := e.read("", 0).Previous; len(got) != 1 || got[0].Path != paths[0] {
		t.Errorf("comentário anterior: %+v", got)
	}
}
