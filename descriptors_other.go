//go:build !unix

package rastrillo

import "math"

// descriptors has no limit to read here.
func descriptors() uint64 { return math.MaxUint64 }
