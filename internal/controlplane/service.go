package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"remote-agents/internal/adapter"
	"remote-agents/internal/agenttoken"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// LiveSandbox é o estado ao vivo de uma sandbox conectada ao Relay.
type LiveSandbox struct {
	ID       string                 `json:"id"`
	Version  string                 `json:"version"`
	Sessions []protocol.SessionInfo `json:"sessions"`
	// Reported diz se a sandbox já contou as sessões dela desde que conectou.
	// Antes disso, a lista vazia não quer dizer que elas acabaram.
	Reported bool `json:"reported"`
	// Ports são as portas abertas na sandbox, que a pessoa pode abrir no preview.
	Ports []int `json:"ports,omitempty"`
	// Terminals é quantas telas o dono tem abertas em cada sessão, como o Relay as conta.
	Terminals map[string]int `json:"terminals,omitempty"`
	// Drives diz se a sandbox aceita alguém conduzindo. DriveEnds são os controles que o
	// Relay viu acabar, por sessão.
	Drives    bool                         `json:"drives,omitempty"`
	DriveEnds map[string]protocol.DriveEnd `json:"driveEnds,omitempty"`
	// RelayDrives diz que o Relay conhece esse recurso. Falso, ele é de uma versão
	// anterior, e a falta de Drives não quer dizer nada.
	RelayDrives bool `json:"relayDrives,omitempty"`
	// Attachments diz se a sandbox separa os anexos por sessão e os mostra.
	Attachments bool `json:"attachments,omitempty"`
	// Variables diz se a sandbox busca as variáveis dela, de time e de repositório.
	Variables bool `json:"variables,omitempty"`
	// Editors é quantas conexões de editor o dono tem abertas, como o Relay as conta.
	Editors int `json:"editors,omitempty"`
	// EditorSeenAt é quando a última delas fechou ou, se o Relay reiniciou depois, quando ele
	// viu a sandbox pela primeira vez.
	EditorSeenAt *time.Time `json:"editorSeenAt,omitempty"`
	// WebEditor é o uso do editor no navegador. Quem sabe é a plataforma, e não o Relay.
	WebEditor WebEditorActivity `json:"-"`
}

// LiveSource consulta o Relay.
type LiveSource interface {
	List(ctx context.Context) ([]LiveSandbox, error)
}

// SessionCommands cria sessões e digita nelas (implementado pelo cliente do Relay).
type SessionCommands interface {
	// CreateSession abre a sessão; trailers são as linhas dos commits dela.
	// Use Service.OpenSession, que também guarda a autoria.
	CreateSession(ctx context.Context, sandboxID, name string, launch AgentLaunch, trailers []string) (string, error)
	SendInput(ctx context.Context, sandboxID, session, text string) error
}

// UserSecrets fornece o que é injetado nas sandboxes de um usuário.
type UserSecrets interface {
	// Env devolve as variáveis de ambiente definidas pelo usuário.
	Env(ctx context.Context, userID string) (map[string]string, error)
	VariableValues
	ConnectionTokens
}

// Config reúne o que o orquestrador precisa para montar as sandboxes.
type Config struct {
	SCM scm.Registry // servidores de código em que as pessoas conectam contas
	// AgentKeys assinam os tokens dos agentd, os webhooks e os links de preview.
	AgentKeys agenttoken.Keys
	// AgentTokenTTL é o padrão de Limits.AgentTokenTTL.
	AgentTokenTTL time.Duration
	// BootTokenTTL é a validade do token que vai no ambiente do container, para
	// as imagens com um agentd que não sabe renovar; negativo não o emite.
	BootTokenTTL time.Duration
	// RepeatLimit é depois de quantas renovações seguidas com a mesma credencial
	// a plataforma avisa.
	RepeatLimit   int
	AgentRelayURL string // como o agentd alcança o Relay (ex.: wss://relay:8080)
	RelayCA       string // CA do Relay em PEM, entregue às sandboxes
	RelayHost     string // host do Relay, que não passa pelo proxy
	// Preview diz que a pessoa abre no navegador as portas da sandbox (ADR 0010).
	Preview      bool
	EgressProxy  string // proxy de saída das sandboxes
	Network      string
	SandboxImage string
	// AgentImages é a imagem de cada agente que vem com a plataforma (id →
	// imagem), montada como a dos cadastrados. Sem ela, o agente precisa
	// estar na imagem do blueprint.
	AgentImages map[string]string
	// BrowserImage é a imagem do navegador, montada nas sandboxes dos blueprints que o
	// ligam; vazia, esta instalação não o oferece.
	BrowserImage string
	// WebEditorImage é a imagem do editor no navegador; vazia, esta instalação não o oferece.
	WebEditorImage string
	OrgContext     string        // instruções da empresa entregues a todo agente
	MaxPerUser     int           // padrão de Limits.SandboxesPerUser
	IdleTimeout    time.Duration // padrão de Limits.IdleSuspend
	// AuditMinDays é o menor prazo que a organização pode dar à auditoria.
	AuditMinDays int
	// LostAfter é há quanto tempo a sandbox precisa estar sem conexão para se
	// perguntar por ela ao provider.
	LostAfter      time.Duration
	WorkspaceMount string
	HomeMount      string
	LoginMount     string
	LivePoll       time.Duration // intervalo ao esperar uma sandbox se conectar
}

// Valores padrão das montagens dentro da sandbox.
const (
	DefaultWorkspaceMount = "/home/dev/workspace"
	DefaultHomeMount      = "/home/dev/.agent-home"
	DefaultLoginMount     = "/home/dev/.agent-login"
)

// SandboxView é a sandbox como a interface a vê: registro + estado ao vivo.
type SandboxView struct {
	Sandbox
	OwnerName string `json:"ownerName"`
	// Can são as ações que quem pediu pode fazer nela.
	Can       []Action               `json:"can"`
	Connected bool                   `json:"connected"`
	Version   string                 `json:"version,omitempty"`
	Sessions  []protocol.SessionInfo `json:"sessions"`
	// Ports são as portas abertas, que o dono pode abrir no preview.
	Ports []int `json:"ports"`
	// ConnectionID é a conta de código da sandbox, só para quem pode trocá-la.
	ConnectionID string `json:"connectionId,omitempty"`
	// Lifecycle diz quando e por que a plataforma vai suspendê-la ou apagá-la.
	Lifecycle Lifecycle `json:"lifecycle"`
	// Loss é o que se perdeu com o container, se ele foi removido por fora: com
	// "container" e "home", retomar a recupera; com "workspace", só resta apagá-la.
	Loss Loss `json:"loss,omitempty"`
	// Split é a tarefa dividida de que ela é uma parte.
	Split string `json:"split,omitempty"`
	// Stage é o que falta para ela ligar, enquanto é criada ou retomada; ausente, não se sabe.
	Stage provider.Stage `json:"stage,omitempty"`
	// MovedFrom é a sandbox que ela substitui, enquanto a troca não termina.
	MovedFrom string `json:"movedFrom,omitempty"`
}

