package guides

import "remote-agents/internal/controlplane/screens"

// screenOf é a tela de que cada guia fala. Os que tratam só da instalação, como o backup, não têm. A
// tela é a primeira a abrir para configurar o assunto, e o guia a cita como "Configurações → Seção".
var screenOf = map[string]screens.Section{
	"montar-um-fluxo":           screens.Automation,
	"perfis-e-skills":           screens.Profiles,
	"playbooks":                 screens.Profiles,
	"servidores-mcp":            screens.Profiles,
	"repositorios":              screens.Teams,
	"conectar-por-oauth":        screens.Connections,
	"contas-de-time":            screens.Teams,
	"robo-por-github-app":       screens.Teams,
	"variaveis":                 screens.Secrets,
	"trabalhar-pelo-quadro":     screens.Automation,
	"politicas-de-seguranca":    screens.Security,
	"grupos-do-login":           screens.Access,
	"segundo-fator":             screens.Password,
	"contas-pelo-provedor":      screens.Access,
	"login":                     screens.Logins,
	"rede":                      screens.Network,
	"navegador":                 screens.Security,
	"editor":                    screens.Security,
	"editor-no-navegador":       screens.Security,
	"revisor-de-codigo":         screens.Automation,
	"correcao-do-ci":            screens.Automation,
	"tarefas-em-espera":         screens.Automation,
	"autoria-no-git":            screens.Teams,
	"tarefas-divididas":         screens.Security,
	"limpeza-de-imagens":        screens.Security,
	"uso":                       screens.Usage,
	"compartilhar-sessao":       screens.Teams,
	"login-dos-agentes":         screens.AgentLogins,
	"gravar-sessoes":            screens.Recordings,
	"conversa-pelo-chat":        screens.Notifications,
	"auditoria":                 screens.Audit,
	"orcamento":                 screens.Usage,
	"seguranca-blueprints":      screens.Security,
	"manutencao-dos-blueprints": screens.Blueprints,
	"api-tokens":                screens.Tokens,
	"webhooks":                  screens.Webhooks,
}
