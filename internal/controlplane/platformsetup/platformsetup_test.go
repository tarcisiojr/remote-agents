package platformsetup_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/chat"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/platformsetup"
	"remote-agents/internal/controlplane/screens"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/slack"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/webhooks"
)

const repo = "https://gitlab.com/acme/api.git"

var ctx = context.Background()

type env struct {
	*testing.T
	cptest.AutoEnv
	setup *platformsetup.Service
	db    *storetest.Faulty
	log   *bytes.Buffer
	deps  platformsetup.Deps
}

// start monta a consulta com os serviços de verdade, sobre um banco que falha quando se pede.
func start(t *testing.T) *env {
	t.Helper()
	e := &env{T: t, AutoEnv: cptest.SetupAuto(t, cptest.Accounts{Username: "ana"}), log: &bytes.Buffer{}}
	e.db = storetest.NewFaulty(e.Store)
	e.Build(cptest.Config(), e.db, e.Prov, cptest.LiveAll{Store: e.Store}, nil)
	log := slog.New(slog.NewTextHandler(e.log, nil))
	vault := secrets.NewStore(secrets.NewMemory())
	accounts := connections.New(e.db, vault, cptest.SCM(&cptest.Commenter{}), e.Svc, log)
	e.BuildAuto(e.db, e.Svc.Accounts())
	sender, err := webhooks.NewSender("", "")
	e.must(err)
	e.deps = platformsetup.Deps{
		Platform: e.Svc, Accounts: accounts, Automation: e.Auto, Links: screens.Links{PublicURL: "https://agentes.example.com"}, Version: "1.2.3", Log: log,
		Webhooks: webhooks.New(e.db, vault, e.Svc, sender, nil, log),
		Chat:     chat.New(chat.Deps{Store: e.db, Vault: vault, Platform: e.Svc, Log: log, Now: time.Now, Providers: []chat.Provider{slack.New("", chat.NewClient(nil))}}),
		TeamAccounts: func(ctx context.Context, user cp.User, teamID string) ([]cp.Connection, error) {
			return accounts.Team(teamID).List(ctx, user)
		},
		Offers: platformsetup.Offers{Preview: true},
	}
	e.setup = platformsetup.New(e.deps)
	return e
}

func (e *env) must(err error) {
	e.Helper()
	if err != nil {
		e.Fatal(err)
	}
}

// sandbox põe no banco uma sandbox ligada da pessoa, com o que change muda.
func (e *env) sandbox(id string, owner cp.User, change func(*cp.Sandbox)) {
	e.Helper()
	sb := cp.Sandbox{ID: id, OwnerID: owner.ID, Blueprint: "linux-claude", State: cp.StateRunning, RepoURL: repo}
	if change != nil {
		change(&sb)
	}
	e.must(e.Store.CreateSandbox(ctx, sb, cp.Quota{}))
}

func (e *env) account(id, owner, team string, change func(*cp.Connection)) {
	e.Helper()
	c := cp.Connection{ID: id, OwnerID: owner, TeamID: team, Provider: cp.ProviderGitLab, Name: id, BaseURL: "https://gitlab.com", Username: "usuario-" + id, Repositories: cp.AllRepos, Auth: cp.AuthToken}
	if change != nil {
		change(&c)
	}
	e.must(e.Store.CreateConnection(ctx, c, 0))
}

func (e *env) trigger(id string, owner cp.User, team string, change func(*cp.Trigger)) {
	e.Helper()
	t := cp.Trigger{ID: id, Provider: cp.ProviderGitLab, OwnerID: owner.ID, TeamID: team, RepoURL: "https://gitlab.com/acme/" + id, Label: "agent", Listen: cp.ListenTask, Blueprint: "linux-claude"}
	if change != nil {
		change(&t)
	}
	e.must(e.Store.CreateTrigger(ctx, t))
}

func (e *env) get(sandbox string) platformsetup.Setup {
	e.Helper()
	out, err := e.setup.Get(ctx, sandbox)
	e.must(err)
	return out
}

