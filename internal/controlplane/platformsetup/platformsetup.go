// Package platformsetup resume para o agente o que a pessoa dona da sandbox já configurou na
// plataforma, o que falta e quem pode mudar. Só lê, pelos mesmos serviços e pela mesma autorização
// da interface, e só numa sandbox que a pessoa abriu e só ela conduziu (ADR 0074).
package platformsetup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/chat"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/screens"
)

// maxItems é quantos itens de cada lista vão numa resposta.
const maxItems = 20

// Quem pode mudar cada coisa.
const (
	thePerson     = "a pessoa"
	theMaintainer = "um maintainer do time"
	theAdmin      = "quem administra a plataforma"
	theOperator   = "quem opera a instalação"
)

// ErrNotOffered é a recusa numa sandbox que não pode ver a configuração.
var ErrNotOffered = fmt.Errorf("%w: a configuração da plataforma não pode ser vista desta sandbox; os guias podem", cp.ErrConflict)

// Platform é o que a consulta usa do domínio.
type Platform interface {
	AgentSandbox(ctx context.Context, id string) (cp.Sandbox, cp.User, error)
	Unattended(ctx context.Context, sb cp.Sandbox, session string) bool
	Lent(ctx context.Context, sb cp.Sandbox) bool
	RulesFor(ctx context.Context, teamID string) (cp.Rules, error)
	Policies(ctx context.Context) (cp.Policies, error)
	Agents(ctx context.Context) ([]cp.Agent, error)
	BlockedAgents(ctx context.Context, agents []cp.Agent) (map[string]string, error)
	WebEditorMissing() string
}

// Accounts são as contas de código.
type Accounts interface {
	List(ctx context.Context, user cp.User) ([]cp.Connection, error)
	Options(ctx context.Context) (connections.Options, error)
	Match(ctx context.Context, user cp.User, q connections.MatchQuery) (connections.Match, error)
}

// Automation são os gatilhos e as tarefas agendadas.
type Automation interface {
	ListTriggers(ctx context.Context, user cp.User) ([]cp.Trigger, error)
	ListSchedules(ctx context.Context, user cp.User) ([]cp.Trigger, error)
	States(ctx context.Context, list ...cp.Trigger) ([]cp.TriggerState, error)
}

// Chat é a conversa pelo chat.
type Chat interface {
	Accounts(ctx context.Context, user cp.User) (chat.AccountList, error)
}

// Webhooks são os de saída.
type Webhooks interface {
	Policy(ctx context.Context) (cp.WebhookPolicy, error)
}

// Offers é o que a instalação tem, sem depender de regra.
type Offers struct{ Preview, Browser, Docker bool }

// Deps são as dependências do serviço.
type Deps struct {
	Platform Platform
	Accounts Accounts
	// TeamAccounts são as contas de código de um time.
	TeamAccounts func(ctx context.Context, user cp.User, teamID string) ([]cp.Connection, error)
	Automation   Automation
	Chat         Chat
	Webhooks     Webhooks
	Offers       Offers
	Links        screens.Links
	Version      string
	Log          *slog.Logger
}

// Service responde à consulta.
type Service struct{ Deps }

// New monta o serviço.
func New(d Deps) *Service { return &Service{d} }

// Offered diz se o agente da sandbox pode ver a configuração. Na dúvida, não.
func (s *Service) Offered(ctx context.Context, sandboxID string) bool {
	_, err := s.open(ctx, sandboxID)
	return err == nil
}

// view é uma consulta: a sandbox, a dona dela e as regras que valem ali.
type view struct {
	*Service
	sb     cp.Sandbox
	user   cp.User
	policy cp.Policy
	// teams são os times da pessoa que deixam mostrar o que é deles, pelo id.
	teams map[string]team
	// options é o que as contas de código aceitam, lido uma vez, quando alguma parte precisa.
	options *connections.Options
	out     *Setup
}

type team struct {
	name string
	// accounts é o que vale para as contas de código dele.
	accounts cp.TeamAccountRules
}

