package utils

import "errors"

// Business errors. The HTTP API turns each one into its answer (internal/server).
var (
	// ErrInvalidTransition is returned when a change is not allowed from the current state.
	ErrInvalidTransition = errors.New("transição inválida")
	// ErrNoTrial is returned when the application's policy has no free trial.
	ErrNoTrial = errors.New("aplicação sem teste grátis")
	// ErrTrialUsed means this document already had a trial in this application.
	ErrTrialUsed = errors.New("documento já usou o teste grátis")

	// ErrCustomerNotFound means no such customer in this application (another
	// application's customer is "not found" too).
	ErrCustomerNotFound = errors.New("cliente não encontrado nesta aplicação")
	// ErrAlreadySubscribed means the customer already has a subscription here.
	ErrAlreadySubscribed = errors.New("cliente já tem assinatura nesta aplicação")
	// ErrAlreadyAutomatic means the subscription already has an authorized Pix Automático.
	ErrAlreadyAutomatic = errors.New("assinatura já está no Pix Automático")

	// ErrUnknownCharge means a bank notice about a charge the gateway never created.
	ErrUnknownCharge = errors.New("cobrança desconhecida")
	// ErrUnknownRecurrence means a bank notice about a recurrence the gateway never created.
	ErrUnknownRecurrence = errors.New("recorrência desconhecida")

	// ErrApplicationNotFound means no application with that slug or id.
	ErrApplicationNotFound = errors.New("aplicação não encontrada")
	// ErrSlugTaken means another application already uses the slug.
	ErrSlugTaken = errors.New("slug já usado por outra aplicação")
)
