package protocol

const (
	// LoginsCommand é o comando do agentd que diz de que conta é cada login guardado numa pasta.
	// A plataforma o roda num container só dela: o que uma sandbox diria não vale.
	LoginsCommand = "logins"
	// EraseLoginCommand apaga da pasta o login de um agente, se ele ainda é da conta dita.
	EraseLoginCommand = "erase-login"
	// OtherLoginExit é o código de saída de EraseLoginCommand quando a conta já é outra.
	OtherLoginExit = 3
	// LoginNotOwnedExit é o de quando o que há no lugar do login é de outro usuário do sistema.
	LoginNotOwnedExit = 4
	// CheckLoginsCommand é LoginsCommand que também decide, com as contas de KnownLoginsEnv. Roda
	// no pod da sandbox, antes do agente, com a imagem da plataforma.
	CheckLoginsCommand = "check-logins"
	// KnownLoginsEnv traz as contas aceitas, em JSON (agentlogin.Trusts).
	KnownLoginsEnv = "AGENTD_KNOWN_LOGINS"
	// LoginRefusedExit é o de CheckLoginsCommand quando há um login que não está entre elas. A
	// lista do que foi lido sai do mesmo jeito.
	LoginRefusedExit = 5
)

// SavedLogin é o login de um agente no volume da pessoa. Nunca traz token nem senha.
type SavedLogin struct {
	Agent string `json:"agent"`
	// Account é o id da conta; vazio, há um login e não dá para dizer de quem é.
	Account string `json:"account,omitempty"`
	// Odd diz que no lugar do login há o que nenhum client grava: um link, um FIFO, um arquivo
	// grande demais ou sem permissão de leitura. Não é um login que se possa aceitar.
	Odd bool `json:"odd,omitempty"`
}
