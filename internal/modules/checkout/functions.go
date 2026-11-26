package checkout

import (
	"net/url"
	"strings"
)

// maskEmail esconde o meio do e-mail: "financeiro@loja.example" → "fi*******@loja.example".
// A tela mostra para o cliente conferir que é ele, sem expor o endereço a quem tiver o link.
func maskEmail(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok {
		return ""
	}
	keep := min(2, len(local)-1)
	if keep < 0 {
		keep = 0
	}
	return local[:keep] + strings.Repeat("*", max(1, len(local)-keep)) + "@" + domain
}

// originOf é a origem (esquema://host) do endereço da tela, a única que o CORS libera.
func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