// CreateSandboxRequest é o pedido de uma nova sandbox.
type CreateSandboxRequest struct {
	Title     string `json:"title"`
	Blueprint string `json:"blueprint"`
	RepoURL   string `json:"repoUrl"`
	Branch    string `json:"branch"`
	SaveWIP   bool   `json:"saveWip"`
	// ConnectionID é a conta de código da pessoa que a sandbox usa sempre;
	// vazio, a plataforma escolhe pelo endereço do repositório.
	ConnectionID string `json:"connectionId"`
	// TeamID é o time que vê a sandbox; vazio, ela é pessoal.
	TeamID string `json:"teamId"`
	// Size é um tamanho do catálogo; vazio, o do blueprint.
	Size string `json:"size"`
	// Prompt é o pedido com que a primeira sessão dela começa; só pelo navegador.
	Prompt string `json:"prompt"`
	// PromptAgent é o agente que o playbook do pedido sugere.
	PromptAgent string `json:"-"`
	// Auto marca o título que veio de uma tarefa: o agente pode melhorá-lo.
	Auto bool `json:"-"`
	// Agent é o agente da tarefa que a sandbox vai rodar; vazio, com Auto, é o do
	// ambiente. Sem ele, a sandbox não serve.
	Agent string `json:"-"`
	// Pool cria a sandbox como reserva do gatilho ou de um revisor (só a automação).
	Pool string `json:"-"`
	// OwnVariables são as variáveis da pessoa que ela recebe, com Auto ou Pool; ausente, nenhuma.
	OwnVariables VariableChoice `json:"-"`
	// Handoff é a oferta aceita de que ela nasce (só o pacote sharing).
	Handoff *AcceptedHandoff `json:"-"`
	// Part é a parte de uma tarefa dividida que ela vai fazer (só o pacote splits).
	Part *PartBirth `json:"-"`
}

// ServiceStore é o que o ciclo de vida das sandboxes guarda e consulta.
type ServiceStore interface {
	SandboxStore
	AgentCredentialStore
	RepoBaseStore
	ReadySlotStore
	LinkStore
	FirstPromptStore
	PrintStore
	PrintPostStore
	AuthorshipStore
	DriveStore
	LimitStore
	AgentStore
	AuditStore
	RetentionStore
	AccountStore
	VariableStore
	TaskVariableStore
	AgentLoginStore
	UsageStore
	BudgetStore
	GetUser(ctx context.Context, id string) (User, error)
	Organization(ctx context.Context) (Organization, error)
	GetConnection(ctx context.Context, id string) (Connection, error)
	ListTeams(ctx context.Context) ([]Team, error)
	GetTeam(ctx context.Context, id string) (Team, error)
	ListUsers(ctx context.Context) ([]User, error)
	ListTasks(ctx context.Context, ownerID string) ([]Task, error)
	DoneTasks(ctx context.Context) ([]Task, error)
	TaskRequester(ctx context.Context, taskID string) (string, error)
	RepoBlueprint(ctx context.Context, ownerID, repo string) (string, error)
	SetRepoBlueprint(ctx context.Context, ownerID, repo, blueprintID string) error
	EmitEvents(ctx context.Context, facts ...Fact) error
	AcceptHandoff(ctx context.Context, id string, now time.Time, sb Sandbox, brief SandboxBrief, quota Quota) error
	SandboxBrief(ctx context.Context, sandboxID string) (SandboxBrief, error)
	SplitStore
	PendingSuggestions(ctx context.Context, sandboxIDs []string, now time.Time) (map[[2]string]int, error)
	Recordings(ctx context.Context, f RecordingFilter) ([]Recording, error)
}

// BlueprintSource diz como nasce uma sandbox.
type BlueprintSource interface {
	ByID(ctx context.Context, id string) (Blueprint, error)
	// Choose confere se a pessoa pode usar o blueprint e resolve AutoBlueprint.
	Choose(ctx context.Context, user User, id, repoURL string) (Blueprint, error)
}

// Service orquestra o ciclo de vida das sandboxes.
type Service struct {
	// sessionsEnded encerra os convites de sessões que acabaram; ver UseSharing.
	sessionsEnded func(ctx context.Context, sandboxID, session string) error
	// valuesSent diz às gravações o que não gravar; ver UseRecordings.
	valuesSent func(sandboxID string, values []string)
	Background
	cfg        Config
	store      ServiceStore
	prov       provider.Provider
	live       LiveSource
	webEditors WebEditors
	rawLive    LiveSource // com as datas como a sandbox as disse
	secrets    UserSecrets
	accounts   *Accounts
	branches   *scm.DefaultBranches
	blueprints BlueprintSource
	env        EnvCommands
	workspace  WorkspaceReader
	presence   AgentPresence
	browser    BrowserDriver
	access     AgentAccess
	images     ImageGuard
	network    NetworkGuard
	egressSync func(ctx context.Context) error
	notices    notices
	meter      Meter
	log        *slog.Logger
	now        func() time.Time
	staleMu    sync.Mutex
	staleAt    map[string]time.Time // por sandbox
	// lastBeat é a última batida do uso antes de a plataforma subir; ver StartUsage.
	lastBeat time.Time
	sumMu    sync.Mutex
	limitsMu sync.Mutex // uma mudança dos limites por vez
	slots    readySlots
	starts   starts
	sum      *teamSum // a soma do gasto em andamento; nil, nenhuma
}