func text(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func feature(s platformsetup.Setup, name string) platformsetup.Feature {
	i := slices.IndexFunc(s.Features, func(f platformsetup.Feature) bool { return f.Name == name })
	if i < 0 {
		return platformsetup.Feature{Name: "não veio: " + name}
	}
	return s.Features[i]
}

func TestCadaUmVeSoOQueEDele(t *testing.T) {
	e := start(t)
	caio := e.Person(t, "caio", cp.RoleDev)
	e.Team(t, "vitrine", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMaintainer})
	e.Team(t, "dados", map[*cp.User]cp.TeamRole{&caio: cp.TeamMember})
	e.must(e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true}}))
	e.account("da-ana", e.Ana.ID, "", nil)
	e.account("da-bia", e.Bia.ID, "", func(c *cp.Connection) { c.BaseURL = "https://git-da-bia.example.com" })
	e.account("do-vitrine", "", "vitrine", func(c *cp.Connection) { c.BaseURL = "https://git-do-vitrine.example.com" })
	e.account("do-dados", "", "dados", func(c *cp.Connection) { c.BaseURL = "https://git-do-dados.example.com" })
	e.trigger("pessoal-ana", e.Ana, "", nil)
	e.trigger("pessoal-bia", e.Bia, "", nil)
	e.trigger("vitrine-bia", e.Bia, "vitrine", nil)
	e.trigger("dados-caio", caio, "dados", nil)
	at := time.Now().Add(time.Hour)
	for _, s := range []struct {
		id, team string
		owner    cp.User
	}{{"noite-ana", "", e.Ana}, {"noite-bia", "", e.Bia}, {"noite-vitrine", "vitrine", e.Bia}, {"noite-dados", "dados", caio}} {
		e.trigger(s.id, s.owner, s.team, func(t *cp.Trigger) {
			t.Provider, t.Name, t.Cron, t.TimeZone, t.NextRunAt = cp.ProviderSchedule, s.id, "0 2 * * *", "UTC", &at
		})
	}

	for name, c := range map[string]struct {
		user        cp.User
		sees, hides []string
	}{
		"membro": {e.Ana, []string{"pessoal-ana", "vitrine-bia", "noite-ana", "noite-vitrine", "git-do-vitrine"},
			[]string{"pessoal-bia", "noite-bia", "dados", "git-da-bia"}},
		"de outro time": {caio, []string{"dados-caio", "noite-dados", "git-do-dados"}, []string{"-ana", "-bia", "vitrine"}},
		// Na interface ele vê tudo; o agente dele não precisa do que é dos outros.
		"administrador": {e.Admin, nil, []string{"pessoal-", "vitrine", "dados", "noite", "git-"}},
	} {
		id := "sbx-" + c.user.Name
		e.sandbox(id, c.user, nil)
		got := e.get(id)
		all := text(got)
		for _, want := range c.sees {
			if !strings.Contains(all, want) {
				t.Errorf("%s deveria ver %s: %s", name, want, all)
			}
		}
		for _, hidden := range c.hides {
			if strings.Contains(all, hidden) {
				t.Errorf("%s não deveria ver %s: %s", name, hidden, all)
			}
		}
		if admin := c.user.Role == cp.RoleAdmin; feature(got, "Webhooks de saída").Change.Person != admin || got.Role != string(c.user.Role) {
			t.Errorf("%s: quem liga os webhooks: %+v", name, feature(got, "Webhooks de saída"))
		}
	}
	ana := e.get("sbx-Ana")
	if len(ana.Triggers) != 2 || !ana.Triggers[0].Mine || ana.Triggers[1].Mine || ana.Triggers[1].Team != "vitrine" || ana.Teams[0].Role != "member" {
		t.Errorf("de quem é cada um: %+v", ana.Triggers)
	}

	// O time que não deixa some também da sandbox pessoal de quem é dele.
	off := cp.Unrestricted
	off.Sandbox.PlatformSetup = new(false)
	team, err := e.Store.GetTeam(ctx, "vitrine")
	e.must(err)
	team.Policy = off
	e.must(e.Store.UpdateTeam(ctx, team))
	ana = e.get("sbx-Ana")
	if all := text(ana); strings.Contains(all, "vitrine-bia") || strings.Contains(all, "noite-vitrine") || strings.Contains(all, "git-do-vitrine") || !ana.Teams[0].Hidden {
		t.Errorf("o time fechou: %s", all)
	}
}