// open confere quem pergunta, a cada chamada. O texto de terceiros que uma tarefa lê poderia convencer o agente a
// contar o que viu: a consulta só existe onde a pessoa abriu a sandbox, sem gatilho nem divisão, e
// onde ninguém além dela conduziu a sessão.
func (s *Service) open(ctx context.Context, sandboxID string) (*view, error) {
	sb, owner, err := s.Platform.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return nil, err
	}
	if sb.OwnVariables != nil {
		return nil, ErrNotOffered
	}
	// A regra vem antes das sessões: desligada, nada mais é lido.
	rules, err := s.Platform.RulesFor(ctx, sb.TeamID)
	if err != nil {
		return nil, err
	}
	if !rules.Sandbox.PlatformSetup.Value {
		return nil, ErrNotOffered
	}
	// Sem dizer a sessão, basta uma autônoma na sandbox para recusar: qual é a de agora, só ela diz.
	if s.Platform.Unattended(ctx, sb, "") || s.Platform.Lent(ctx, sb) {
		return nil, ErrNotOffered
	}
	return &view{Service: s, sb: sb, user: owner, teams: map[string]team{}, out: &Setup{
		Version: s.Version, Role: string(owner.Role), Accounts: []Account{}, Teams: []Team{}, Triggers: []Trigger{}, Schedules: []Schedule{},
		Agents: []Agent{}, Features: []Feature{}, Rules: []Rule{}, Missing: []Missing{},
	}}, nil
}

// Get é o que a pessoa dona da sandbox configurou. Uma parte que não responde fica de fora, com um
// aviso, e o resto vem.
func (s *Service) Get(ctx context.Context, sandboxID string) (Setup, error) {
	v, err := s.open(ctx, sandboxID)
	if err != nil {
		return Setup{}, err
	}
	policies, err := s.Platform.Policies(ctx)
	if err != nil {
		return Setup{}, err
	}
	v.policy = policies(v.sb.TeamID)
	v.addTeams(policies)
	v.addRules()
	for _, part := range []struct {
		name string
		add  func(context.Context) error
	}{
		{"as contas de código", v.addAccounts}, {"o repositório desta sandbox", v.addRepository}, {"os gatilhos e as tarefas agendadas", v.addAutomation},
		{"os agentes homologados", v.addAgents}, {"os recursos da plataforma", v.addFeatures},
	} {
		if err := part.add(ctx); err != nil {
			s.Log.WarnContext(ctx, "a consulta da configuração ficou sem uma parte", "sandbox", sandboxID, "parte", part.name, "erro", err)
			v.note("Não foi possível ler " + part.name + " agora.")
		}
	}
	return *v.out, nil
}

func (v *view) note(text string) { v.out.Notes = append(v.out.Notes, text) }

// step é quem faz a mudança; action e res dizem se a pessoa é uma delas.
func (v *view) step(who string, action cp.Action, res cp.Resource, screen screens.Section) Step {
	return Step{Who: who, Person: cp.Can(v.user, action, res), Screen: v.Links.To(screen)}
}

func (v *view) byPerson(screen screens.Section) Step {
	return Step{Who: thePerson, Person: true, Screen: v.Links.To(screen)}
}

func (v *view) byAdmin(action cp.Action, screen screens.Section) Step {
	return v.step(theAdmin, action, cp.OrgWide, screen)
}

// byOperator é o que depende da configuração da instalação, e de tela nenhuma.
func byOperator() Step { return Step{Who: theOperator} }

func (v *view) addTeams(policies cp.Policies) {
	for _, m := range v.user.Teams {
		policy := policies(m.TeamID)
		shown := policy.Sandbox.PlatformSetup.Value
		if shown {
			v.teams[m.TeamID] = team{m.Name, policy.TeamAccounts.Rules()}
		}
		v.out.Teams = append(v.out.Teams, Team{Name: m.Name, Role: string(m.Role), Hidden: !shown, Screen: v.Links.To(screens.Teams)})
	}
	v.out.Teams = limited(v, v.out.Teams, "times")
}