// NewService cria o orquestrador. secrets pode ser nil (nada é injetado).
func NewService(cfg Config, store ServiceStore, prov provider.Provider, live LiveSource, secrets UserSecrets, blueprints BlueprintSource, log *slog.Logger) *Service {
	if cfg.WorkspaceMount == "" {
		cfg.WorkspaceMount = DefaultWorkspaceMount
	}
	if cfg.HomeMount == "" {
		cfg.HomeMount = DefaultHomeMount
	}
	if cfg.LoginMount == "" {
		cfg.LoginMount = DefaultLoginMount
	}
	if cfg.AgentTokenTTL == 0 {
		cfg.AgentTokenTTL = time.Hour
	}
	if cfg.BootTokenTTL == 0 {
		cfg.BootTokenTTL = DefaultBootTokenTTL
	}
	if cfg.RepeatLimit == 0 {
		cfg.RepeatLimit = DefaultRepeatLimit
	}
	if cfg.LivePoll == 0 {
		cfg.LivePoll = 2 * time.Second
	}
	if cfg.LostAfter == 0 {
		cfg.LostAfter = DefaultLostAfter
	}
	if cfg.AuditMinDays == 0 {
		cfg.AuditMinDays = DefaultAuditMinDays
	}
	if cfg.MaxPerUser == 0 {
		cfg.MaxPerUser = 5
	}
	s := &Service{
		cfg: cfg, store: store, prov: prov, secrets: secrets, accounts: NewAccounts(store, secrets, cfg.SCM), blueprints: blueprints, log: log,
		now: time.Now, meter: noMeter{}, images: plainImages{}, network: openNetwork{}, webEditors: noWebEditors{}, staleAt: map[string]time.Time{},
	}
	s.branches = scm.NewDefaultBranches(func() time.Time { return s.now() })
	if live != nil {
		s.rawLive = live
		s.live = pastOnly{live, func() time.Time { return s.now() }, func(id string) WebEditorActivity { return s.webEditors.Activity(id) }}
	}
	return s
}

// UseClock troca o relógio que decide suspensões e exclusões, para os testes.
func (s *Service) UseClock(now func() time.Time) { s.now = now }

// async executa uma operação de ciclo de vida fora da requisição HTTP.
func (s *Service) async(from context.Context, fn func(ctx context.Context)) {
	s.GoFrom(from, OperationTimeout, fn)
}

// Audit registra uma ação; falhas de auditoria são logadas, não interrompem a operação.
func (s *Service) Audit(ctx context.Context, actor User, action, target, detail string) {
	if err := s.store.AppendAudit(ctx, NewAudit(actor, action, target, detail)); err != nil {
		s.log.ErrorContext(ctx, "falha ao registrar auditoria", "acao", action, "erro", err)
	}
}

// NewAudit é o registro do que actor fez, e com qual token.
func NewAudit(actor User, action, target, detail string) AuditEntry {
	e := AuditEntry{ActorID: actor.ID, Actor: actor.Name, Action: action, Target: target, Detail: detail}
	if actor.Token != nil {
		e.TokenID, e.TokenName = actor.Token.ID, actor.Token.Name
	}
	return e
}

// CreateSandbox registra a sandbox e a provisiona em segundo plano.
func (s *Service) CreateSandbox(ctx context.Context, user User, req CreateSandboxRequest) (Sandbox, error) {
	if err := CheckUse(user, req.TeamID); err != nil {
		return Sandbox{}, err
	}
	if err := ValidateRepoURL(req.RepoURL); err != nil {
		return Sandbox{}, err
	}
	if err := validateBranch(req.Branch); err != nil {
		return Sandbox{}, err
	}
	prompt, err := cleanFirstPrompt(user, req.Prompt)
	if err != nil {
		return Sandbox{}, err
	}
	bp, err := s.blueprints.Choose(ctx, user, req.Blueprint, req.RepoURL)
	if err != nil {
		return Sandbox{}, err
	}
	if strings.HasPrefix(req.Pool, reviewPool) {
		bp = reviewerBlueprint(bp)
	}
	title, err := cleanTitle(req.Title)
	if err != nil {
		return Sandbox{}, err
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return Sandbox{}, err
	}
	policy, err := s.PolicyFor(ctx, req.TeamID)
	if err != nil {
		return Sandbox{}, err
	}
	if err := policy.CheckSize(req.Size); err != nil {
		return Sandbox{}, err
	}
	if err := policy.Sandbox.CheckBlueprint(bp); err != nil {
		return Sandbox{}, err
	}
	agent := ""
	if req.Auto {
		agent = s.agentFor(ctx, bp, req.Agent)
	}
	if err := s.checkImages(ctx, bp, agent, policy.Rules); err != nil {
		return Sandbox{}, err
	}
	conn, err := BindConnection(ctx, s.accounts, RepoUse{OwnerID: user.ID, TeamID: req.TeamID, ConnectionID: req.ConnectionID, RepoURL: req.RepoURL, New: !req.Auto, ByToken: user.Token != nil && !req.Auto})
	if err != nil {
		return Sandbox{}, err
	}
	if err := s.CheckTeamBudget(ctx, req.TeamID); err != nil {
		return Sandbox{}, err
	}
	quota := limits.quota(0)
	quota.Reserve = req.Pool != ""
	var own *VariableChoice
	if req.Auto || req.Pool != "" { // foi a plataforma que a abriu
		choice, err := req.OwnVariables.Clean()
		if err != nil {
			return Sandbox{}, err
		}
		own = &choice
	}
	id, slotted := s.sandboxID(ctx, user.ID, bp, policy.Resources(bp, req.Size)) // daqui a save, nada pode falhar: a vaga ficaria tomada
	sb := Sandbox{ID: id, OwnerID: user.ID, TeamID: req.TeamID, ConnectionID: conn.ID, OriginTeam: bp.Origin(), AccountTeam: bp.AccountTeam, Title: title, TitleByUser: title != "" && !req.Auto, Blueprint: bp.ID, RepoURL: req.RepoURL, Branch: req.Branch, SaveWIP: req.SaveWIP && req.RepoURL != "", Pool: req.Pool, Size: req.Size, Docker: &bp.Docker, Browser: bp.Browser, ImageDigest: bp.Proof.Digest, OwnVariables: own, State: StateProvisioning}
	sb.ReadWith(conn.TeamID)
	if sb.Reviewer() {
		sb.NetworkLimit = []string{} // só os destinos do agente
	}
	save := func(ctx context.Context) error { return s.store.CreateSandbox(ctx, sb, quota) }
	if h := req.Handoff; h != nil {
		sb.OriginTeam, sb.AccountTeam = JoinOrigins(sb.OriginTeam, h.OriginTeam), JoinOrigins(sb.AccountTeam, h.AccountTeam)
		now := s.now().UTC()
		save = func(ctx context.Context) error {
			return s.store.AcceptHandoff(ctx, h.ID, now, sb, h.brief(id, now), quota)
		}
	}
	if p := req.Part; p != nil {
		p.inherit(&sb)
		save = func(ctx context.Context) error { return s.store.StartPart(ctx, p.Place(id), sb, quota) }
	}
	// Antes de gravar: quem a vir no banco já pode cancelá-la.
	op, err := s.starts.begin(ctx, id, "")
	if err != nil {
		return Sandbox{}, err
	}
	saving, cancel := context.WithTimeout(ctx, slotClaim)
	defer cancel()
	if err := save(saving); err != nil {
		op.end()
		if slotted {
			s.returnSlot(ctx, id, err)
		}
		return Sandbox{}, s.nameRunning(ctx, user, user.ID, sb.TeamID, err)
	}
	if prompt != "" { // ela já existe: sem o pedido, a pessoa ainda pode escrevê-lo na sessão
		if err := s.store.SetFirstPrompt(ctx, id, FirstPrompt{Text: prompt, Agent: req.PromptAgent}); err != nil {
			s.log.ErrorContext(ctx, "o pedido da sandbox não foi guardado", "sandbox", id, "erro", err)
		}
	}
	s.yieldReserves(ctx, sb)
	detail := "blueprint=" + bp.ID
	if sb.OriginTask != "" {
		detail += " tarefa=" + sb.OriginTask
	}
	s.Audit(ctx, user, "sandbox.create", id, detail)
	// Lida antes de começar: a resposta é sempre a sandbox sendo criada.
	created, err := s.store.GetSandbox(ctx, id)
	if err != nil { // ela já existe: um erro aqui diria a quem pediu que não
		s.log.WarnContext(ctx, "a sandbox criada não foi lida de volta", "sandbox", id, "erro", err)
		created = sb
		created.CreatedAt = s.now().UTC()
		created.UpdatedAt = created.CreatedAt
	}
	s.asyncStart(ctx, op, func(ctx context.Context) { s.provision(ctx, op, user, sb, bp, slotted) })
	return created, nil
}

