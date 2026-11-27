// O pacote provider escolhe o banco pela configuração (GATEWAY_BANK), para os programas
// não precisarem saber qual é.
package provider

import (
	"fmt"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
)

// Remote monta o banco dos processos que não são a api (o worker): o banco simulado vive
// na api e é alcançado por HTTP; o Inter é chamado direto, com o próprio token.
func Remote(cfg config.Config) (bank.Provider, error) {
	switch cfg.BankProvider {
	case "simulated":
		return &simulated.Client{BaseURL: cfg.SimBankURL}, nil
	case "inter":
		return inter.New(cfg.Inter, cfg.PublicURL)
	default:
		return nil, fmt.Errorf("GATEWAY_BANK=%q não existe (use simulated ou inter)", cfg.BankProvider)
	}
}