// limited corta a lista e diz que cortou.
func limited[T any](v *view, list []T, name string) []T {
	if len(list) <= maxItems {
		return list
	}
	v.note(fmt.Sprintf("Vieram %d de %d %s; os outros estão na interface.", maxItems, len(list), name))
	return list[:maxItems]
}

func (v *view) addAccounts(ctx context.Context) error {
	list, err := v.Accounts.List(ctx, v.user)
	if err != nil {
		return err
	}
	for _, m := range v.user.Teams {
		if _, shown := v.teams[m.TeamID]; !shown {
			continue
		}
		ofTeam, err := v.TeamAccounts(ctx, v.user, m.TeamID)
		if err != nil {
			return err
		}
		list = append(list, ofTeam...)
	}
	for _, c := range limited(v, list, "contas de código") {
		v.out.Accounts = append(v.out.Accounts, v.account(c))
	}
	return nil
}

func (v *view) account(c cp.Connection) Account {
	owner, repos := v.teams[c.TeamID], c.Repositories
	a := Account{Server: cleanURL(c.BaseURL), Kind: c.Provider, Auth: c.Auth, Team: owner.name, Screen: v.Links.To(screens.Connections)}
	if c.TeamID != "" {
		a.Screen, repos = v.Links.To(screens.Teams), owner.accounts.List(repos)
	}
	switch {
	case c.Reconnect != "":
		a.Problem = cp.ReconnectNeeded(c).Error()
	case c.TeamID != "" && !owner.accounts.Enabled:
		a.Problem = "as contas de código do time estão desligadas"
	case !repos.All && len(repos.Only) == 0:
		a.Problem = "nenhum repositório está liberado para ela"
	}
	a.Working, a.Repositories = a.Problem == "", "todos os que ela alcança"
	if !repos.All {
		a.Repositories = fmt.Sprintf("só os da lista dela, com %d itens", len(repos.Only))
	}
	return a
}

// cleanURL é o endereço sem usuário, senha, consulta nem fragmento, onde poderia haver um segredo.
func cleanURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

// addRepository diz se um gatilho novo no repositório da sandbox teria conta, e o que falta.
func (v *view) addRepository(ctx context.Context) error {
	if v.sb.RepoURL == "" {
		if len(v.out.Accounts) == 0 {
			return v.connect(ctx, "Conectar uma conta de código (GitLab ou GitHub).")
		}
		return nil
	}
	repo := &Repository{URL: cleanURL(v.sb.RepoURL)}
	match, err := v.Accounts.Match(ctx, v.user, connections.MatchQuery{RepoURL: v.sb.RepoURL, TeamID: v.sb.TeamID, Unattended: true})
	if err != nil {
		return err
	}
	v.out.Repository = repo
	switch {
	case match.Blocked != "":
		repo.Problem = match.Blocked
		v.missing("Liberar o repositório: "+match.Blocked+".", v.unblock(match.BlockedBy))
	case match.Reason == cp.AccountNone:
		repo.Problem = accountProblem(match.Reason)
		return v.connect(ctx, repo.Problem+".")
	case match.ConnectionID == "":
		repo.Problem = accountProblem(match.Reason)
		v.missing(repo.Problem+".", v.byPerson(screens.Connections))
	default:
		i := slices.IndexFunc(match.Candidates, func(c cp.Connection) bool { return c.ID == match.ConnectionID })
		if i >= 0 && match.Candidates[i].Reconnect != "" {
			c := match.Candidates[i]
			repo.Problem = cp.ReconnectNeeded(c).Error()
			what := "Conectar a conta de código de novo: " + repo.Problem + "."
			if c.TeamID == "" {
				return v.connect(ctx, what)
			}
			v.missing(what, v.byMaintainer(c.Resource()))
			break
		}
		repo.Ready = true
	}
	return nil
}