// provision cria a sandbox no provider. slotted diz que ela tomou uma vaga pronta: clonar de novo
// num disco já conectado leva menos que conectar o da cópia, que fica para quando não há vaga.
func (s *Service) provision(ctx context.Context, op *startOp, user User, sb Sandbox, bp Blueprint, slotted bool) {
	start := time.Now()
	watched := op.watch(ctx)
	var spec provider.Spec
	err := canceled(ctx)
	if err == nil {
		spec, err = s.newSpec(ctx, user, sb, bp)
	}
	if err == nil && spec.LoginVolume != "" {
		spec.LoginCheck, err = s.guardLogins(watched, sb)
	}
	var base RepoBase
	known, fresh := false, false
	if err == nil && s.wantsRepoBase(sb, bp) {
		if base, known = s.repoBase(ctx, sb); known {
			fresh = s.now().Sub(base.CreatedAt) < repoBaseAge
		}
		known = known && !slotted
		if known {
			spec.TemplateVolume, spec.Env["AGENTD_REPO_BASE"] = base.Volume, "true"
		}
	}
	var ref string
	if err == nil {
		s.reserveResources(ctx, sb.ID, spec.CPUs, spec.MemoryMB)
		ref, err = s.createChecked(watched, sb, spec)
	}
	recorded := s.finish(ctx, sb.ID, StateProvisioning, start, ref, err)
	op.end()
	switch {
	case !recorded: // cancelada: a cópia não é ruim por isso, nem há o que guardar
	case err != nil && known && !refusedByLogin(err):
		// Na dúvida, a próxima tentativa clona de novo.
		ctx, cancel := ending(ctx)
		defer cancel()
		if dropErr := s.store.DeleteRepoBase(ctx, base.Volume); dropErr == nil {
			DropVolume(ctx, s.prov, s.log, base.Volume)
		}
	case err == nil && !fresh && s.wantsRepoBase(sb, bp):
		s.saveRepoBase(ctx, sb)
	}
}

// finish aplica o resultado de uma operação assíncrona, começada em start, na máquina de estados.
func (s *Service) finish(ctx context.Context, id string, from SandboxState, start time.Time, ref string, opErr error) (recorded bool) {
	return s.settle(ctx, id, from, start, outcome{ref: ref}, opErr)
}

// settle é finish com o desfecho inteiro. recorded é falso se ele não foi gravado, e então nada do
// que viria depois pode acontecer: a sandbox não está como a operação a deixaria. A que ligava uma e
// perdeu a vez foi cancelada, e isso não é falha nem conta nas medidas.
func (s *Service) settle(ctx context.Context, id string, from SandboxState, start time.Time, done outcome, opErr error) (recorded bool) {
	ctx, cancel := ending(ctx)
	defer cancel()
	took := time.Since(start)
	ev, msg := EventSucceeded, done.note
	switch {
	case opErr != nil && done.refused:
		ev, msg = EventRefused, opErr.Error()
	case opErr != nil:
		ev, msg = EventFailed, opErr.Error()
	case done.neverBorn:
		ev = EventFailed
	}
	next, err := Transition(from, ev)
	if err != nil {
		s.log.ErrorContext(ctx, "transição inesperada", "sandbox", id, "erro", err)
		return false
	}
	err = s.record(ctx, id, from, next, done.ref, msg)
	if from.Starting() && (errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound)) {
		s.log.InfoContext(ctx, "a sandbox foi cancelada enquanto ligava", "sandbox", id, "estado", from)
		return false
	}
	s.meter.SandboxOperation(operationOf[from], took, opErr)
	if opErr != nil {
		s.log.ErrorContext(ctx, "operação de sandbox falhou", "sandbox", id, "estado", from, "erro", opErr)
	}
	if err != nil {
		s.log.ErrorContext(ctx, "falha ao atualizar sandbox", "sandbox", id, "erro", err)
		return false
	}
	// O acesso pode ter sido cortado enquanto ela ligava.
	if next == StateRunning && s.revoked(ctx, id) {
		s.suspendRevoked(ctx, id)
	}
	return true
}

// record grava como uma operação terminou, e insiste um pouco se o banco falha: sem isso, a sandbox
// ficaria no meio do caminho até a plataforma reiniciar.
func (s *Service) record(ctx context.Context, id string, from, next SandboxState, ref, msg string) error {
	err := s.store.UpdateSandbox(ctx, id, from, next, ref, msg)
	for start := time.Now(); err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) && time.Since(start) < recordTimeout; {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(recordInterval):
		}
		if err = s.store.UpdateSandbox(ctx, id, from, next, ref, msg); errors.Is(err, ErrConflict) {
			// A resposta da tentativa anterior pode ter se perdido depois de gravada.
			now, getErr := s.store.GetSandbox(ctx, id)
			switch {
			case getErr == nil && now.State == next && now.LastError == msg:
				return nil
			case getErr != nil && !errors.Is(getErr, ErrNotFound): // sem saber, não é um cancelamento
				err = fmt.Errorf("conferindo o que ficou gravado: %w", getErr)
			}
		}
	}
	return err
}

// Get devolve a sandbox se a pessoa puder fazer a ação nela.
func (s *Service) Get(ctx context.Context, user User, action Action, id string) (Sandbox, error) {
	sb, err := s.store.GetSandbox(ctx, id)
	if err != nil {
		return Sandbox{}, err
	}
	if sb.Locked() && user.ID != platformUser.ID {
		return Sandbox{}, ErrNotFound // ninguém entra na sandbox de teste, nem quem empresta a vaga
	}
	if err := Authorize(user, action, sb.Resource()); err != nil {
		return Sandbox{}, err
	}
	return sb, nil
}

