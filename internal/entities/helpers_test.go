package entities

import (
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, utils.Manaus)
}
