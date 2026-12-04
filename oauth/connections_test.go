package oauth_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	rastrillo "amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/oauth"
)

func TestConnectionsListAndEnd(t *testing.T) {
	ctx := context.Background()
	tf := newTokenFlow(t)
	first := tf.connect("write")
	tf.now = tf.now.Add(time.Minute)
	second := tf.connect("read")

	cs, err := tf.srv.Connections(ctx, "ana")
	if err != nil || len(cs) != 2 || cs[0].Access != rastrillo.Read ||
		cs[1].Access != rastrillo.Write {
		t.Fatalf("Connections = %+v, %v; want newest first", cs, err)
	}
	if others, err := tf.srv.Connections(ctx, "bob"); err != nil ||
		len(others) != 0 {
		t.Fatalf("bob's connections %+v, %v", others, err)
	}

	if err := tf.srv.End(ctx, "ana", cs[1].ID); err != nil {
		t.Fatal(err)
	}
	tf.dead(first.AccessToken)
	tf.refusedWith(tf.token(refreshForm(first.RefreshToken)),
		http.StatusBadRequest, "invalid_grant")
	tf.works(second.AccessToken)
	left, err := tf.srv.Connections(ctx, "ana")
	if err != nil || len(left) != 1 || left[0].ID != cs[0].ID {
		t.Fatalf("after End: %+v, %v", left, err)
	}
	if err := tf.srv.End(ctx, "ana", cs[1].ID); err != nil {
		t.Errorf("ending twice: %v", err)
	}
}

func TestEndOthersRefused(t *testing.T) {
	ctx := context.Background()
	tf := newTokenFlow(t)
	tokens := tf.connect("write")
	id := tf.connections()[0].ID
	for _, tt := range []struct{ subject, id string }{
		{"bob", id}, {"ana", "missing"}, {"", id},
	} {
		err := tf.srv.End(ctx, tt.subject, tt.id)
		if !errors.Is(err, oauth.ErrNotFound) {
			t.Errorf("End(%q, %q) = %v, want ErrNotFound",
				tt.subject, tt.id, err)
		}
	}
	tf.works(tokens.AccessToken)
	tf.issued(tf.token(refreshForm(tokens.RefreshToken)))
}

func TestRevokingAllTokensEndsTheConnections(t *testing.T) {
	ctx := context.Background()
	tf := newTokenFlow(t)
	tf.nameClient("Claude Code")
	first := tf.connect("write")
	if _, err := tf.tokens.RevokeAll(ctx, "ana"); err != nil {
		t.Fatal(err)
	}
	tf.dead(first.AccessToken)
	if got := tf.token(refreshForm(first.RefreshToken)); got.Code ==
		http.StatusOK {
		t.Fatal("after Revoke all, the connection's refresh token " +
			"minted a new access token")
	}
	if left := tf.connections(); len(left) != 0 {
		t.Fatalf("after Revoke all, %d connections are live", len(left))
	}
}

func TestRevokingAnAgentEndsOnlyItsConnections(t *testing.T) {
	ctx := context.Background()
	tf := newTokenFlow(t)
	tf.nameClient("Claude Code")
	claude := tf.connect("write")
	tf.nameClient("Codex")
	codex := tf.connect("write")
	if _, err := tf.tokens.RevokeAgent(ctx, "ana", "Claude Code"); err != nil {
		t.Fatal(err)
	}
	tf.refusedWith(tf.token(refreshForm(claude.RefreshToken)),
		http.StatusBadRequest, "invalid_grant")
	tf.works(codex.AccessToken)
	tf.issued(tf.token(refreshForm(codex.RefreshToken)))
}

// A connection exists from the approval on, before its first token, so
// revoking must end it from the connection store, not from the tokens.
func TestRevokingAllEndsAConnectionAwaitingItsFirstToken(t *testing.T) {
	tf := newTokenFlow(t)
	tf.nameClient("Claude Code")
	code := tf.approve("write")
	if _, err := tf.tokens.RevokeAll(context.Background(), "ana"); err != nil {
		t.Fatal(err)
	}
	tf.refusedWith(tf.token(exchangeForm(code)),
		http.StatusBadRequest, "invalid_grant")
}

// failingEnd fails to end the first connection asked of it.
type failingEnd struct {
	oauth.Store
	failed bool
}

func (store *failingEnd) EndConnection(
	ctx context.Context, id string, at time.Time,
) error {
	if !store.failed {
		store.failed = true
		return errors.New("disk on fire")
	}
	return store.Store.EndConnection(ctx, id, at)
}

func TestRevokingGoesOnPastAConnectionItCannotEnd(t *testing.T) {
	tf := newTokenFlow(t, func(config *oauth.Config) {
		config.Store = &failingEnd{Store: config.Store}
	})
	tf.connect("write")
	tf.now = tf.now.Add(time.Minute)
	tf.connect("read")
	_, err := tf.tokens.RevokeAll(context.Background(), "ana")
	if err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("RevokeAll = %v, want the failure reported", err)
	}
	if left := tf.connections(); len(left) != 1 {
		t.Fatalf("%d connections live after one failed to end; want "+
			"the other ended", len(left))
	}
}

func TestConnectedAgentsNamesEachOnce(t *testing.T) {
	tf := newTokenFlow(t)
	tf.nameClient("Claude Code")
	tf.connect("write")
	tf.connect("read")
	agents, err := tf.srv.ConnectedAgents(context.Background(), "ana")
	if err != nil || !slices.Equal(agents, []string{"Claude Code"}) {
		t.Fatalf("ConnectedAgents = %v, %v", agents, err)
	}
}
