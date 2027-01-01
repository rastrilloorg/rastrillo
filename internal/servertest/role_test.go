package servertest_test

import (
	"os"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/dialect"
	"amadan.net/rastrillo/rastrillo/internal/servertest"
)

// hack/databases.sh names the server it runs a command beside. With
// another in the environment, the role would pass on the wrong one.
func TestTheServerIsTheOneTheRoleNames(t *testing.T) {
	role := os.Getenv("RASTRILLO_TEST_SERVER")
	if role == "" {
		t.Skip("not in a database role")
	}
	kind, version, _ := strings.Cut(role, "-")
	if got := servertest.Server().String(); got != kind {
		t.Fatalf("the tests use %s, want %s", got, role)
	}
	query := `SELECT VERSION()`
	if servertest.Server() == dialect.Postgres {
		query = `SHOW server_version`
	}
	var got string
	err := servertest.Open(t).QueryRow(query).Scan(&got)
	if err != nil || !strings.HasPrefix(got, version+".") {
		t.Errorf("the server is %q, %v, want %s", got, err, role)
	}
}
