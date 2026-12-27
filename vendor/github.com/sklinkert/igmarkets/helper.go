package igmarkets

import (
	"fmt"
	"time"
)

func timeZoneOffset2Location(offsetHours int) *time.Location {
	return time.FixedZone(fmt.Sprintf("UTC%+d", offsetHours), offsetHours*60*60)
}
