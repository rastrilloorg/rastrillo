// Package sessioncookie knows the names of the session cookies this
// process reads. The root package cannot ask sessions, which imports it,
// and a hub chooses its cookie's name.
package sessioncookie

import (
	"net/http"
	"slices"
	"sync"
)

var (
	mutex sync.RWMutex
	names []string
)

// Read records a name some store reads.
func Read(name string) {
	mutex.Lock()
	defer mutex.Unlock()
	if !slices.Contains(names, name) {
		names = append(names, name)
	}
}

// On is whether request carries one, still signed in or not.
func On(request *http.Request) bool {
	mutex.RLock()
	defer mutex.RUnlock()
	return slices.ContainsFunc(names, func(name string) bool {
		_, err := request.Cookie(name)
		return err == nil
	})
}
