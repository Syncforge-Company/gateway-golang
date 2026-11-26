package utils

import (
	"time"
	_ "time/tzdata" // embute o banco de fusos horários: não depende do que o host tem
)

// Manaus é o fuso horário de todo vencimento.
var Manaus = mustLoad("America/Manaus")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// Regras do Pix Automático do regulamento do Banco Central, como eram conhecidas quando
// isto foi escrito. A conferir com o guia e a documentação do Inter na fase 3:
// https://www.bcb.gov.br/content/estabilidadefinanceira/pix/automatico/guia_pix_automatico.pdf
const (
	AutoLeadMinDays     = 2  // a cobrança precisa chegar ao banco pelo menos 2 dias antes do vencimento
	AutoLeadMaxDays     = 10 // e no máximo 10 dias antes
	AutoMaxRetries      = 3  // novas tentativas depois de um débito que falhou
	AutoRetryWindowDays = 7  // todas dentro de 7 dias depois do vencimento
)

// Escolhas da especificação (não do regulamento).
const (
	AutoAuthorizationValidDays    = 7 // validade do QR de autorização no banco simulado
	AutoAuthorizeOnlyMinTrialDays = 3 // com menos dias de teste pela frente, o QR também paga o primeiro período
)
