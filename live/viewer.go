package live

import (
	"net/http"
	"net/netip"

	"amadan.net/rastrillo/rastrillo/carlos"
	"amadan.net/rastrillo/rastrillo/clientip"
)

// ViewerByAddress is a Config.Viewer that names a viewer by the address
// the request came from, trusting the last hops elements of
// X-Forwarded-For (clientip.From). An IPv6 client is named by its /64,
// the block one subscriber is usually given, or every address in it
// would be a new viewer with a cap of its own. Behind one proxy of your
// own, off CARLOS, use ViewerByAddress(1).
func ViewerByAddress(hops int) func(*http.Request) string {
	return func(request *http.Request) string {
		return addressBlock(clientip.From(request, hops))
	}
}

// defaultViewer trusts the one element the CARLOS edge appends, and
// anywhere else nothing, because there the header is the client's own
// invention.
func defaultViewer() func(*http.Request) string {
	if carlos.Running() {
		return ViewerByAddress(clientip.DefaultHops)
	}
	return ViewerByAddress(0)
}

func addressBlock(address string) string {
	parsed, err := netip.ParseAddr(address)
	if err != nil {
		return address
	}
	parsed = parsed.Unmap().WithZone("")
	if parsed.Is4() {
		return parsed.String()
	}
	block, err := parsed.Prefix(64)
	if err != nil {
		return address
	}
	return block.String()
}