// connect põe em falta conectar uma conta da pessoa. Onde ela não pode colar um token, isso depende
// da aplicação do servidor, que quem administra cadastra antes.
func (v *view) connect(ctx context.Context, what string) error {
	options, err := v.connectOptions(ctx)
	if err != nil {
		return err
	}
	serves := func(a connections.AppOption) bool { return v.sb.RepoURL == "" || scm.SameHost(v.sb.RepoURL, a.BaseURL) }
	if options.TokensOff && !slices.ContainsFunc(options.Apps, serves) {
		v.missing("Cadastrar a aplicação do servidor de código: a organização não aceita token pessoal, e sem ela a pessoa não tem como conectar a conta.",
			v.byAdmin(cp.ManageAccess, screens.Access))
	}
	v.missing(what, v.byPerson(screens.Connections))
	return nil
}

func (v *view) connectOptions(ctx context.Context) (connections.Options, error) {
	if v.options == nil {
		options, err := v.Accounts.Options(ctx)
		if err != nil {
			return connections.Options{}, err
		}
		v.options = &options
	}
	return *v.options, nil
}

// unblock é quem libera o repositório, conforme a lista que o recusou.
func (v *view) unblock(level string) Step {
	switch level {
	case cp.RepoLevelConnection:
		return v.byPerson(screens.Connections)
	case cp.RepoLevelTeamConnection:
		return v.byMaintainer(cp.Resource{TeamID: v.sb.TeamID})
	}
	return v.byAdmin(cp.ManageOrganization, screens.Teams)
}

func (v *view) byMaintainer(team cp.Resource) Step {
	return v.step(theMaintainer, cp.ManageTeamAccounts, team, screens.Teams)
}

func (v *view) missing(what string, change Step) {
	v.out.Missing = append(v.out.Missing, Missing{What: what, Change: change})
}

// accountProblem diz por que nenhuma conta serve. A conta que as regras não deixam usar já foi
// recusada antes, com o motivo.
func accountProblem(reason string) string {
	if reason == cp.AccountAmbiguous {
		return "Há mais de uma conta de código que serve; é preciso escolher uma ao criar o gatilho ou marcar a padrão"
	}
	return "Falta conectar uma conta de código do servidor deste repositório"
}

// shown diz se o item é da pessoa ou de um time dela que deixa mostrá-lo. Quem administra vê tudo
// na interface, mas o agente não precisa do que é dos outros.
func (v *view) shown(t cp.Trigger) bool {
	if t.TeamID == "" {
		return t.OwnerID == v.user.ID
	}
	_, ok := v.teams[t.TeamID]
	return ok
}

func (v *view) addAutomation(ctx context.Context) error {
	triggers, err := v.Automation.ListTriggers(ctx, v.user)
	if err != nil {
		return err
	}
	schedules, err := v.Automation.ListSchedules(ctx, v.user)
	if err != nil {
		return err
	}
	triggers, schedules = v.relevant(triggers, "gatilhos"), v.relevant(schedules, "tarefas agendadas")
	states, err := v.Automation.States(ctx, slices.Concat(triggers, schedules)...)
	if err != nil {
		return err
	}
	screen := v.Links.To(screens.Automation)
	for i, t := range triggers {
		out := Trigger{
			Name: t.Name, Source: t.Provider, Repository: cleanURL(t.RepoURL), Event: eventOf(t), Mine: t.OwnerID == v.user.ID, Team: v.teams[t.TeamID].name,
			Board: t.Flow != nil, Review: t.Review != nil, FixCI: t.Fix != nil, Received: t.LastEventAt != nil, Stopped: states[i].Blocked, Screen: screen,
		}
		if out.Stopped == "" && t.FlowError != "" {
			out.Stopped = "o quadro não anda; o motivo está no gatilho, na interface"
		}
		v.out.Triggers = append(v.out.Triggers, out)
	}
	for i, t := range schedules {
		out := Schedule{
			Name: t.Name, Repository: cleanURL(t.RepoURL), Cron: t.Cron, TimeZone: t.TimeZone, Next: t.NextRunAt, Mine: t.OwnerID == v.user.ID,
			Team: v.teams[t.TeamID].name, Stopped: states[len(triggers)+i].Blocked, Screen: screen,
		}
		if out.Stopped == "" && t.NextRunAt == nil {
			out.Stopped = "está pausada"
		}
		v.out.Schedules = append(v.out.Schedules, out)
	}
	return nil
}

