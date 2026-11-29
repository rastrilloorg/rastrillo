package roster_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/roster"
	json "github.com/go-json-experiment/json"
)

func planSnapshot(plan string, lapsedAt int64) roster.Snapshot {
	snapshot := originSnapshot("")
	snapshot.Plan, snapshot.LapsedAt = plan, lapsedAt
	return snapshot
}

func (fix *fixture) tokenWithPlan(
	t *testing.T, sequence int64, plan string, lapsedAt int64,
) string {
	t.Helper()
	snapshot := planSnapshot(plan, lapsedAt)
	snapshot.Sequence = sequence
	token, err := roster.Sign(fix.key, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func payloadOf(t *testing.T, token string) string {
	t.Helper()
	encoded, _, _ := strings.Cut(token, ".")
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// samePlan compares instants, since a time.Time's location is not part of
// what the receiver stores.
func samePlan(got, want roster.Plan) bool {
	return got.Name == want.Name && got.LapsedAt.Equal(want.LapsedAt) &&
		got.Until.Equal(want.Until)
}

func TestSignVerifyPlanRoundTrip(t *testing.T) {
	fix := newFixture(t)
	lapsed := epoch.Unix() - 86400
	token, err := roster.Sign(fix.key, planSnapshot("pro", lapsed))
	if err != nil {
		t.Fatal(err)
	}
	got, err := fix.verifier.Verify(token, epoch)
	if err != nil || got.Plan != "pro" || got.LapsedAt != lapsed {
		t.Fatalf("Verify = %q, %d, %v", got.Plan, got.LapsedAt, err)
	}
	payload := payloadOf(t, token)
	if !strings.Contains(payload, `"plan":"pro"`) ||
		!strings.Contains(payload, `"lapsed_at":`) {
		t.Errorf("payload %s, want plan and lapsed_at", payload)
	}
}

func TestPlanLeftOutWhenEmpty(t *testing.T) {
	// The golden vector predates both fields, so its bytes are what an
	// older receiver, which refuses a field it does not know, accepts.
	vector := loadGolden(t)
	got, err := json.Marshal(vector.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if want := payloadOf(t, vector.Token); string(got) != want {
		t.Errorf("signed bytes changed:\n got %s\nwant %s", got, want)
	}
	fix := newFixture(t)
	token, err := roster.Sign(fix.key, planSnapshot("", 0))
	if err != nil {
		t.Fatal(err)
	}
	payload := payloadOf(t, token)
	if strings.Contains(payload, `"plan"`) ||
		strings.Contains(payload, `"lapsed_at"`) ||
		strings.Contains(payload, `"plan_until"`) {
		t.Errorf("payload %s carries an empty plan", payload)
	}
}

func TestPlanNameRefused(t *testing.T) {
	fix := newFixture(t)
	for _, plan := range []string{
		"Pro", strings.Repeat("a", 65), "-pro", "pro-", "pro plan",
		"pro_1", "pró", " pro",
	} {
		_, err := roster.Sign(fix.key, planSnapshot(plan, 0))
		if !errors.Is(err, roster.ErrClaims) {
			t.Errorf("Sign(%q) = %v, want ErrClaims", plan, err)
		}
		token := signedRaw(t, fix.key, planSnapshot(plan, 0))
		_, err = fix.verifier.Verify(token, epoch)
		if !errors.Is(err, roster.ErrClaims) {
			t.Errorf("Verify(%q) = %v, want ErrClaims", plan, err)
		}
	}
	for _, plan := range []string{
		"free", "pro-2", "9", "a-b-c", strings.Repeat("a", 64),
	} {
		token, err := roster.Sign(fix.key, planSnapshot(plan, 0))
		if err != nil {
			t.Errorf("Sign(%q) = %v", plan, err)
			continue
		}
		if _, err := fix.verifier.Verify(token, epoch); err != nil {
			t.Errorf("Verify(%q) = %v", plan, err)
		}
	}
}

func TestLapsedAtRefused(t *testing.T) {
	fix := newFixture(t)
	issued := planSnapshot("free", 0).IssuedAt
	for _, lapsed := range []int64{-1, issued + 301} {
		_, err := roster.Sign(fix.key, planSnapshot("free", lapsed))
		if !errors.Is(err, roster.ErrClaims) {
			t.Errorf("Sign(lapsed %d) = %v, want ErrClaims", lapsed, err)
		}
		token := signedRaw(t, fix.key, planSnapshot("free", lapsed))
		_, err = fix.verifier.Verify(token, epoch)
		if !errors.Is(err, roster.ErrClaims) {
			t.Errorf("Verify(lapsed %d) = %v, want ErrClaims", lapsed, err)
		}
	}
	// A root's clock a little ahead of the instance's is not a forgery.
	for _, lapsed := range []int64{1, issued, issued + 300} {
		token, err := roster.Sign(fix.key, planSnapshot("free", lapsed))
		if err != nil {
			t.Errorf("Sign(lapsed %d) = %v", lapsed, err)
			continue
		}
		if _, err := fix.verifier.Verify(token, epoch); err != nil {
			t.Errorf("Verify(lapsed %d) = %v", lapsed, err)
		}
	}
}

func (fix *fixture) wantPlan(t *testing.T, want roster.Plan) {
	t.Helper()
	ctx := context.Background()
	got, err := fix.receiver.Plan(ctx)
	if err != nil || !samePlan(got, want) {
		t.Errorf("Plan = %+v, %v, want %+v", got, err, want)
	}
	got, err = roster.StoredPlan(ctx, fix.db)
	if err != nil || !samePlan(got, want) {
		t.Errorf("StoredPlan = %+v, %v, want %+v", got, err, want)
	}
}

func TestReceiverStoresPlan(t *testing.T) {
	fix := newFixture(t)
	fix.wantPlan(t, roster.Plan{})
	if code := fix.post(fix.tokenWithPlan(t, 1, "pro", 0)); code != 204 {
		t.Fatalf("status = %d", code)
	}
	fix.wantPlan(t, roster.Plan{Name: "pro"})
	lapsed := epoch.Unix() - 3600
	if code := fix.post(fix.tokenWithPlan(t, 2, "free", lapsed)); code != 204 {
		t.Fatalf("status = %d", code)
	}
	fix.wantPlan(t, roster.Plan{Name: "free", LapsedAt: time.Unix(lapsed, 0)})
}

func TestSnapshotWithoutPlanClearsIt(t *testing.T) {
	fix := newFixture(t)
	lapsed := epoch.Unix() - 3600
	if code := fix.post(fix.tokenWithPlan(t, 1, "free", lapsed)); code != 204 {
		t.Fatalf("status = %d", code)
	}
	// An older root sends neither field: that reads as no plan at all.
	if code := fix.post(fix.token(t, 2, roster.Active)); code != 204 {
		t.Fatalf("status = %d", code)
	}
	fix.wantPlan(t, roster.Plan{})
}

func TestOlderSnapshotKeepsPlan(t *testing.T) {
	fix := newFixture(t)
	if code := fix.post(fix.tokenWithPlan(t, 2, "pro", 0)); code != 204 {
		t.Fatalf("status = %d", code)
	}
	older := fix.tokenWithPlan(t, 1, "free", epoch.Unix())
	if code := fix.post(older); code != 409 {
		t.Fatalf("older status = %d, want 409", code)
	}
	// The 409 repairs from the recorded snapshot, which must hold the plan.
	fix.wantPlan(t, roster.Plan{Name: "pro"})
	if code := fix.post(fix.tokenWithPlan(t, 2, "pro", 0)); code != 204 {
		t.Fatalf("replay status = %d", code)
	}
	fix.wantPlan(t, roster.Plan{Name: "pro"})
}

func TestOnPlanFiresOnceOnChange(t *testing.T) {
	fix := newFixture(t)
	var seen []roster.Plan
	var answered []int
	var response *httptest.ResponseRecorder
	fix.onPlan = func() {
		plan, err := fix.receiver.Plan(context.Background())
		if err != nil {
			t.Error(err)
		}
		seen = append(seen, plan)
		answered = append(answered, response.Code)
	}
	post := func(token string) int {
		request := httptest.NewRequest(http.MethodPost,
			instanceOrigin+roster.Path, strings.NewReader(token))
		response = httptest.NewRecorder()
		fix.receiver.ServeHTTP(response, request)
		return response.Code
	}
	lapsed := epoch.Unix() - 60
	steps := []struct {
		sequence int64
		plan     string
		lapsed   int64
		status   int
	}{
		{1, "pro", 0, 204},
		{1, "pro", 0, 204}, // the root's retry is not a change
		{2, "pro", 0, 204}, // nor is a later snapshot on the same plan
		{3, "free", lapsed, 204},
		{1, "", 0, 409}, // an older snapshot changes nothing
		{4, "free", 0, 204},
	}
	for _, step := range steps {
		token := fix.tokenWithPlan(t, step.sequence, step.plan, step.lapsed)
		if code := post(token); code != step.status {
			t.Fatalf("seq %d: status %d, want %d",
				step.sequence, code, step.status)
		}
	}
	want := []roster.Plan{
		{Name: "pro"},
		{Name: "free", LapsedAt: time.Unix(lapsed, 0)},
		{Name: "free"},
	}
	if len(seen) != len(want) {
		t.Fatalf("OnPlan saw %+v, want %+v", seen, want)
	}
	for index := range want {
		if !samePlan(seen[index], want[index]) {
			t.Errorf("call %d saw %+v, want %+v", index, seen[index],
				want[index])
		}
		if answered[index] != 204 {
			t.Errorf("call %d ran before the answer: %d", index,
				answered[index])
		}
	}
}

func TestOnPlanRunsOnlyWhereTheChangeWasApplied(t *testing.T) {
	fix := newFixture(t)
	calls := 0
	fix.onPlan = func() { calls++ }
	other := fix.process(t)
	token := fix.tokenWithPlan(t, 1, "pro", 0)
	if code := fix.post(token); code != 204 {
		t.Fatalf("status = %d", code)
	}
	// The root's retry lands on another process of the same app, which
	// finds the plan already recorded.
	if code := fix.postTo(other, token); code != 204 {
		t.Fatalf("retry status = %d", code)
	}
	if calls != 1 {
		t.Errorf("OnPlan ran %d times across processes, want 1", calls)
	}
}

// A root that reuses a sequence has signed two rosters under one number.
// The first plan recorded stands, so they cannot alternate it, while the
// members still follow the latest, as they always have.
func TestEqualSequenceKeepsPlan(t *testing.T) {
	fix := newFixture(t)
	calls := 0
	fix.onPlan = func() { calls++ }
	if code := fix.post(fix.tokenWithPlan(t, 7, "pro", 0)); code != 204 {
		t.Fatalf("status = %d", code)
	}
	lapsed := epoch.Unix() - 60
	conflicting := []string{
		fix.tokenWithPlan(t, 7, "free", lapsed),
		fix.tokenWithPlan(t, 7, "free", lapsed),
		fix.token(t, 7, roster.Active, editorC), // neither field
	}
	for index, token := range conflicting {
		if code := fix.post(token); code != 204 {
			t.Fatalf("conflict %d: status = %d", index, code)
		}
		fix.wantPlan(t, roster.Plan{Name: "pro"})
	}
	if calls != 1 {
		t.Errorf("OnPlan ran %d times, want 1", calls)
	}
	if _, found := fix.store.members["c"]; !found {
		t.Errorf("store = %v, want the equal sequence's member c",
			fix.store.members)
	}
	if code := fix.post(fix.tokenWithPlan(t, 8, "free", lapsed)); code != 204 {
		t.Fatalf("status = %d", code)
	}
	fix.wantPlan(t, roster.Plan{Name: "free", LapsedAt: time.Unix(lapsed, 0)})
	if calls != 2 {
		t.Errorf("OnPlan ran %d times, want 2", calls)
	}
}

// Neither lock is held while OnPlan runs, so a later apply can finish
// first. Each call only signals, and a reader always gets the plan
// recorded last, whichever call it runs in.
func TestOnPlanOutOfOrderStillReadsTheLatest(t *testing.T) {
	fix := newFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var mutex sync.Mutex
	var seen []string
	calls := 0
	fix.onPlan = func() {
		mutex.Lock()
		calls++
		first := calls == 1
		mutex.Unlock()
		if first {
			close(entered)
			<-release
		}
		plan, err := fix.receiver.Plan(context.Background())
		if err != nil {
			t.Error(err)
		}
		mutex.Lock()
		seen = append(seen, plan.Name)
		mutex.Unlock()
	}
	done := make(chan int)
	go func() { done <- fix.post(fix.tokenWithPlan(t, 1, "pro", 0)) }()
	<-entered
	if code := fix.post(fix.tokenWithPlan(t, 2, "free", 0)); code != 204 {
		t.Fatalf("second status = %d", code)
	}
	close(release)
	if code := <-done; code != 204 {
		t.Fatalf("first status = %d", code)
	}
	if strings.Join(seen, ",") != "free,free" {
		t.Errorf("OnPlan read %v, want free twice", seen)
	}
	fix.wantPlan(t, roster.Plan{Name: "free"})
}

// The types as they stood before Plan and LapsedAt, frozen. Such a
// receiver's Verify reads strictly, so it answers ErrClaims (403) to a
// snapshot carrying a plan, and instances must upgrade before the root
// sends one.
type frozenGrantMember struct {
	Subject string   `json:"sub"`
	Email   string   `json:"email"`
	Name    string   `json:"name"`
	Role    string   `json:"role"`
	Grants  []string `json:"grants,omitempty"`
}

type frozenOriginSnapshot struct {
	Version   int64               `json:"v"`
	Issuer    string              `json:"iss"`
	Audience  string              `json:"aud"`
	KeyID     string              `json:"kid"`
	Sequence  int64               `json:"seq"`
	IssuedAt  int64               `json:"iat"`
	ExpiresAt int64               `json:"exp"`
	State     string              `json:"state"`
	Members   []frozenGrantMember `json:"members"`
	Origin    string              `json:"origin,omitempty"`
}

func TestOldReceiverRefusesPlan(t *testing.T) {
	strict := json.RejectUnknownMembers(true)
	for _, snapshot := range []roster.Snapshot{
		planSnapshot("pro", 0), planSnapshot("", 1),
	} {
		payload, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		var old frozenOriginSnapshot
		if err := json.Unmarshal(payload, &old, strict); err == nil {
			t.Errorf("an older receiver accepts %s", payload)
		}
	}
	plain, err := json.Marshal(planSnapshot("", 0))
	if err != nil {
		t.Fatal(err)
	}
	var old frozenOriginSnapshot
	if err := json.Unmarshal(plain, &old, strict); err != nil {
		t.Errorf("an older receiver refuses a snapshot with no plan: %v", err)
	}
}