// Enche o cadastro de valores marcados em tudo que não pode sair.
func TestNadaSecretoSai(t *testing.T) {
	const mark = "MARCA"
	e := start(t)
	bia, err := e.Store.UpsertUser(ctx, cp.User{Subject: "marca", Email: mark + "-email@example.com", Name: mark + "-nome", Role: cp.RoleDev})
	e.must(err)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &bia: cp.TeamMaintainer})
	e.must(e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true}}))
	withMarks := func(c *cp.Connection) {
		c.BaseURL = "https://usuario:" + mark + "-senha@gitlab.com?private_token=" + mark + "#" + mark
		c.Name, c.Username, c.CreatedBy, c.AppID = mark+"-conta", mark+"-usuario", bia.ID, mark
		c.Scopes, c.RepoIDs = []string{mark}, map[string]int64{mark: 1}
		c.Repositories = cp.RepoRule{Only: []string{"gitlab.com/acme", "gitlab.com/" + mark}}
	}
	e.account("da-ana", e.Ana.ID, "", withMarks)
	e.account("do-web", "", "web", func(c *cp.Connection) { withMarks(c); c.Reconnect = mark })
	at := time.Now()
	fill := func(tr *cp.Trigger) {
		tr.RepoURL = "https://oauth2:" + mark + "@gitlab.com/acme/api.git?token=" + mark
		tr.Instructions, tr.Mention, tr.AllowedUsers = mark, "/"+mark, []string{mark}
		tr.LastEvent, tr.LastEventAt, tr.FlowError, tr.SecretHash = "ignorado: "+mark+" não pode acionar", &at, mark, mark
		tr.OwnVariables = cp.VariableChoice{Mode: cp.VariablesNamed, Names: []string{mark}}
		tr.Playbook = &cp.TriggerPlaybook{ID: mark, Values: map[string]string{mark: mark}, Content: cp.Playbook{Name: mark, Text: mark}}
	}
	e.trigger("trg-ana", e.Ana, "", fill)
	e.trigger("trg-bia", bia, "web", fill)
	e.trigger("noite", bia, "web", func(tr *cp.Trigger) {
		fill(tr)
		tr.Provider, tr.Name, tr.Cron, tr.TimeZone, tr.FlowError = cp.ProviderSchedule, "Toda noite", "0 2 * * *", "UTC", ""
	})
	_, err = e.Store.SetWebhookPolicy(ctx, cp.WebhookPolicy{Enabled: true, Hosts: []string{mark + ".interno.example.com"}}, "", cp.AuditEntry{})
	e.must(err)
	e.must(e.Store.CreateWebhook(ctx, cp.Webhook{ID: "whk-1", Name: mark, Scope: cp.WebhookPersonal, OwnerID: e.Ana.ID, URL: "https://" + mark + ".example.com/" + mark, Host: mark, State: cp.WebhookActive}, 10))
	e.must(e.Store.PutChatChannel(ctx, cp.ChatChannel{Service: "slack", Enabled: true, Account: mark, Name: mark}))
	e.must(e.Store.PutChatCode(ctx, e.Ana.ID, "slack", "hash", at.Add(time.Hour)))
	_, err = e.Store.TakeChatCode(ctx, "hash", cp.ChatLink{Service: "slack", Account: mark, Name: mark, Channel: mark, CreatedAt: at})
	e.must(err)
	e.sandbox("sbx-1", e.Ana, func(sb *cp.Sandbox) {
		sb.TeamID, sb.Title, sb.RepoURL = "web", mark, repo
	})

	got := e.get("sbx-1")
	if all := text(got); strings.Contains(strings.ToUpper(all), mark) {
		t.Errorf("um valor marcado saiu: %s", all)
	}
	if strings.Contains(e.log.String(), mark) {
		t.Errorf("um valor marcado foi para o log: %s", e.log)
	}
	// O teste só vale se tudo estava lá.
	if len(got.Accounts) != 2 || len(got.Triggers) != 2 || len(got.Schedules) != 1 || len(got.Notes) != 0 || !feature(got, "Conversa pelo chat").On || got.Accounts[1].Problem == "" ||
		got.Triggers[0].Repository != "https://gitlab.com/acme/api.git" || !strings.Contains(got.Triggers[0].Stopped, "quadro") || got.Repository == nil {
		t.Errorf("faltou algo: %+v", got)
	}
}

