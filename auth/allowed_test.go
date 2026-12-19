package auth

import (
	"context"
	"net/http/httptest"
	"testing"

	rastrillo "amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/apitoken"
	"amadan.net/rastrillo/rastrillo/dbtest"
)

func TestSuspendingSomeoneStopsTheirTokens(t *testing.T) {
	ctx := context.Background()
	fixture := newPeople(t)
	user, err := fixture.auth.EnsureUser(ctx, "ana@example.test")
	if err != nil {
		t.Fatal(err)
	}
	template := dbtest.FromSet(apitoken.Schema)
	t.Cleanup(template.Remove)
	tokens, err := apitoken.New(apitoken.Config{
		DB: template.Open(t), Prefix: "app", Allowed: fixture.auth.Allowed,
	})
	if err != nil {
		t.Fatal(err)
	}
	secret, _, err := tokens.Mint(ctx, user.ID, apitoken.MintInput{
		Agent: "Claude", Access: rastrillo.Write,
	})
	if err != nil {
		t.Fatal(err)
	}
	verifies := func() bool {
		request := httptest.NewRequest("GET", "/api/v1/notes", nil)
		request.Header.Set("Authorization", "Bearer "+secret)
		_, err := tokens.Verify(ctx, request)
		return err == nil
	}
	if err := fixture.auth.SetSuspended(ctx, user.ID, true); err != nil {
		t.Fatal(err)
	}
	if verifies() {
		t.Fatal("a suspended person's token still verifies")
	}
	if err := fixture.auth.SetSuspended(ctx, user.ID, false); err != nil {
		t.Fatal(err)
	}
	if !verifies() {
		t.Fatal("a resumed person's token is still refused")
	}
}

func TestAllowedRefusesSomeoneUnknown(t *testing.T) {
	fixture := newPeople(t)
	for _, subject := range []string{
		"aaaaaaaaaaaaaaaaaaaaaaaaaa", "ana@example.test", "",
	} {
		allowed, err := fixture.auth.Allowed(context.Background(), subject)
		if allowed || err != nil {
			t.Errorf("Allowed(%q) = %v, %v; want false, nil",
				subject, allowed, err)
		}
	}
}

// With a database nothing suspends a person, so there is nothing to
// refuse.
func TestAllowedWithADatabaseAllowsEveryone(t *testing.T) {
	links, _ := newTestAuth(t, nil)
	allowed, err := links.Allowed(context.Background(), "ana@example.test")
	if !allowed || err != nil {
		t.Fatalf("Allowed = %v, %v; want true", allowed, err)
	}
}
