// Package seed turns a name into a deterministic stream of numbers,
// so a picture drawn from an app's name is the same on every run,
// machine and Go release.
package seed

import "hash/fnv"

// Rand is SplitMix64 seeded with FNV-1a of a name: a few lines, no
// allocation, and a good spread from a 64-bit hash, all a picture
// needs. Not math/rand, whose generators are not promised to stay the
// same across Go releases, which would redraw every app on an upgrade.
type Rand struct{ state uint64 }

// New seeds a Rand from FNV-1a of name.
func New(name string) *Rand {
	hash := fnv.New64a()
	hash.Write([]byte(name))
	return &Rand{state: hash.Sum64()}
}

// Next is the next 64 bits of the stream.
func (rng *Rand) Next() uint64 {
	rng.state += 0x9e3779b97f4a7c15
	mixed := rng.state
	mixed = (mixed ^ (mixed >> 30)) * 0xbf58476d1ce4e5b9
	mixed = (mixed ^ (mixed >> 27)) * 0x94d049bb133111eb
	return mixed ^ (mixed >> 31)
}

// Between is uniform over [lo, hi].
func (rng *Rand) Between(lo, hi int) int {
	return lo + int(rng.Next()%uint64(hi-lo+1))
}
