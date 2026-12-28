// Package screens sabe o endereço de cada tela das Configurações, para quem precisa mandar a
// pessoa à tela certa. As seções são as de web/src/features/settings/sections.ts.
package screens

import "strings"

// Section é uma seção das Configurações.
type Section string

// As seções a que a plataforma leva alguém.
const (
	Connections   Section = "connections"
	Secrets       Section = "secrets"
	AgentLogins   Section = "agent-logins"
	Recordings    Section = "recordings"
	Notifications Section = "notifications"
	Tokens        Section = "tokens"
	Logins        Section = "logins"
	Password      Section = "password"
	Blueprints    Section = "blueprints"
	Profiles      Section = "profiles"
	Automation    Section = "automation"
	Webhooks      Section = "webhooks"
	Access        Section = "access"
	Teams         Section = "teams"
	Security      Section = "security"
	Chat          Section = "chat"
	Agents        Section = "agents"
	Limits        Section = "limits"
	Network       Section = "network"
	Audit         Section = "audit"
	Usage         Section = "usage"
)

// All são todas elas.
func All() []Section {
	return []Section{
		Connections, Secrets, AgentLogins, Recordings, Notifications, Tokens, Logins, Password, Blueprints, Profiles,
		Automation, Webhooks, Access, Teams, Security, Chat, Agents, Limits, Network, Audit, Usage,
	}
}

// Path é o caminho da seção na interface.
const Path = "#/configuracoes/"

// Links monta os endereços a partir do público da instalação.
type Links struct{ PublicURL string }

// To é o endereço da seção; vazio, sem seção ou sem endereço público.
func (l Links) To(s Section) string {
	if s == "" || l.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(l.PublicURL, "/") + "/" + Path + string(s)
}