func TestSoNaSandboxQueAPessoaAbriu(t *testing.T) {
	e := start(t)
	mark := func(session string, mode authorship.Mode) func(id string) {
		return func(id string) {
			e.must(e.Store.PutSessionMark(ctx, cp.SessionMark{SandboxID: id, Session: session, Mark: authorship.Mark{Mode: mode}}))
		}
	}
	for name, c := range map[string]struct {
		change  func(*cp.Sandbox)
		after   func(id string)
		offered bool
	}{
		"da pessoa":                {nil, nil, true},
		"com sessão dela":          {nil, mark("main", authorship.Assisted), true},
		"de uma tarefa":            {func(sb *cp.Sandbox) { sb.OriginTask = "tsk-1" }, nil, false},
		"tarefa que ela continuou": {func(sb *cp.Sandbox) { sb.OriginTask = "tsk-1" }, mark("main", authorship.Assisted), false},
		"da reserva":               {func(sb *cp.Sandbox) { sb.Pool = "trg-1" }, nil, false},
		"de gatilho já apagado":    {func(sb *cp.Sandbox) { sb.OwnVariables = &cp.VariableChoice{Mode: cp.VariablesNone} }, nil, false},
		"com uma sessão autônoma":  {nil, mark("tarefa", authorship.Autonomous), false},
		"do revisor":               {func(sb *cp.Sandbox) { sb.Pool = "review:rev-1" }, nil, false},
		"suspensa":                 {func(sb *cp.Sandbox) { sb.State = cp.StateSuspended }, nil, false},
		"que outra pessoa conduziu": {nil, func(id string) {
			at := time.Now()
			_, err := e.Store.PutSessionDrive(ctx, cp.SessionDrive{ID: "drv-1", SandboxID: id, Session: "main", ShareID: "shr", UserID: e.Bia.ID, CreatedAt: at, ExpiresAt: at.Add(time.Hour)})
			e.must(err)
		}, false},
	} {
		id := fmt.Sprintf("sbx-%x", name)
		e.sandbox(id, e.Ana, c.change)
		if c.after != nil {
			c.after(id)
		}
		_, err := e.setup.Get(ctx, id)
		if got := e.setup.Offered(ctx, id); got != c.offered || (err == nil) != c.offered {
			t.Errorf("%s: oferecida %v, e a chamada direta deu %v", name, got, err)
		}
	}
	if e.setup.Offered(ctx, "sbx-nao") {
		t.Error("uma sandbox que não existe não vê nada")
	}
}

func TestARegraDesligaParaTodos(t *testing.T) {
	e := start(t)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	e.sandbox("sbx-1", e.Ana, nil)
	e.sandbox("sbx-web", e.Ana, func(sb *cp.Sandbox) { sb.TeamID = "web" })
	if !e.setup.Offered(ctx, "sbx-1") || !e.setup.Offered(ctx, "sbx-web") {
		t.Fatal("vem ligada")
	}
	team, err := e.Store.GetTeam(ctx, "web")
	e.must(err)
	team.Policy.Sandbox.PlatformSetup = new(false)
	e.must(e.Store.UpdateTeam(ctx, team))
	if !e.setup.Offered(ctx, "sbx-1") || e.setup.Offered(ctx, "sbx-web") {
		t.Error("o time desliga nas sandboxes dele")
	}
	team.Policy.Sandbox.PlatformSetup, team.Revision = new(true), ""
	e.must(e.Store.UpdateTeam(ctx, team))
	e.must(e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{PlatformSetup: new(false)}}}))
	for _, id := range []string{"sbx-1", "sbx-web"} {
		if _, err := e.setup.Get(ctx, id); !errors.Is(err, platformsetup.ErrNotOffered) {
			t.Errorf("%s com a regra desligada: %v", id, err)
		}
	}
}

