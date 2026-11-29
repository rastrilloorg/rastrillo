package roster_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/roster"
)

func untilSnapshot(plan string, until int64) roster.Snapshot {
	snapshot := planSnapshot(plan, 0)
	snapshot.PlanUntil = until
	return snapshot
}

func (fix *fixture) tokenWithUntil(
	t *testing.T, sequence int64, plan string, until int64,
) string {
	t.Helper()
	snapshot := untilSnapshot(plan, until)
	snapshot.Sequence = sequence
	token, err := roster.Sign(fix.key, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// A comp or a paid period can end years from now, so the deadline is not
// held to the clock-skew bound LapsedAt is.
func TestSignVerifyPlanUntilRoundTrip(t *testing.T) {
	fix := newFixture(t)
	until := epoch.AddDate(10, 0, 0).Unix()
	token, err := roster.Sign(fix.key, untilSnapshot("pro", until))
	if err != nil {
		t.Fatal(err)
	}
	got, err := fix.verifier.Verify(token, epoch)
	if err != nil || got.Plan != "pro" || got.PlanUntil != until {
		t.Fatalf("Verify = %q, %d, %v", got.Plan, got.PlanUntil, err)
	}
	if payload := payloadOf(t, token); !strings.Contains(payload,
		`"plan_until":`) {
		t.Errorf("payload %s, want plan_until", payload)
	}
}

func TestPlanUntilRefused(t *testing.T) {
	fix := newFixture(t)
	for _, snapshot := range []roster.Snapshot{
		untilSnapshot("pro", -1),
		untilSnapshot("", epoch.Unix()+60), // a deadline for no plan
	} {
		_, err := roster.Sign(fix.key, snapshot)
		if !errors.Is(err, roster.ErrClaims) {
			t.Errorf("Sign(%q, %d) = %v, want ErrClaims",
				snapshot.Plan, snapshot.PlanUntil, err)
		}
		token := signedRaw(t, fix.key, snapshot)
		_, err = fix.verifier.Verify(token, epoch)
		if !errors.Is(err, roster.ErrClaims) {
			t.Errorf("Verify(%q, %d) = %v, want ErrClaims",
				snapshot.Plan, snapshot.PlanUntil, err)
		}
	}
	// A deadline already past is a root that has not resent yet.
	if _, err := roster.Sign(fix.key, untilSnapshot("pro", 1)); err != nil {
		t.Errorf("Sign(past deadline) = %v", err)
	}
}

func TestReceiverStoresPlanUntil(t *testing.T) {
	fix := newFixture(t)
	calls := 0
	fix.onPlan = func() { calls++ }
	until := epoch.Add(30 * 24 * time.Hour).Unix()
	later := until + 86400
	steps := []struct {
		token string
		want  roster.Plan
		calls int
	}{
		{fix.tokenWithUntil(t, 1, "pro", until),
			roster.Plan{Name: "pro", Until: time.Unix(until, 0)}, 1},
		{fix.tokenWithPlan(t, 2, "pro", 0), // no deadline clears it
			roster.Plan{Name: "pro"}, 2},
		{fix.tokenWithUntil(t, 3, "pro", until),
			roster.Plan{Name: "pro", Until: time.Unix(until, 0)}, 3},
		// A reused sequence keeps the recorded deadline.
		{fix.tokenWithUntil(t, 3, "pro", later),
			roster.Plan{Name: "pro", Until: time.Unix(until, 0)}, 3},
		{fix.tokenWithPlan(t, 3, "pro", 0),
			roster.Plan{Name: "pro", Until: time.Unix(until, 0)}, 3},
		{fix.tokenWithUntil(t, 4, "pro", later),
			roster.Plan{Name: "pro", Until: time.Unix(later, 0)}, 4},
		{fix.tokenWithUntil(t, 5, "pro", later),
			roster.Plan{Name: "pro", Until: time.Unix(later, 0)}, 4},
		{fix.token(t, 6, roster.Active), roster.Plan{}, 5},
	}
	for index, step := range steps {
		if code := fix.post(step.token); code != 204 {
			t.Fatalf("step %d: status = %d", index, code)
		}
		fix.wantPlan(t, step.want)
		if calls != step.calls {
			t.Errorf("step %d: OnPlan ran %d times, want %d",
				index, calls, step.calls)
		}
	}
}

func TestEffectivePlan(t *testing.T) {
	until := epoch.Add(time.Hour)
	earlier := epoch.Add(-24 * time.Hour)
	cases := []struct {
		name string
		plan roster.Plan
		now  time.Time
		want roster.Plan
	}{
		{"before the deadline",
			roster.Plan{Name: "pro", Until: until}, until.Add(-time.Second),
			roster.Plan{Name: "pro", Until: until}},
		{"exactly at the deadline",
			roster.Plan{Name: "pro", Until: until}, until,
			roster.Plan{LapsedAt: until}},
		{"after the deadline",
			roster.Plan{Name: "pro", Until: until}, until.Add(time.Hour),
			roster.Plan{LapsedAt: until}},
		{"an earlier lapse stands",
			roster.Plan{Name: "pro", LapsedAt: earlier, Until: until}, until,
			roster.Plan{LapsedAt: earlier}},
		{"no deadline",
			roster.Plan{Name: "pro", LapsedAt: earlier},
			until.AddDate(5, 0, 0),
			roster.Plan{Name: "pro", LapsedAt: earlier}},
		{"no plan", roster.Plan{}, until, roster.Plan{}},
	}
	for _, test := range cases {
		got := test.plan.Effective(test.now)
		if !samePlan(got, test.want) {
			t.Errorf("%s: Effective = %+v, want %+v", test.name, got,
				test.want)
		}
	}
}