// relevant deixa o que se pode mostrar: primeiro o do repositório da sandbox, depois o da pessoa.
func (v *view) relevant(list []cp.Trigger, name string) []cp.Trigger {
	list = slices.DeleteFunc(slices.Clone(list), func(t cp.Trigger) bool { return !v.shown(t) })
	here := cp.RepoKey(v.sb.RepoURL)
	rank := func(t cp.Trigger) int {
		switch {
		case here != "" && cp.RepoKey(t.RepoURL) == here:
			return 0
		case t.OwnerID == v.user.ID:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(list, func(a, b cp.Trigger) int { return cmp.Compare(rank(a), rank(b)) })
	return limited(v, list, name)
}

func eventOf(t cp.Trigger) string {
	switch {
	case t.IsTool():
		return "um evento da ferramenta"
	case t.Listen == cp.ListenAll:
		return "toda issue e todo comentário"
	case t.Listen == cp.ListenMention:
		return "a label " + t.Label + " na issue e os comentários que começam com a marca do gatilho"
	}
	return "a label " + t.Label + " na issue e os comentários da tarefa"
}

func (v *view) addAgents(ctx context.Context) error {
	list, err := v.Platform.Agents(ctx)
	if err != nil {
		return err
	}
	list = slices.DeleteFunc(slices.Clone(list), func(a cp.Agent) bool { return !a.Enabled || a.LoginOf != "" })
	blocked, err := v.Platform.BlockedAgents(ctx, list)
	if err != nil {
		return err
	}
	for _, a := range limited(v, list, "agentes") {
		v.out.Agents = append(v.out.Agents, Agent{Name: a.Name, Default: a.Default, Blocked: blocked[a.ID] != ""})
	}
	return nil
}

// addFeatures diz o que está ligado. Os que não dependem de outro serviço vêm primeiro, e
// aparecem mesmo que ele não responda.
func (v *view) addFeatures(ctx context.Context) error {
	add := func(name string, offered bool, rule cp.Toggle, detail string) {
		change := v.byAdmin(cp.ManageOrganization, screens.Security)
		if !offered {
			change = byOperator()
		}
		v.out.Features = append(v.out.Features, Feature{Name: name, Offered: offered, On: offered && rule.Value, Detail: detail, Change: change})
	}
	p := v.policy
	add("Preview das portas da sandbox", v.Offers.Preview, p.Sandbox.Preview, "")
	add("Navegador do agente", v.Offers.Browser, p.Sandbox.Browser, "cada blueprint o liga")
	add("Docker nas sandboxes", v.Offers.Docker, p.Sandbox.Docker, "cada blueprint o liga")
	add("Editor no navegador", v.Platform.WebEditorMissing() == "", p.Sandbox.WebEditor, "")
	add("Revisor de código", true, p.Review.Enabled, "cada gatilho o liga; precisa de outra vaga livre no limite de sandboxes ligadas")
	add("Correção do CI", true, p.Fix.Enabled, "cada gatilho a liga")
	add("Tarefas divididas", true, p.Split.Enabled, "")
	accounts := Feature{Name: "Contas de código do time", Offered: true, On: p.TeamAccounts.Enabled.Value, Change: v.byAdmin(cp.ManageOrganization, screens.Teams)}
	v.out.Features = append(v.out.Features, accounts)
	return errors.Join(v.addApps(ctx), v.addWebhooks(ctx), v.addChat(ctx))
}

func (v *view) addApps(ctx context.Context) error {
	options, err := v.connectOptions(ctx)
	if err != nil {
		return err
	}
	servers := []string{}
	for _, a := range options.Apps {
		servers = append(servers, cleanURL(a.BaseURL))
	}
	f := Feature{Name: "Conectar conta de código sem colar token", Offered: true, On: len(servers) > 0, Change: v.byAdmin(cp.ManageAccess, screens.Access)}
	if f.On {
		slices.Sort(servers)
		f.Detail = "em " + strings.Join(slices.Compact(servers), ", ")
	}
	v.out.Features = append(v.out.Features, f)
	return nil
}

func (v *view) addWebhooks(ctx context.Context) error {
	policy, err := v.Webhooks.Policy(ctx)
	if err != nil {
		return err
	}
	f := Feature{Name: "Webhooks de saída", Offered: true, On: policy.Enabled && v.policy.Webhooks.Value, Change: v.byAdmin(cp.ManageWebhooks, screens.Webhooks)}
	if policy.Enabled && len(policy.Hosts) > 0 {
		f.Detail = "só para os destinos que a organização aceita"
	}
	v.out.Features = append(v.out.Features, f)
	return nil
}

func (v *view) addChat(ctx context.Context) error {
	accounts, err := v.Chat.Accounts(ctx, v.user)
	if err != nil {
		return err
	}
	f := Feature{Name: "Conversa pelo chat", Offered: true, Detail: "nenhum canal ligado", Change: v.byAdmin(cp.ManageChat, screens.Chat)}
	details, unlinked := []string{}, false
	for _, a := range accounts.Items {
		switch {
		case a.Off: // só está na lista para a pessoa desfazer a conta
		case a.Linked:
			details = append(details, a.Name+": conta da pessoa ligada")
		default:
			details, unlinked = append(details, a.Name+": conta da pessoa não ligada (ela liga em Avisos)"), true
		}
	}
	if f.On = len(details) > 0; f.On {
		if !accounts.Content {
			details = append(details, "as regras só deixam o aviso, sem o texto nem a resposta pelo chat")
			f.Change = v.byAdmin(cp.ManageOrganization, screens.Teams)
		}
		if unlinked {
			f.Change = v.byPerson(screens.Notifications)
		}
		f.Detail = strings.Join(details, "; ")
	}
	v.out.Features = append(v.out.Features, f)
	return nil
}

// addRules são as que mais mudam a resposta a "dá para fazer?".
func (v *view) addRules() {
	security := v.byAdmin(cp.ManageOrganization, screens.Security)
	limits := v.byAdmin(cp.ManageLimits, screens.Limits)
	p := v.policy
	add := func(name, value string, change Step) {
		v.out.Rules = append(v.out.Rules, Rule{Name: name, Value: value, Change: change})
	}
	where := map[cp.Level]string{cp.LevelOff: "não", cp.LevelTasks: "só nas tarefas automáticas", cp.LevelAll: "em todas as sandboxes"}
	add("Recusar push direto no branch padrão", where[p.Git.ProtectDefault.Value], security)
	add("Recusar as opções de git push -o", where[p.Git.PushOptions.Value], security)
	add("Conectar conta de código com token pessoal", yesNo(p.PersonalTokens), v.byAdmin(cp.ManageOrganization, screens.Teams))
	add("Quem só move cartões no quadro pode comandar o agente", yesNo(p.BoardMovers), v.byAdmin(cp.ManageOrganization, screens.Teams))
	add("Variáveis da pessoa nas tarefas automáticas", yesNo(p.Sandbox.TaskVariables), security)
	add("Sandboxes ligadas ao mesmo tempo, por pessoa", upTo(p.RunningPerUser.Value), limits)
	add("Sandboxes por pessoa, contando as suspensas", upTo(p.SandboxesPerUser.Value), limits)
}

func yesNo(t cp.Toggle) string {
	if t.Value {
		return "sim"
	}
	return "não"
}

func upTo(n int64) string {
	if n == 0 {
		return "sem limite"
	}
	return fmt.Sprintf("até %d", n)
}