func TestOQueFaltaNoRepositorio(t *testing.T) {
	e := start(t)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMaintainer})
	e.sandbox("sbx-1", e.Ana, nil)
	check := func(what, problem, who string, person bool, screen screens.Section) {
		t.Helper()
		got := e.get("sbx-1")
		if len(got.Missing) != 1 || got.Repository.Ready || !strings.Contains(got.Repository.Problem, problem) || got.Missing[0].Change != (platformsetup.Step{Who: who, Person: person, Screen: e.deps.Links.To(screen)}) {
			t.Errorf("%s: %+v, falta %+v", what, got.Repository, got.Missing)
		}
	}
	check("sem conta", "Falta conectar", "a pessoa", true, screens.Connections)
	e.account("vencida", e.Ana.ID, "", func(c *cp.Connection) { c.Auth, c.Reconnect = cp.AuthOAuth, cp.ReconnectRefused })
	check("conta vencida", "conectada de novo", "a pessoa", true, screens.Connections)
	e.must(e.Store.DeleteConnection(ctx, "vencida"))
	e.account("fechada", e.Ana.ID, "", func(c *cp.Connection) { c.Repositories = cp.RepoRule{Only: []string{"gitlab.com/outro"}} })
	check("conta sem o repositório", "não está liberada", "a pessoa", true, screens.Connections)
	e.must(e.Store.DeleteConnection(ctx, "fechada"))
	e.account("um", e.Ana.ID, "", nil)
	e.account("dois", e.Ana.ID, "", nil)
	for _, id := range []string{"um", "dois"} {
		c, err := e.Store.GetConnection(ctx, id)
		e.must(err)
		next := c
		next.Default = false
		e.must(e.Store.UpdateConnection(ctx, c, next))
	}
	check("duas contas", "mais de uma", "a pessoa", true, screens.Connections)
	e.must(e.Store.DeleteConnection(ctx, "dois"))
	if got := e.get("sbx-1"); !got.Repository.Ready || len(got.Missing) != 0 {
		t.Errorf("com uma conta, nada falta: %+v %+v", got.Repository, got.Missing)
	}
	e.must(e.Store.SetOrganizationRepos(ctx, cp.AllRepos, cp.RepoRule{Only: []string{"gitlab.com/outro"}}))
	check("a organização não libera", "organização não deixa", "quem administra a plataforma", false, screens.Teams)

	e.sandbox("sbx-vazia", e.Bia, func(sb *cp.Sandbox) { sb.RepoURL = "" })
	if got := e.get("sbx-vazia"); got.Repository != nil || len(got.Missing) != 1 || !strings.Contains(got.Missing[0].What, "Conectar uma conta") {
		t.Errorf("sem repositório nem conta: %+v", got)
	}
}

func TestContaDoTimeParada(t *testing.T) {
	e := start(t)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMaintainer})
	e.must(e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true}}))
	e.account("robo", "", "web", func(c *cp.Connection) {
		c.Auth, c.Reconnect, c.Repositories = cp.AuthInstallation, cp.ReconnectSuspended, cp.RepoRule{Only: []string{"gitlab.com/acme"}}
	})
	// A de todos os repositórios não vale sem a organização deixar.
	e.account("aberta", "", "web", func(c *cp.Connection) { c.BaseURL = "https://git.example.com" })
	for id, u := range map[string]cp.User{"sbx-ana": e.Ana, "sbx-bia": e.Bia} {
		e.sandbox(id, u, func(sb *cp.Sandbox) { sb.TeamID = "web" })
		got := e.get(id)
		if len(got.Missing) != 1 || got.Missing[0].Change.Who != "um maintainer do time" || got.Missing[0].Change.Person != (u.ID == e.Bia.ID) || len(got.Accounts) != 2 ||
			got.Accounts[0].Team != "web" || got.Accounts[0].Working || got.Accounts[1].Working {
			t.Errorf("%s: %+v %+v", id, got.Missing, got.Accounts)
		}
	}
}

func TestRecursosERegras(t *testing.T) {
	e := start(t)
	e.must(e.Store.CreateCodeApp(ctx, cp.CodeApp{ID: "app-1", Provider: cp.ProviderGitLab, BaseURL: "https://gitlab.com", ClientID: "id"}))
	e.must(e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{Preview: new(false)}, PersonalTokensOff: true}}))
	e.must(e.Store.PutChatChannel(ctx, cp.ChatChannel{Service: "slack", Enabled: true, Account: "A1", Name: "Agentes"}))
	e.sandbox("sbx-1", e.Ana, nil)
	got := e.get("sbx-1")
	for name, want := range map[string]struct {
		offered, on, person bool
		who                 string
	}{
		"Preview das portas da sandbox":            {true, false, false, "quem administra a plataforma"},
		"Docker nas sandboxes":                     {false, false, false, "quem opera a instalação"},
		"Revisor de código":                        {true, true, false, "quem administra a plataforma"},
		"Conectar conta de código sem colar token": {true, true, false, "quem administra a plataforma"},
		"Webhooks de saída":                        {true, false, false, "quem administra a plataforma"},
		"Conversa pelo chat":                       {true, true, true, "a pessoa"},
	} {
		if f := feature(got, name); f.Offered != want.offered || f.On != want.on || f.Change.Person != want.person || f.Change.Who != want.who {
			t.Errorf("%s: %+v", name, f)
		}
	}
	rules := map[string]string{}
	for _, r := range got.Rules {
		rules[r.Name] = r.Value
	}
	if rules["Conectar conta de código com token pessoal"] != "não" || rules["Sandboxes por pessoa, contando as suspensas"] != "até 2" || rules["Sandboxes ligadas ao mesmo tempo, por pessoa"] == "" {
		t.Errorf("regras: %v", rules)
	}
	if !slices.ContainsFunc(got.Agents, func(a platformsetup.Agent) bool { return a.Default }) || got.Version != "1.2.3" {
		t.Errorf("agentes: %+v", got.Agents)
	}
}

