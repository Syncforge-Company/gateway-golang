package utils

import "errors"

// Erros de negócio. A API HTTP transforma cada um na sua resposta (internal/server).
var (
	// ErrInvalidTransition é devolvido quando uma mudança não é permitida no estado atual.
	ErrInvalidTransition = errors.New("transição inválida")
	// ErrNoTrial é devolvido quando a política da aplicação não tem teste grátis.
	ErrNoTrial = errors.New("aplicação sem teste grátis")
	// ErrTrialUsed quer dizer que este documento já usou o teste nesta aplicação.
	ErrTrialUsed = errors.New("documento já usou o teste grátis")

	// ErrCustomerNotFound quer dizer que o cliente não existe nesta aplicação (o cliente
	// de outra aplicação também é "não encontrado").
	ErrCustomerNotFound = errors.New("cliente não encontrado nesta aplicação")
	// ErrAlreadySubscribed quer dizer que o cliente já tem assinatura aqui.
	ErrAlreadySubscribed = errors.New("cliente já tem assinatura nesta aplicação")
	// ErrAlreadyAutomatic quer dizer que a assinatura já tem um Pix Automático autorizado.
	ErrAlreadyAutomatic = errors.New("assinatura já está no Pix Automático")

	// ErrUnknownCharge é um aviso do banco sobre uma cobrança que o gateway nunca criou.
	ErrUnknownCharge = errors.New("cobrança desconhecida")
	// ErrUnknownRecurrence é um aviso do banco sobre uma recorrência que o gateway nunca criou.
	ErrUnknownRecurrence = errors.New("recorrência desconhecida")

	// ErrApplicationNotFound quer dizer que não há aplicação com esse slug ou id.
	ErrApplicationNotFound = errors.New("aplicação não encontrada")
	// ErrSlugTaken quer dizer que outra aplicação já usa o slug.
	ErrSlugTaken = errors.New("slug já usado por outra aplicação")

	// ErrCheckoutNotFound quer dizer que não há sessão de checkout com esse id.
	ErrCheckoutNotFound = errors.New("checkout não encontrado")
	// ErrCheckoutExpired quer dizer que a sessão venceu sem forma de pagamento escolhida.
	ErrCheckoutExpired = errors.New("checkout expirado")
	// ErrMethodNotOffered quer dizer que a sessão não oferece essa forma de pagamento.
	ErrMethodNotOffered = errors.New("forma de pagamento não oferecida neste checkout")
	// ErrInvalidReturnURL quer dizer que a URL de volta não está no domínio do painel da aplicação.
	ErrInvalidReturnURL = errors.New("URL de volta fora do domínio da aplicação")
	// ErrAddressRequired quer dizer que o boleto foi pedido sem o endereço do cliente.
	ErrAddressRequired = errors.New("o boleto precisa do endereço do cliente")
	// ErrBoletoNotFound quer dizer que não há boleto (de uma fatura do gateway) com esse id.
	ErrBoletoNotFound = errors.New("boleto não encontrado")
)
