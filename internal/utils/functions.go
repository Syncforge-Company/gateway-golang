package utils

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"
)

// LocalDate devolve a meia-noite, em Manaus, do dia em que t cai lá.
func LocalDate(t time.Time) time.Time {
	l := t.In(Manaus)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, Manaus)
}

// AddDays move uma data em n dias de calendário (Manaus não tem horário de verão).
func AddDays(d time.Time, n int) time.Time {
	return d.AddDate(0, 0, n)
}

// NextDueDate é o vencimento depois de prev, à meia-noite em Manaus: um mês ou um ano
// depois, no anchorDay, limitado ao último dia de um mês mais curto. A âncora faz uma
// assinatura que começou no dia 31 voltar ao 31.
func NextDueDate(prev time.Time, p Period, anchorDay int) time.Time {
	l := LocalDate(prev)
	year, month := l.Year(), l.Month()
	if p == PeriodYearly {
		year++
	} else {
		month++
		if month > time.December {
			month = time.January
			year++
		}
	}
	day := anchorDay
	if last := daysIn(year, month); day > last {
		day = last
	}
	return time.Date(year, month, day, 0, 0, 0, 0, Manaus)
}

func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// DaysBetween conta dias de calendário em Manaus do dia de from até o dia de to
// (negativo quando to vem antes).
func DaysBetween(from, to time.Time) int {
	a, b := LocalDate(from), LocalDate(to)
	ua := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	ub := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(ub.Sub(ua).Hours() / 24)
}

// NewUUID gera um UUID versão 4 (os ids dos eventos).
func NewUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// IsUUID diz se s tem o formato de um UUID (8-4-4-4-12 dígitos hexadecimais).
func IsUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
	}
	return true
}