// GetAs é Get para quem só tem o id da pessoa, como o cookie do preview: o papel
// e o bloqueio valem os de agora.
func (s *Service) GetAs(ctx context.Context, userID string, action Action, id string) (Sandbox, error) {
	user, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return Sandbox{}, err
	}
	if user.Disabled {
		return Sandbox{}, ErrNotFound
	}
	return s.Get(ctx, user, action, id)
}

// List devolve as sandboxes visíveis ao usuário, com o estado ao vivo do Relay.
func (s *Service) List(ctx context.Context, user User) ([]SandboxView, error) {
	sbs, err := s.store.ListSandboxes(ctx, ReachOf(user, ViewSandbox))
	if err != nil {
		return nil, err
	}
	// As reservas dos gatilhos aparecem quando uma tarefa as pega.
	sbs = slices.DeleteFunc(sbs, func(sb Sandbox) bool { return sb.Pool != "" })
	return s.views(ctx, user, sbs), nil
}

// View devolve uma sandbox com o estado ao vivo do Relay.
func (s *Service) View(ctx context.Context, user User, id string) (SandboxView, error) {
	sb, err := s.Get(ctx, user, ViewSandbox, id)
	if err != nil {
		return SandboxView{}, err
	}
	return s.views(ctx, user, []Sandbox{sb})[0], nil
}

func (s *Service) views(ctx context.Context, user User, sbs []Sandbox) []SandboxView {
	live, next, annotated := s.liveByID(ctx), s.lifecycles(ctx), s.annotated(ctx, sbs)
	names := s.OwnerNames(ctx)
	out := make([]SandboxView, 0, len(sbs))
	for _, sb := range sbs {
		v := SandboxView{Sandbox: sb, OwnerName: names(sb.OwnerID), Loss: LossOf(sb), Can: Allowed(user, "sandbox:", sb.Resource()), Sessions: []protocol.SessionInfo{}, Ports: []int{}}
		v.Stage, v.MovedFrom = s.starts.of(sb)
		if part, ok := sb.Part(); ok {
			v.Split = part.Split
		}
		if Can(user, ChooseSandboxAccount, sb.Resource()) {
			v.ConnectionID = sb.ConnectionID
		}
		l, ok := live[sb.ID]
		v.Lifecycle = next(sb, l, ok)
		if ok {
			v.Connected, v.Version = true, l.Version
			if l.Ports != nil {
				v.Ports = l.Ports
			}
			if l.Sessions != nil {
				v.Sessions = annotated(sb.ID, l.Sessions)
			}
			switch {
			case !Can(user, ReadWorkspace, sb.Resource()):
				v.Ports, v.Sessions = []int{}, outsideSessions(v.Sessions)
			case !Can(user, OpenSandbox, sb.Resource()):
				v.Sessions = withoutScreen(v.Sessions)
			}
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// outsideSessions é o que quem não abre o terminal vê das sessões: que existem
// e quando mexeram. O assunto, o aviso e as últimas linhas da tela são conteúdo.
func outsideSessions(sessions []protocol.SessionInfo) []protocol.SessionInfo {
	out := make([]protocol.SessionInfo, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, protocol.SessionInfo{
			Name: s.Name, Background: s.Background, CreatedAt: s.CreatedAt, LastActivity: s.LastActivity, Attached: s.Attached, Busy: s.Busy, Mode: s.Mode, Preview: []string{},
		})
	}
	return out
}

// withoutScreen tira das sessões o que o terminal mostrou. Quem só lê, com um
// token de API, não recebe o fim da tela: pode haver um segredo impresso nela.
func withoutScreen(sessions []protocol.SessionInfo) []protocol.SessionInfo {
	out := slices.Clone(sessions)
	for i := range out {
		out[i].Preview, out[i].Alert = []string{}, nil
	}
	return out
}

// OwnerNames devolve uma função que diz o nome de uma pessoa, lembrando os que
// já leu. Quem não existe mais fica sem nome.
func (s *Service) OwnerNames(ctx context.Context) func(id string) string {
	names := map[string]string{}
	return func(id string) string {
		if _, ok := names[id]; !ok {
			u, err := s.store.GetUser(ctx, id)
			if err != nil {
				return ""
			}
			names[id] = u.Name
		}
		return names[id]
	}
}

// AgentCommand devolve o agente que as sessões da sandbox executam. Sessões
// sempre rodam um agente: blueprints sem agente não abrem sessões.
func (s *Service) AgentCommand(ctx context.Context, sb Sandbox) (AgentLaunch, error) {
	return s.agentCommand(ctx, sb, "")
}

// agentCommand é o comando do agente escolhido (vazio: o padrão da sandbox).
func (s *Service) agentCommand(ctx context.Context, sb Sandbox, agent string) (AgentLaunch, error) {
	bp, err := s.blueprints.ByID(ctx, sb.Blueprint)
	if err != nil {
		return AgentLaunch{}, err
	}
	return s.sessionAgentCommand(ctx, bp, agent)
}

// SessionCommand devolve o comando de uma sessão nova, com o agente escolhido
// (vazio: o padrão). O nome de um agente em segundo plano ("bg-<id>") abre
// esse agente em vez de começar outro.
func (s *Service) SessionCommand(ctx context.Context, sb Sandbox, name, agent string) (AgentLaunch, error) {
	launch, err := s.agentCommand(ctx, sb, agent)
	if err != nil {
		return AgentLaunch{}, err
	}
	if id, ok := protocol.BackgroundID(name); ok {
		if attach := adapter.Of(launch.Command).Attach(id); attach != "" {
			// Só mostra um agente que já roda: não há outro para confundir.
			launch.Command, launch.Ambiguous = attach, false
		}
	}
	return launch, nil
}

// Limites das sessões abertas pelo próprio agente.
const (
	maxAgentSessions = 10
	maxAgentPrompt   = 8000
)

// AgentSessionCommand monta o comando de uma sessão pedida pelo agente da
// sandbox e devolve o dono dela, em nome de quem a ação é auditada.
func (s *Service) AgentSessionCommand(ctx context.Context, sandboxID, agent, prompt string) (AgentLaunch, User, error) {
	sb, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return AgentLaunch{}, User{}, err
	}
	prompt = strings.TrimSpace(prompt)
	// Um "-" no começo viraria uma opção do agente, como pular permissões.
	if strings.HasPrefix(prompt, "-") || strings.ContainsRune(prompt, 0) || utf8.RuneCountInString(prompt) > maxAgentPrompt {
		return AgentLaunch{}, User{}, fmt.Errorf("%w: a instrução não pode começar com \"-\" nem passar de %d caracteres", ErrInvalidInput, maxAgentPrompt)
	}
	live, _, err := s.Live(ctx, sandboxID)
	if err != nil {
		return AgentLaunch{}, User{}, err
	}
	if n := len(live.Sessions); n >= maxAgentSessions {
		return AgentLaunch{}, User{}, fmt.Errorf("%w: a sandbox já tem %d sessões; encerre uma antes", ErrConflict, n)
	}
	if err := s.checkSessionAgent(ctx, agent); err != nil {
		return AgentLaunch{}, User{}, err
	}
	launch, err := s.agentCommand(ctx, sb, agent)
	if err == nil && prompt != "" {
		launch.Command = withPrompt(launch.agent, launch.Command, prompt)
	}
	return launch, owner, err
}

// Live devolve o estado ao vivo da sandbox; false se o agentd dela não está
// conectado ao Relay.
func (s *Service) Live(ctx context.Context, sandboxID string) (LiveSandbox, bool, error) {
	if s.live == nil {
		return LiveSandbox{}, false, nil
	}
	list, err := s.live.List(ctx)
	if err != nil {
		return LiveSandbox{}, false, err
	}
	for _, l := range list {
		if l.ID == sandboxID {
			return l, true, nil
		}
	}
	return LiveSandbox{}, false, nil
}

// AgentSandbox devolve a sandbox de um agente e o dono dela. O id vem do token
// conferido pelo Relay, nunca de um argumento do agente.
func (s *Service) AgentSandbox(ctx context.Context, sandboxID string) (Sandbox, User, error) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return Sandbox{}, User{}, err
	}
	if sb.Trial() {
		return Sandbox{}, User{}, errTrial
	}
	if sb.Reviewer() {
		return Sandbox{}, User{}, errReviewer
	}
	if sb.State != StateRunning {
		return Sandbox{}, User{}, fmt.Errorf("%w: a sandbox não está rodando", ErrConflict)
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err == nil {
		err = CheckOperator(owner)
	}
	return sb, owner, err
}

