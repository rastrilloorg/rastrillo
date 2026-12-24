//go:build !unix

package connlimit

import "math"

// descriptors has no limit to read here.
func descriptors() uint64 { return math.MaxUint64 }
