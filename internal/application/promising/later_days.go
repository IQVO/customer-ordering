package promising

// LaterDay is one later local day delivery-promise offers to move a delivery
// to (its ADR 0037).
type LaterDay struct {
	DeliveryDay string // YYYY-MM-DD in TimeZone
	WindowStart string // RFC 3339 UTC
	WindowEnd   string // RFC 3339 UTC
	TimeZone    string
}