// AgentResources diz o que cada blueprint daria: a esta sandbox (own), com o
// tamanho dela, ou a uma nova do mesmo time. Sem a política, vale o que o
// blueprint pede.
func (s *Service) AgentResources(ctx context.Context, sandboxID string, own bool) func(bp Blueprint) Resources {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return ResourcesOf
	}
	p, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return ResourcesOf
	}
	size := ""
	if own {
		size = sb.Size
	}
	return func(bp Blueprint) Resources { return p.Resources(bp, size) }
}

// StartingSandbox é AgentSandbox para o que o agentd busca ao partir: a sandbox
// ainda está sendo criada ou retomada.
func (s *Service) StartingSandbox(ctx context.Context, sandboxID string) (Sandbox, User, error) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return Sandbox{}, User{}, err
	}
	if sb.State != StateRunning && sb.State != StateProvisioning && sb.State != StateResuming {
		return Sandbox{}, User{}, fmt.Errorf("%w: a sandbox não está rodando", ErrConflict)
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err == nil {
		err = CheckOperator(owner)
	}
	return sb, owner, err
}

// stateChange é uma operação pedida sobre uma sandbox.
type stateChange struct {
	event   Event
	can     Action
	auditAs string // a ação, na auditoria
	// cancels deixa interromper a sandbox que ainda está ligando. Só com uma decisão de alguém: as
	// rotinas da plataforma esperam ela ligar.
	cancels bool
	// only recusa, com StateChangedError, a sandbox que não está neste estado; vazio, vale o que a
	// máquina de estados deixa.
	only SandboxState
	// enter grava o estado novo; nil é UpdateSandbox. A que ainda está ligando não passa por ele.
	enter func(sb Sandbox, next SandboxState) error
	// keepError mantém LastError: se a operação não terminar, o que se sabe dela ainda vale.
	keepError bool
}

// enterState confere a pessoa e grava o estado novo. sb é a sandbox como estava.
//
// Se ela ligava, a operação que a ligava ainda está viva: quem chama a interrompe e espera antes de
// mexer no provider. Se ela terminou de ligar entre ler e gravar, ainda dá para suspendê-la, que não
// perde nada. Apagá-la, não: quem pediu queria cancelar, e agora ela pode ter o único trabalho que há.
func (s *Service) enterState(ctx context.Context, user User, id string, c stateChange) (sb Sandbox, next SandboxState, err error) {
	var before SandboxState // o que a primeira leitura achou, se foi preciso ler de novo
	for {
		if sb, err = s.Get(ctx, user, c.can, id); err != nil {
			return Sandbox{}, "", err
		}
		if before != "" && c.event == EventDelete && sb.State != before {
			return Sandbox{}, "", &StateChangedError{Seen: before, Now: sb.State}
		}
		if c.only != "" && sb.State != c.only {
			return Sandbox{}, "", &StateChangedError{Seen: c.only, Now: sb.State}
		}
		next, err = Transition(sb.State, c.event)
		starting := sb.State.Starting()
		if err == nil && starting && !c.cancels {
			err = fmt.Errorf("%w: a sandbox ainda está ligando", ErrInvalidTransition)
		}
		if err != nil {
			return Sandbox{}, "", err
		}
		switch {
		case starting:
			// A que se refaz escreve em LastError enquanto liga: só o banco sabe o de agora.
			var was Sandbox
			mark := ""
			if next == StateSuspending {
				mark = resumeCanceledMark
			}
			if was, err = s.store.InterruptSandbox(ctx, id, sb.State, next, mark); err == nil {
				sb = was
			}
		case c.enter != nil:
			err = c.enter(sb, next)
		case c.keepError:
			err = s.store.UpdateSandbox(ctx, id, sb.State, next, "", sb.LastError)
		default:
			err = s.store.UpdateSandbox(ctx, id, sb.State, next, "", "")
		}
		if starting && before == "" && errors.Is(err, ErrConflict) {
			before = sb.State
			continue
		}
		if err != nil {
			return Sandbox{}, "", err
		}
		s.Audit(ctx, user, c.auditAs, id, canceledWhile[sb.State])
		return sb, next, nil
	}
}

// Suspend para a sandbox, mantendo os volumes. O agentd salva o WIP ao receber o sinal, se a
// sandbox foi criada com SaveWIP. A que está sendo retomada tem a retomada cancelada.
func (s *Service) Suspend(ctx context.Context, user User, id string) (Sandbox, error) {
	return s.SuspendSeen(ctx, user, id, "")
}

