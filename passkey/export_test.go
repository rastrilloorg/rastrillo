package passkey

import "time"

// ErrSpent is why a discover challenge is refused the second time.
var ErrSpent = errSpent

// SetNow gives handlers another clock for the discover pair.
func SetNow(handlers *Handlers, now func() time.Time) {
	handlers.now = now
}

// Sealed is the challenge that DiscoverBegin would make of its parts.
func Sealed(key, nonce []byte, expires time.Time) []byte {
	return seal(key, nonce, expires)
}
