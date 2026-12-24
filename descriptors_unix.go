//go:build unix

package rastrillo

import (
	"math"
	"syscall"
)

// descriptors is how many files and connections this process may have
// open. Go has raised the soft limit to the hard one by now.
func descriptors() uint64 {
	var limit syscall.Rlimit
	err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit)
	if err != nil {
		return math.MaxUint64
	}
	return uint64(limit.Cur)
}