// SuspendSeen é Suspend para quem viu a sandbox em seen: se ela mudou, nada acontece, e o erro é
// StateChangedError. Vazio, não se confere.
func (s *Service) SuspendSeen(ctx context.Context, user User, id string, seen SandboxState) (Sandbox, error) {
	return s.suspend(ctx, user, id, "", stateChange{auditAs: "sandbox.suspend", cancels: true, only: seen})
}

// suspend para a sandbox; note é o que a pessoa precisa saber dela.
func (s *Service) suspend(ctx context.Context, user User, id, note string, c stateChange) (Sandbox, error) {
	c.event, c.can = EventSuspend, SuspendSandbox
	sb, next, err := s.enterState(ctx, user, id, c)
	if err != nil {
		return Sandbox{}, err
	}
	// Só a que ligava: a operação que acabou de ligá-la ainda pode estar no fim, como o de uma troca.
	var stopped func(context.Context) error
	if sb.State.Starting() {
		stopped = s.starts.interrupt(id)
	}
	s.async(ctx, func(ctx context.Context) {
		start := time.Now()
		done, err := outcome{note: note}, error(nil)
		if stopped != nil {
			if err = stopped(ctx); err == nil {
				done, err = s.settleCanceled(ctx, sb)
			}
			err = keepLoss(sb, err)
		} else {
			s.endSessions(ctx, sb.ID, "") // antes de parar, que demora
			s.saveWork(ctx, sb)
			err = s.stop(ctx, sb)
		}
		s.settle(ctx, id, next, start, done, err)
	})
	now := sb
	now.State = next
	return now, nil
}

// Resume religa a sandbox suspensa (ou tenta de novo uma que falhou).
// Ela volta a trabalhar com a conta do dono, que precisa ainda ter acesso. Se o
// container foi removido por fora, é refeito sobre os volumes que ficaram. O orçamento
// do time não a impede: quem parou precisa poder salvar o que fez.
func (s *Service) Resume(ctx context.Context, user User, id string) (Sandbox, error) {
	sb, _, err := s.ResumeWatched(ctx, user, id)
	return sb, err
}

// ResumeWatched é Resume para quem espera a sandbox ligar: canceled informa se alguém cancelou esta
// retomada. A que terminou de ligar e foi suspensa depois não foi cancelada.
func (s *Service) ResumeWatched(ctx context.Context, user User, id string) (sb Sandbox, canceled func() bool, err error) {
	sb, op, err := s.resume(ctx, user, id)
	if err != nil {
		return Sandbox{}, nil, err
	}
	return sb, op.wasCanceled, nil
}

