// Package docs leva os guias desta pasta dentro do binário do control plane, na versão dele.
// Um guia novo em operations/ entra sozinho; sem os guias, o build falha.
package docs

import "embed"

// Files são os guias de uso e o README, que é o índice deles. Decisões, arquitetura e testes
// ficam de fora.
//
//go:embed README.md operations/*.md development/api-tokens.md development/webhooks.md
var Files embed.FS
