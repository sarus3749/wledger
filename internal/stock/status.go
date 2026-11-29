package stock

// Stock status labels shared by every screen that colours a stock level.
const (
	StatusOK       = "ok"
	StatusLow      = "low"
	StatusCritical = "critical"
)

// Status classifies a quantity against a part's own levels.
//
// critical is the part's "critical stock" level and low its "reorder" level, both
// stored on the part. A level of 0 keeps the historical default: with no critical
// level set, a part is critical only when it is out of stock, and with no low level
// set it never reports "low".
func Status(qty, low, critical int64) string {
	if qty <= critical {
		return StatusCritical
	}
	if low > 0 && qty <= low {
		return StatusLow
	}
	return StatusOK
}