func (s *Service) resume(ctx context.Context, user User, id string) (Sandbox, *startOp, error) {
	sb, err := s.Get(ctx, user, ResumeSandbox, id)
	if err != nil {
		return Sandbox{}, nil, err
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err == nil {
		err = CheckOperator(owner)
	}
	if err != nil {
		return Sandbox{}, nil, err
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return Sandbox{}, nil, err
	}
	if _, err := Transition(sb.State, EventResume); err != nil {
		return Sandbox{}, nil, err
	}
	op, err := s.starts.begin(ctx, id, "") // antes de gravar, como ao criar
	if err != nil {
		return Sandbox{}, nil, err
	}
	sb, next, err := s.enterState(ctx, user, id, stateChange{event: EventResume, can: ResumeSandbox, auditAs: "sandbox.resume", enter: func(sb Sandbox, _ SandboxState) error {
		if err := s.store.ResumeSandbox(ctx, id, sb.State, limits.RunningPerUser); err != nil {
			return s.nameRunning(ctx, user, sb.OwnerID, sb.TeamID, err)
		}
		s.yieldReserves(ctx, sb)
		return nil
	}})
	if err != nil {
		op.end()
		return Sandbox{}, nil, err
	}
	turnOn := func(ctx context.Context) (done outcome, err error) {
		defer func() {
			// Recusada depois de o ambiente sair, ela não volta a ser só uma suspensa.
			_, lost := errors.AsType[*LossError](err)
			login := !lost && refusedByLogin(err)
			err = keepLoss(sb, err)
			_, image := errors.AsType[*ImageError](err)
			done.refused = sb.State == StateSuspended && (image || login)
		}()
		if err := canceled(ctx); err != nil {
			return outcome{}, err
		}
		check, err := s.guardLogins(ctx, sb)
		if err != nil {
			return outcome{}, err
		}
		bp, err := s.blueprints.ByID(ctx, sb.Blueprint)
		if sb.ProviderRef == "" {
			// Falhou antes de existir: provisiona do zero.
			if err != nil {
				return outcome{}, err
			}
			if !bp.UsableBy(owner) {
				return outcome{}, fmt.Errorf("%w: o blueprint desta sandbox não está mais disponível para quem é dono dela", ErrInvalidInput)
			}
			spec, err := s.newSpec(ctx, owner, sb, bp)
			if err != nil {
				return outcome{}, err
			}
			s.reserveResources(ctx, sb.ID, spec.CPUs, spec.MemoryMB)
			spec.LoginCheck = check
			ref, err := s.createChecked(ctx, sb, spec)
			return outcome{ref: ref}, err
		}
		var size provider.Size
		if err == nil { // com o blueprint apagado, ela volta como estava
			res, err := s.resourcesFor(ctx, sb, bp)
			if err != nil {
				return outcome{}, err
			}
			if sb.Docker != nil {
				res.Docker = *sb.Docker // religar não o põe nem o tira
			}
			size = provider.Size{MemoryMB: res.MemoryMB, CPUs: res.CPUs, Docker: res.Docker}
			s.reserveResources(ctx, sb.ID, res.CPUs, res.MemoryMB)
		}
		lost, err := s.lostAccess(ctx, sb)
		if err != nil {
			return outcome{}, err
		}
		if lost {
			return s.replace(ctx, user, owner, sb, check)
		}
		return s.turnOn(ctx, user, owner, sb, size, check)
	}
	s.asyncStart(ctx, op, func(ctx context.Context) {
		start := time.Now()
		done, err := turnOn(op.watch(ctx))
		s.settle(ctx, id, next, start, done, err)
	})
	now := sb
	now.State = next
	return now, op, nil
}

// Delete remove container e workspace da sandbox. A home do usuário fica. A que ainda está sendo
// criada ou retomada é cancelada; se ela termina de ligar antes, fica, e o erro é StateChangedError.
func (s *Service) Delete(ctx context.Context, user User, id string) error {
	return s.DeleteSeen(ctx, user, id, "")
}

// DeleteSeen é Delete para quem viu a sandbox em seen: se ela mudou, nada é apagado, e o erro é
// StateChangedError. Vazio, não se confere.
func (s *Service) DeleteSeen(ctx context.Context, user User, id string, seen SandboxState) error {
	return s.remove(ctx, user, id, stateChange{cancels: true, keepError: true, only: seen})
}

// Discard é Delete para a plataforma: a que ainda está ligando devolve ErrInvalidTransition.
func (s *Service) Discard(ctx context.Context, user User, id string) error {
	return s.remove(ctx, user, id, stateChange{keepError: true})
}

func (s *Service) remove(ctx context.Context, user User, id string, c stateChange) error {
	c.event, c.can, c.auditAs = EventDelete, DeleteSandbox, "sandbox.delete"
	sb, _, err := s.enterState(ctx, user, id, c)
	if err == nil {
		s.erase(ctx, sb)
	}
	return err
}

// erase apaga em segundo plano a sandbox que já está em StateDeleting. Se algo ainda a ligava, também
// numa exclusão anterior que desistiu de esperar, só apaga depois que isso parar: o que fosse criado
// depois de procurar o ambiente dela ficaria para trás.
func (s *Service) erase(ctx context.Context, sb Sandbox) {
	stopped := s.starts.interrupt(sb.ID)
	s.async(ctx, func(ctx context.Context) {
		start := time.Now()
		s.endSessions(ctx, sb.ID, "")
		err := stopped(ctx)
		if err == nil {
			err = s.destroy(ctx, sb)
		}
		if err != nil {
			s.finish(ctx, sb.ID, StateDeleting, start, "", keepLoss(sb, err))
			return
		}
		s.measure(StateDeleting, start, nil)
		ctx, cancel := ending(ctx)
		defer cancel()
		if err := s.store.DeleteSandbox(ctx, sb.ID); err != nil {
			s.log.ErrorContext(ctx, "falha ao apagar registro da sandbox", "sandbox", sb.ID, "erro", err)
		}
	})
}

func (s *Service) destroy(ctx context.Context, sb Sandbox) error {
	if err := s.closeWebEditor(ctx, sb.ID, "a sandbox foi apagada"); err != nil {
		return err // ele prende o volume
	}
	refs := []string{}
	if sb.ProviderRef != "" {
		refs = append(refs, sb.ProviderRef)
	}
	// Se a plataforma parou no meio da criação, a referência não foi guardada, e o
	// container prende os volumes.
	switch ref, err := s.prov.Find(ctx, sb.ID); {
	case err == nil && ref != sb.ProviderRef:
		refs = append(refs, ref)
	case err != nil && !errors.Is(err, provider.ErrNotFound) && !errors.Is(err, provider.ErrNameTaken):
		return err
	}
	for _, ref := range refs {
		// Parada ordenada primeiro: o agentd usa o SIGTERM para salvar o WIP.
		if err := s.prov.Stop(ctx, ref); err != nil && !errors.Is(err, provider.ErrNotFound) {
			s.log.WarnContext(ctx, "parada ordenada falhou; removendo mesmo assim", "sandbox", sb.ID, "erro", err)
		}
	}
	s.cutOff(ctx, sb.ID) // só agora: ao parar, o agentd ainda envia o WIP
	for _, ref := range refs {
		if err := s.prov.Delete(ctx, ref); err != nil && !errors.Is(err, provider.ErrNotFound) {
			return err
		}
	}
	// O que uma criação cortada no meio deixou também prende os volumes.
	if err := s.prov.DeleteLeftovers(ctx, sb.ID, sandboxVolumes(sb.ID)); err != nil {
		return err
	}
	if s.slots.runner != nil {
		if err := s.releaseSlot(ctx, sb.ID); err != nil {
			return fmt.Errorf("soltando a vaga pronta da sandbox: %w", err)
		}
	}
	for _, volume := range sandboxVolumes(sb.ID) {
		if err := s.prov.DeleteVolume(ctx, volume); err != nil && !errors.Is(err, provider.ErrNotFound) {
			return err
		}
	}
	return nil
}

// Reconcile corrige sandboxes que ficaram em estado intermediário (ex.: o
// control plane reiniciou no meio de uma operação).
func (s *Service) Reconcile(ctx context.Context) error {
	if err := s.adoptBootTokens(ctx); err != nil {
		return err
	}
	sbs, err := s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return err
	}
	for _, sb := range sbs {
		if !sb.State.Busy() {
			s.resumeCut(ctx, sb.ID, sb.State)
			continue
		}
		if sb.State == StateDeleting {
			if err := s.destroy(ctx, sb); err == nil {
				_ = s.store.DeleteSandbox(ctx, sb.ID)
				continue
			}
		}
		if was, canceled := resumeCanceled(sb); canceled {
			sb = was
			// Quem pediu já recebeu que sim, e ela não pode ficar de pé: ninguém conferiu o login.
			done, err := s.settleCanceled(ctx, sb)
			state, msg := StateSuspended, done.note
			switch {
			case err != nil:
				state, msg = StateFailed, keepLoss(sb, err).Error()
			case done.neverBorn:
				state = StateFailed
			}
			if err := s.store.UpdateSandbox(ctx, sb.ID, sb.State, state, done.ref, msg); err != nil {
				return err
			}
			s.log.InfoContext(ctx, "sandbox reconciliada", "sandbox", sb.ID, "de", sb.State, "para", state)
			continue
		}
		running := false
		if sb.ProviderRef != "" {
			running = s.running(ctx, sb.ProviderRef)
		}
		ref := ""
		if !running && sb.State != StateSuspending {
			// A que foi criada pode não ter tido a referência guardada.
			if found, err := s.prov.Find(ctx, sb.ID); err == nil {
				ref = found
				running = s.running(ctx, ref)
			}
		}
		interrupted := errors.New("operação interrompida; tente retomar")
		if live := cmp.Or(ref, sb.ProviderRef); live != "" && (sb.State == StateProvisioning || sb.State == StateResuming) {
			// O pod pode ter aprovado o login antes de a plataforma dar a palavra dela.
			if running, err = s.settleInterrupted(ctx, sb, live, running); err != nil {
				interrupted = err
			}
		}
		state, msg := StateFailed, keepLoss(sb, interrupted).Error()
		switch {
		case running:
			state, msg = StateRunning, startedNote(sb)
		case sb.State == StateSuspending && sb.ProviderRef != "":
			state, msg = StateSuspended, ""
			s.cutOff(ctx, sb.ID)
		}
		if err := s.store.UpdateSandbox(ctx, sb.ID, sb.State, state, ref, msg); err != nil {
			return err
		}
		s.log.InfoContext(ctx, "sandbox reconciliada", "sandbox", sb.ID, "de", sb.State, "para", state)
		s.resumeCut(ctx, sb.ID, state)
	}
	return nil
}
