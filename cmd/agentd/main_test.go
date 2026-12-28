package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"remote-agents/internal/protocol"
)

// O próprio binário do teste faz as vezes do agentd.
func TestMain(m *testing.M) {
	if os.Getenv("TESTE_COMO_AGENTD") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// É o código de saída que impede o cluster de ligar o agente.
func TestSaidaDaConferenciaDoLogin(t *testing.T) {
	dir := t.TempDir()
	login := `{"claudeAiOauth":{"accessToken":"x","refreshToken":"x","organizationUuid":"aaaaaaaa-0000-4000-8000-000000000001"}}`
	if err := errors.Join(os.Mkdir(filepath.Join(dir, "claude"), 0o700), os.WriteFile(filepath.Join(dir, "claude", ".credentials.json"), []byte(login), 0o600)); err != nil {
		t.Fatal(err)
	}
	for known, want := range map[string]int{
		`{"claude":{}}`: 0,
		`{"claude":{"accounts":["bbbbbbbb-0000-4000-8000-000000000002"],"known":true}}`: protocol.LoginRefusedExit,
		"": 1,
	} {
		cmd := exec.Command(os.Args[0], protocol.CheckLoginsCommand, dir)
		cmd.Env = append(os.Environ(), "TESTE_COMO_AGENTD=1", protocol.KnownLoginsEnv+"="+known)
		if _ = cmd.Run(); cmd.ProcessState.ExitCode() != want {
			t.Errorf("%q: saiu com %d, esperado %d", known, cmd.ProcessState.ExitCode(), want)
		}
	}
}
