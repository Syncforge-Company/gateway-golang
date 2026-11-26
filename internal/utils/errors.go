package utils

import "errors"

var (
	// ErrInvalidTransition is returned when a change is not allowed from the current state.
	ErrInvalidTransition = errors.New("transição inválida")
	// ErrNoTrial is returned when the application's policy has no free trial.
	ErrNoTrial = errors.New("aplicação sem teste grátis")
)
