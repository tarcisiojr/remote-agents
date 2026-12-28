package platformsetup

import "time"

// Os tipos daqui são o que chega ao agente, campo a campo: nada da API nem do domínio é
// reaproveitado, para um campo novo lá não sair por aqui sem ninguém decidir. Nenhum deles leva
// segredo, instrução, valor de variável, nome ou e-mail de alguém, nem destino de webhook.

// Setup é o que a pessoa dona da sandbox já configurou na plataforma e o que falta.
type Setup struct {
	Version string `json:"version" jsonschema:"versão da plataforma"`
	Role    string `json:"role" jsonschema:"papel da pessoa na organização: admin ou dev"`
	// Repository é o da sandbox; ausente, ela não tem um.
	Repository *Repository `json:"repository,omitempty" jsonschema:"o repositório desta sandbox e a conta de código que um gatilho novo usaria nele"`
	Accounts   []Account   `json:"accounts" jsonschema:"contas de código da pessoa e dos times dela"`
	Teams      []Team      `json:"teams"`
	Triggers   []Trigger   `json:"triggers" jsonschema:"gatilhos da pessoa e dos times dela"`
	Schedules  []Schedule  `json:"schedules" jsonschema:"tarefas agendadas da pessoa e dos times dela"`
	Agents     []Agent     `json:"agents" jsonschema:"agentes homologados"`
	Features   []Feature   `json:"features" jsonschema:"recursos da plataforma, se estão ligados aqui e quem liga os que não estão"`
	Rules      []Rule      `json:"rules" jsonschema:"regras que limitam um fluxo"`
	Missing    []Missing   `json:"missing" jsonschema:"o que falta para trabalhar no repositório desta sandbox, em ordem"`
	Notes      []string    `json:"notes,omitempty" jsonschema:"o que não veio nesta resposta"`
}

// Step é quem faz uma mudança e onde.
type Step struct {
	Who string `json:"who" jsonschema:"quem pode mudar"`
	// Person diz se a pessoa desta sandbox é uma delas.
	Person bool   `json:"personCan" jsonschema:"se a pessoa desta sandbox pode"`
	Screen string `json:"screen,omitempty" jsonschema:"endereço da tela"`
}

// Repository é o repositório da sandbox.
type Repository struct {
	URL     string `json:"url"`
	Ready   bool   `json:"ready" jsonschema:"se há uma conta de código que o alcança e as regras o deixam"`
	Problem string `json:"problem,omitempty"`
}

// Account é uma conta de código.
type Account struct {
	Server string `json:"server"`
	Kind   string `json:"kind" jsonschema:"gitlab ou github"`
	Auth   string `json:"auth" jsonschema:"token (colado pela pessoa), oauth (autorizada na página do servidor) ou installation (App instalado)"`
	// Team é o time dono dela; vazio, é da pessoa.
	Team         string `json:"team,omitempty"`
	Repositories string `json:"repositories" jsonschema:"em que repositórios a plataforma pode usá-la"`
	Working      bool   `json:"working"`
	Problem      string `json:"problem,omitempty"`
	Screen       string `json:"screen,omitempty" jsonschema:"endereço da tela"`
}

// Team é um time da pessoa.
type Team struct {
	Name string `json:"name"`
	Role string `json:"role" jsonschema:"papel da pessoa nele: maintainer ou member"`
	// Hidden diz que o time não deixa o agente ver o que é dele.
	Hidden bool   `json:"hidden,omitempty" jsonschema:"o time não deixa mostrar o que é dele"`
	Screen string `json:"screen,omitempty" jsonschema:"endereço da tela"`
}

// Trigger é um gatilho.
type Trigger struct {
	Name       string `json:"name,omitempty"`
	Source     string `json:"source" jsonschema:"gitlab, github ou a ferramenta que envia os eventos"`
	Repository string `json:"repository,omitempty"`
	Event      string `json:"event" jsonschema:"o que aciona o agente"`
	Mine       bool   `json:"mine" jsonschema:"se é da pessoa desta sandbox; senão, é de um colega de time"`
	Team       string `json:"team,omitempty"`
	Board      bool   `json:"board" jsonschema:"se acompanha um quadro"`
	Review     bool   `json:"review" jsonschema:"se o revisor de código está ligado"`
	FixCI      bool   `json:"fixCI" jsonschema:"se corrige o CI"`
	// Received diz se algum evento já chegou: sem nenhum, falta o webhook do outro lado.
	Received bool   `json:"received" jsonschema:"se algum evento já chegou; sem nenhum, confira o webhook do repositório ou da ferramenta"`
	Stopped  string `json:"stopped,omitempty" jsonschema:"por que está parado"`
	Screen   string `json:"screen,omitempty" jsonschema:"endereço da tela"`
}

// Schedule é uma tarefa agendada.
type Schedule struct {
	Name       string     `json:"name"`
	Repository string     `json:"repository,omitempty"`
	Cron       string     `json:"cron" jsonschema:"minuto, hora, dia, mês e dia da semana, no fuso timeZone"`
	TimeZone   string     `json:"timeZone"`
	Next       *time.Time `json:"next,omitempty"`
	Mine       bool       `json:"mine" jsonschema:"se é da pessoa desta sandbox; senão, é de um colega de time"`
	Team       string     `json:"team,omitempty"`
	Stopped    string     `json:"stopped,omitempty" jsonschema:"por que está parada"`
	Screen     string     `json:"screen,omitempty" jsonschema:"endereço da tela"`
}

// Agent é um agente homologado.
type Agent struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
	Blocked bool   `json:"blocked,omitempty" jsonschema:"se a imagem dele está impedida pelas regras"`
}

// Feature é um recurso da plataforma.
type Feature struct {
	Name string `json:"name"`
	// Offered diz se a instalação o tem; On, se está ligado para a pessoa aqui.
	Offered bool   `json:"offered" jsonschema:"se esta instalação o tem"`
	On      bool   `json:"on" jsonschema:"se vale nesta sandbox e no time dela"`
	Detail  string `json:"detail,omitempty"`
	// Change é quem liga ou desliga.
	Change Step `json:"change"`
}

// Rule é uma regra em vigor.
type Rule struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Change Step   `json:"change"`
}

// Missing é um passo que falta.
type Missing struct {
	What   string `json:"what"`
	Change Step   `json:"change"`
}
