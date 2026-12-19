package signin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/auth"
)

// codeGuessEvery is totp's: how long the account waits for each guess
// past the first five.
const codeGuessEvery = 20 * time.Minute

// A guesser who moves to a fresh client address every window gets
// only the account's budget: a handful at once, then one guess every
// twenty minutes, so a day of trying checks well under the 100
// consecutive misses SP 800-63B 5.2.2 allows.
func TestCodeGuessesAgainstOneAccountAreBoundedOverADay(t *testing.T) {
	test := newRig(t, nil)
	key := test.enrol(ada)
	start := test.clock.now
	checked := 0
	for window := range 96 { // one day of 15-minute windows
		test.clock.now = start.Add(time.Duration(window) *
			(missWindow + time.Second))
		ip := fmt.Sprintf("198.51.100.%d", window%250+1)
		for range accountMisses + 1 {
			response := test.postFrom(ip, test.signins.SignInWithCode,
				url.Values{"address": {ada}, "code": {test.wrongCode(key)}})
			if query(t, response).Get("err") == "code" {
				checked++
			}
		}
	}
	if checked > 100 {
		t.Fatalf("%d wrong codes were checked against one account in a "+
			"day, want at most 100", checked)
	}
}

// mailbox is a Mailer that keeps who it sent to.
type mailbox struct {
	lock sync.Mutex
	sent []string
}

func (box *mailbox) Send(_ context.Context, to, _, _ string) error {
	box.lock.Lock()
	defer box.lock.Unlock()
	box.sent = append(box.sent, to)
	return nil
}

// A stranger who spends the account's code budget cannot keep the
// owner out: her emailed link goes out at once, since the link never
// draws on that budget, and her own code works as soon as a guess is
// due, twenty minutes on at most.
func TestAStrangersWrongCodesNeverLockTheOwnerOut(t *testing.T) {
	box := &mailbox{}
	database := schema.Open(t)
	authority := newAuth(t, database, func(config *auth.Config) {
		config.Mailer = box
	})
	moment := &clock{now: time.Now()}
	signins, err := New(baseConfig(t, database, authority, moment))
	if err != nil {
		t.Fatal(err)
	}
	test := &rig{t: t, database: database, auth: authority,
		signins: signins, clock: moment}
	key := test.enrol(ada)
	for attempt := range 50 {
		test.postFrom(fmt.Sprintf("203.0.113.%d", attempt+1),
			signins.SignInWithCode,
			url.Values{"address": {ada}, "code": {"000000"}})
	}
	test.postFrom("192.0.2.10", authority.Begin,
		url.Values{"address": {ada}, "force": {"1"}})
	if strings.Join(box.sent, ",") != ada {
		t.Fatalf("after a stranger's wrong codes the owner's link went "+
			"to %q, want %s", box.sent, ada)
	}
	test.clock.now = test.clock.now.Add(codeGuessEvery)
	response := test.postFrom("192.0.2.10", signins.SignInWithCode,
		url.Values{"address": {ada}, "code": {test.code(key)}})
	if response.Code != http.StatusSeeOther ||
		response.Header().Get("Location") != "/" {
		t.Fatalf("twenty minutes on, the owner's code went to %q",
			response.Header().Get("Location"))
	}
}