func TestListaLongaECortada(t *testing.T) {
	e := start(t)
	for i := range 25 {
		e.trigger(fmt.Sprintf("trg-%02d", i), e.Ana, "", func(tr *cp.Trigger) {
			tr.Provider, tr.Name = "custom", "alerta"
			if i == 24 {
				tr.RepoURL, tr.Listen, tr.Provider = strings.TrimSuffix(repo, ".git"), cp.ListenMention, cp.ProviderGitLab
			}
			if i == 23 {
				tr.Listen, tr.Provider = cp.ListenAll, cp.ProviderGitHub
			}
		})
	}
	e.sandbox("sbx-1", e.Ana, nil)
	got := e.get("sbx-1")
	if len(got.Triggers) != 20 || !strings.Contains(strings.Join(got.Notes, " "), "20 de 25 gatilhos") {
		t.Fatalf("%d gatilhos, avisos %v", len(got.Triggers), got.Notes)
	}
	if got.Triggers[0].Repository != "https://gitlab.com/acme/api" || !strings.Contains(got.Triggers[0].Event, "marca") {
		t.Errorf("o do repositório da sandbox vem primeiro: %+v", got.Triggers[0])
	}
	if size := len(text(got)); size > 40_000 {
		t.Errorf("resposta com %d bytes", size)
	}
}

func TestParteQueFalhaNaoDerrubaOResto(t *testing.T) {
	e := start(t)
	e.must(e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true}}))
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	e.account("robo", "", "web", func(c *cp.Connection) { c.Repositories = cp.RepoRule{Only: []string{"gitlab.com/outro"}} })
	e.trigger("trg", e.Ana, "", nil)
	e.sandbox("sbx-1", e.Ana, func(sb *cp.Sandbox) { sb.TeamID = "web" })
	for _, op := range []string{"ListConnections", "TeamConnections", "ListTriggers", "WebhookPolicy", "ChatChannels", "CodeApps", "OrganizationRepos", "CustomAgents"} {
		e.db.Fail(op)
		got := e.get("sbx-1")
		e.db.Fail()
		if len(got.Notes) == 0 || len(got.Rules) == 0 {
			t.Errorf("%s: %v", op, got.Notes)
		}
	}
	// Sem as regras, nada sai.
	for _, op := range []string{"Organization", "SandboxDrivers", "SessionMarks", "GetSandbox"} {
		e.db.Fail(op)
		if _, err := e.setup.Get(ctx, "sbx-1"); err == nil || e.setup.Offered(ctx, "sbx-1") {
			t.Errorf("sem %s, a consulta respondeu", op)
		}
		e.db.Fail()
	}
}

