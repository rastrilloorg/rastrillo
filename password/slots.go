package password

import "context"

// hashesAtOnce is how many hashes the process works on at a time. A
// new one takes 19 MiB and a core for as long as it runs, so without a limit a
// burst of sign-ins takes the memory of a small instance.
const hashesAtOnce = 2

// slots holds one value for each hash being worked on.
var slots = make(chan struct{}, hashesAtOnce)

// inSlot runs work once a slot is free, or returns ctx's error without
// running it if ctx ends first.
func inSlot(ctx context.Context, work func()) error {
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-slots }()
	// select picks at random when both are ready.
	if err := ctx.Err(); err != nil {
		return err
	}
	work()
	return nil
}
