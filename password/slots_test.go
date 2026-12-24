package password

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

// busy makes slots of its own, as synctest needs, and fills them. The
// process's own must have room for two, whatever these have.
func busy(t *testing.T) {
	t.Helper()
	if cap(slots) != 2 {
		t.Fatalf("%d hashes may run at a time, want 2", cap(slots))
	}
	shared := slots
	slots = make(chan struct{}, hashesAtOnce)
	t.Cleanup(func() { slots = shared })
	for range hashesAtOnce {
		slots <- struct{}{}
	}
}

func TestAThirdHashWaitsForOneOfTwo(t *testing.T) {
	stored, err := Hash("s3cretpw")
	if err != nil {
		t.Fatal(err)
	}
	for name, work := range map[string]func(){
		"Hash":   func() { _, _ = Hash("s3cretpw") },
		"Verify": func() { Verify(stored, "s3cretpw") },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				busy(t)
				done := make(chan struct{})
				go func() {
					work()
					close(done)
				}()
				synctest.Wait()
				select {
				case <-done:
					t.Fatalf("%s ran while %d others were running",
						name, hashesAtOnce)
				default:
				}
				<-slots
				<-done
			})
		})
	}
}

func TestSomeoneWhoLeavesStopsWaitingToBeHashed(t *testing.T) {
	stored, err := Hash("s3cretpw")
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		busy(t)
		ctx, leave := context.WithCancel(t.Context())
		answers := make(chan error, 2)
		go func() {
			_, err := HashContext(ctx, "s3cretpw")
			answers <- err
		}()
		go func() {
			_, err := VerifyContext(ctx, stored, "s3cretpw")
			answers <- err
		}()
		synctest.Wait()
		leave()
		for range 2 {
			if err := <-answers; !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v after the client left, want "+
					"context.Canceled", err)
			}
		}
	})
}