func TestTokenProibidoPedeAAplicacaoAntes(t *testing.T) {
	e := start(t)
	e.must(e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{PersonalTokensOff: true}}))
	e.sandbox("sbx-com", e.Ana, nil)
	e.sandbox("sbx-sem", e.Ana, func(sb *cp.Sandbox) { sb.RepoURL = "" })
	steps := func(id string) (who []string) {
		for _, m := range e.get(id).Missing {
			who = append(who, m.Change.Who)
			if m.Change.Who == "quem administra a plataforma" && (m.Change.Person || m.Change.Screen != e.deps.Links.To(screens.Access)) {
				t.Errorf("%s: %+v", id, m)
			}
		}
		return who
	}
	both, person := []string{"quem administra a plataforma", "a pessoa"}, []string{"a pessoa"}
	check := func(what string, with, without []string) {
		t.Helper()
		if a, b := steps("sbx-com"), steps("sbx-sem"); !slices.Equal(a, with) || !slices.Equal(b, without) {
			t.Errorf("%s: com repositório %v, sem repositório %v", what, a, b)
		}
	}
	check("nenhuma aplicação", both, both)
	e.must(e.Store.CreateCodeApp(ctx, cp.CodeApp{ID: "outra", Provider: cp.ProviderGitHub, BaseURL: "https://github.com", ClientID: "id"}))
	check("aplicação de outro servidor", both, person)
	e.must(e.Store.CreateCodeApp(ctx, cp.CodeApp{ID: "certa", Provider: cp.ProviderGitLab, BaseURL: "https://gitlab.com", ClientID: "id"}))
	check("aplicação do servidor", person, person)
	e.db.Fail("CodeApps")
	if got := e.get("sbx-com"); len(got.Missing) != 0 || len(got.Notes) == 0 {
		t.Errorf("sem saber das aplicações, a consulta não adivinha: %+v %v", got.Missing, got.Notes)
	}
}

func TestCanalDesligadoNaoConta(t *testing.T) {
	e := start(t)
	channel := cp.ChatChannel{Service: "slack", Account: "A1", Name: "Agentes", Enabled: true}
	e.must(e.Store.PutChatChannel(ctx, channel))
	e.must(e.Store.PutChatCode(ctx, e.Ana.ID, "slack", "codigo", time.Now().Add(time.Minute)))
	_, err := e.Store.TakeChatCode(ctx, "codigo", cp.ChatLink{Service: "slack", Account: "A1/U1", Channel: "D1", CreatedAt: time.Now()})
	e.must(err)
	e.sandbox("sbx-1", e.Ana, nil)
	const name = "Conversa pelo chat"
	// Ligado, o que falta é a regra do conteúdo.
	if f := feature(e.get("sbx-1"), name); !f.On || !strings.Contains(f.Detail, "só deixam o aviso") || f.Change.Screen != e.deps.Links.To(screens.Teams) {
		t.Errorf("canal ligado: %+v", f)
	}
	channel.Enabled = false
	e.must(e.Store.PutChatChannel(ctx, channel))
	if f := feature(e.get("sbx-1"), name); f.On || f.Detail != "nenhum canal ligado" || f.Change.Who != "quem administra a plataforma" || f.Change.Screen != e.deps.Links.To(screens.Chat) {
		t.Errorf("canal desligado com a conta ligada: %+v", f)
	}
}

// O time pode ser apagado entre a leitura da sandbox e a da regra.
func TestTimeQueNaoExisteMaisUsaARegraDaOrganizacao(t *testing.T) {
	e := start(t)
	rules, err := e.Svc.RulesFor(ctx, "sumiu")
	if err != nil || !rules.Sandbox.PlatformSetup.Value {
		t.Errorf("a organização deixa, e o time não existe para recusar: %v", err)
	}
	e.db.Fail("GetTeam")
	if _, err := e.Svc.RulesFor(ctx, "sumiu"); err == nil {
		t.Error("sem conseguir ler o time, não há regra")
	}
}

// A conferência roda em toda chamada do agente: com a regra desligada, nem as sessões são lidas.
func TestCustoDaConsulta(t *testing.T) {
	e := start(t)
	for i := range 10 {
		e.Team(t, fmt.Sprintf("time-%d", i), map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	}
	e.sandbox("sbx-1", e.Ana, nil)
	calls := map[string]int{}
	total := func() (n int) {
		for _, c := range calls {
			n += c
		}
		return n
	}
	e.db.Before = func(method string) { calls[method]++ }
	if !e.setup.Offered(ctx, "sbx-1") || total() > 6 || calls["ListTeams"]+calls["Limits"] > 0 {
		t.Errorf("a conferência fez %d consultas: %v", total(), calls)
	}
	clear(calls)
	e.get("sbx-1")
	if calls["ListTeams"] != 1 || calls["Limits"] != 1 {
		t.Errorf("as políticas são lidas uma vez só: %v", calls)
	}
	t.Logf("a consulta inteira fez %d: %v", total(), calls)
	e.must(e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{PlatformSetup: new(false)}}}))
	clear(calls)
	if e.setup.Offered(ctx, "sbx-1") || calls["SessionMarks"]+calls["SandboxDrivers"]+calls["SessionDrives"] > 0 {
		t.Errorf("com a regra desligada: %v", calls)
	}
}
