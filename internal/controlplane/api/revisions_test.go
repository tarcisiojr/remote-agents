package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// Duas pessoas leem a mesma política e as duas salvam: a segunda recebe 409, e nada muda.
// Quem não manda a revisão grava como antes.
func TestPoliticasComRevisao(t *testing.T) {
	h := newFullHarness(t)
	base := h.ts.URL + "/api/v1"
	admin := h.login(t, ops)
	send := func(method, path, body string) (int, string) { return do(t, admin, method, base+path, body, csrf) }
	_, body := send(http.MethodPost, "/teams", `{"name":"Web"}`)
	var team struct{ ID string }
	if err := json.Unmarshal([]byte(body), &team); err != nil || team.ID == "" {
		t.Fatal(body)
	}
	auditLog := func() int {
		log, err := h.store.PageAudit(t.Context(), cp.PageQuery{Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		return len(log)
	}
	const profile = `{"personalSkills":true,"commands":false,"maxFileKb":256,"maxFiles":%,"maxSkills":30,"maxLevelKb":1024,"personalPlaybooks":true,"maxPlaybooks":50,"personalMcp":true,"maxMcpServers":10,"maxMcpKb":1024,"mcpSeconds":60,"mcpLogins":false}`
	const teamProfile = `{"personalSkills":%,"commands":true,"personalPlaybooks":true,"personalMcp":true,"mcpLogins":true}`
	for path, c := range map[string]struct {
		body   string
		values [3]string
		status int
	}{
		"/limits":                               {`{"notesPerHour":%}`, [3]string{"41", "42", "43"}, http.StatusNoContent},
		"/token-policy":                         {`{"enabled":true,"maxDays":%,"loginDays":0}`, [3]string{"41", "42", "43"}, http.StatusNoContent},
		"/webhook-policy":                       {`{"enabled":true,"hosts":["%.example.com"]}`, [3]string{"a", "b", "c"}, http.StatusOK},
		"/profile-policy":                       {profile, [3]string{"41", "42", "43"}, http.StatusNoContent},
		"/teams/" + team.ID + "/profile-policy": {teamProfile, [3]string{"false", "true", "false"}, http.StatusNoContent},
	} {
		t.Run(path, func(t *testing.T) {
			read := func() (string, string) {
				t.Helper()
				status, body := send(http.MethodGet, path, "")
				var got struct{ Revision string }
				if err := json.Unmarshal([]byte(body), &got); err != nil || status != http.StatusOK || got.Revision == "" {
					t.Fatalf("%d %s", status, body)
				}
				return got.Revision, body
			}
			with := func(value, revision string) string {
				body := strings.Replace(c.body, "%", value, 1)
				if revision != "" {
					body = strings.TrimSuffix(body, "}") + `,"revision":"` + revision + `"}`
				}
				return body
			}
			seen, _ := read()
			if status, got := send(http.MethodPut, path, with(c.values[0], seen)); status != c.status {
				t.Fatalf("a primeira: %d %s", status, got)
			}
			_, now := read()
			audited := auditLog()
			if status, got := send(http.MethodPut, path, with(c.values[1], seen)); status != http.StatusConflict || !strings.Contains(got, `"revision_changed"`) {
				t.Errorf("a segunda: %d %s", status, got)
			}
			if path == "/limits" {
				if status, got := send(http.MethodDelete, path+"?revision="+seen, ""); status != http.StatusConflict || !strings.Contains(got, `"revision_changed"`) {
					t.Errorf("voltar ao padrão: %d %s", status, got)
				}
			}
			if _, after := read(); after != now || auditLog() != audited {
				t.Errorf("a recusa mudou algo: %s", after)
			}
			if status, got := send(http.MethodPut, path, with(c.values[1], "")); status != c.status {
				t.Errorf("sem revisão: %d %s", status, got)
			}
			seen, _ = read()
			if path == "/limits" {
				if status, got := send(http.MethodDelete, path+"?revision="+seen, ""); status != http.StatusNoContent {
					t.Errorf("voltar ao padrão com a de agora: %d %s", status, got)
				}
				return
			}
			if status, got := send(http.MethodPut, path, with(c.values[2], seen)); status != c.status {
				t.Errorf("com a de agora: %d %s", status, got)
			}
		})
	}
}

// O corpo dos limites recusa o que não conhece, e o que falta fica como está.
func TestCorpoDosLimites(t *testing.T) {
	h := newFullHarness(t)
	url := h.ts.URL + "/api/v1/limits"
	c := h.login(t, ops)
	for _, s := range []struct {
		method, url, body string
		status            int
		want              string
	}{
		{http.MethodPut, url, `{"sizes":[{"name":"Grande","cpus":4,"memoryMb":8192}]}`, http.StatusNoContent, ""},
		{http.MethodPut, url, `{"notesPerHour":12}`, http.StatusNoContent, ""},
		{http.MethodGet, url, "", http.StatusOK, `"name":"Grande"`},
		{http.MethodGet, url, "", http.StatusOK, `"notesPerHour":12`},
		{http.MethodPut, url, `{"outro":1}`, http.StatusBadRequest, "campo desconhecido"},
		{http.MethodPut, url, `{"notesPerHour":"x"}`, http.StatusBadRequest, `"notesPerHour"`},
		{http.MethodPost, url + "/preview", `{"outro":1}`, http.StatusBadRequest, "campo desconhecido"},
		{http.MethodPost, url + "/preview", `{`, http.StatusBadRequest, ""},
		{http.MethodPost, url + "/preview", `{"notesPerHour":13}`, http.StatusOK, "suspended"},
	} {
		if status, got := do(t, c, s.method, s.url, s.body, csrf); status != s.status || !strings.Contains(got, s.want) {
			t.Errorf("%s %s: %d %s", s.method, s.body, status, got)
		}
	}
}
