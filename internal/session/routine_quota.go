package session

import (
	"time"
)

// routineWindowBounds returns a half-open UTC calendar period. Anchor months
// at day one before advancing, so short months cannot skip a boundary.
func routineWindowBounds(period string, ms int64) (int64, int64, error) {
	t := time.UnixMilli(ms).UTC()
	day := t.Truncate(24 * time.Hour)
	switch period {
	case "daily":
		return day.UnixMilli(), day.AddDate(0, 0, 1).UnixMilli(), nil
	case "weekly":
		monday := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
		return monday.UnixMilli(), monday.AddDate(0, 0, 7).UnixMilli(), nil
	case "monthly":
		first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		return first.UnixMilli(), first.AddDate(0, 1, 0).UnixMilli(), nil
	default:
		return 0, 0, ErrInvalid
	}
}
