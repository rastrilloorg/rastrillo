package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	rastrillo "amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/api"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/mcp"
	"amadan.net/rastrillo/rastrillo/op"
)

func allow(context.Context, rastrillo.Actor) error { return nil }

// operator is a signed-in person, whom op.Check's default policy lets
// through, so only the outbox's own authorize decides.
func operator() *rastrillo.Ctx {
	return &rastrillo.Ctx{
		Actor: rastrillo.Actor{Subject: "ops", Access: rastrillo.Write},
	}
}

// operations returns box's descriptors by ID.
func operations(
	t *testing.T, box *Box,
	authorize func(context.Context, rastrillo.Actor) error,
) map[string]op.Descriptor {
	t.Helper()
	byID := map[string]op.Descriptor{}
	for _, descriptor := range box.Operations(authorize) {
		byID[descriptor.ID] = descriptor
	}
	return byID
}

func invoke(
	t *testing.T, descriptor op.Descriptor, arguments string,
) (any, error) {
	t.Helper()
	return descriptor.Invoke(context.Background(), operator(),
		json.RawMessage(arguments))
}

// seed writes a row directly and returns its id. Times are Unix seconds.
func seed(
	t *testing.T, database *db.DB, kind, key, state string,
	attempts int, due, created int64,
) int64 {
	t.Helper()
	var lease any
	if state == "sending" {
		lease = due + 60
	}
	_, err := database.Writer().Exec(on(`INSERT INTO rastrillo_outbox
		(kind, [key], owner, payload, state, attempts, due_at, lease_until,
		last_error, created_at) VALUES (?, ?, 'u1', '{"OrderID":1}', ?, ?,
		?, ?, 'earlier', ?)`),
		kind, key, state, attempts, due, lease, created)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	err = database.Writer().QueryRow(on(`SELECT id FROM rastrillo_outbox
		WHERE kind = ? AND [key] = ?`), kind, key).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func listPage(t *testing.T, list op.Descriptor, arguments string) Page {
	t.Helper()
	result, err := invoke(t, list, arguments)
	if err != nil {
		t.Fatalf("list %s: %v", arguments, err)
	}
	page, isPage := result.(Page)
	if !isPage {
		t.Fatalf("list answered %T", result)
	}
	return page
}

func keysOf(page Page) []string {
	keys := []string{}
	for _, entry := range page.Items {
		keys = append(keys, entry.Key)
	}
	return keys
}

func TestOperationsNeedAuthorize(t *testing.T) {
	box, _, _ := newBox(t)
	defer func() {
		if recover() == nil {
			t.Fatal("Operations(nil) did not panic")
		}
	}()
	box.Operations(nil)
}

func TestOperationsRefusedByAuthorize(t *testing.T) {
	box, database, _ := newBox(t)
	rec := &recorder{}
	Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	id := seed(t, database, "receipt", "o1", "failed", 6, 10, 10)
	refuse := func(context.Context, rastrillo.Actor) error {
		return op.Forbidden{Reason: "not an operator"}
	}
	byID := operations(t, box, refuse)
	target := fmt.Sprintf(`{"id":%d}`, id)
	for name, arguments := range map[string]string{
		"outbox.list": `{}`, "outbox.retry": target,
		"outbox.cancel": target,
	} {
		_, err := invoke(t, byID[name], arguments)
		var refused op.Forbidden
		if !errors.As(err, &refused) || refused.Reason != "not an operator" {
			t.Errorf("%s: err = %v, want the Forbidden as is", name, err)
		}
	}
	if row := rowOf(t, database, "o1"); row.State != "failed" ||
		row.Attempts != 6 || len(rec.calls()) != 0 {
		t.Errorf("row = %+v, %d sends; want it untouched", row,
			len(rec.calls()))
	}
}

func TestListOrdersHeldAndFailedFirst(t *testing.T) {
	box, database, _ := newBox(t)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	seed(t, database, "receipt", "queued", "queued", 0, 10, 100)
	seed(t, database, "receipt", "sent", "sent", 1, 10, 300)
	seed(t, database, "receipt", "held", "held", 1, 10, 50)
	seed(t, database, "receipt", "failed", "failed", 6, 10, 200)
	seed(t, database, "receipt", "cancelled", "cancelled", 0, 10, 400)
	list := operations(t, box, allow)["outbox.list"]
	got := keysOf(listPage(t, list, `{}`))
	want := []string{"failed", "held", "cancelled", "sent", "queued"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	got = keysOf(listPage(t, list, `{"state":"sent"}`))
	if !slices.Equal(got, []string{"sent"}) {
		t.Errorf("state=sent lists %v", got)
	}
	_, err := invoke(t, list, `{"state":"lost"}`)
	var invalid op.Invalid
	if !errors.As(err, &invalid) || invalid.Fields["State"] == "" {
		t.Errorf("state=lost: err = %v, want Invalid on State", err)
	}
}

func TestListPagesInOrder(t *testing.T) {
	box, database, _ := newBox(t)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	states := []string{"queued", "held", "sent", "failed"}
	want := map[bool][]string{}
	for index := range 120 {
		state := states[index%len(states)]
		key := fmt.Sprintf("k%03d", index)
		// Pairs share a created_at, so the id breaks the tie.
		seed(t, database, "receipt", key, state, 0, 10, int64(index/2))
		first := state == "held" || state == "failed"
		want[first] = append([]string{key}, want[first]...)
	}
	list := operations(t, box, allow)["outbox.list"]
	var got []string
	after := ""
	for pages := 1; ; pages++ {
		page := listPage(t, list, fmt.Sprintf(`{"after":%q}`, after))
		if len(page.Items) > 50 {
			t.Fatalf("page %d has %d items", pages, len(page.Items))
		}
		got = append(got, keysOf(page)...)
		if page.NextAfter == nil {
			break
		}
		after = *page.NextAfter
	}
	if expected := append(want[true], want[false]...); !slices.Equal(got,
		expected) {
		t.Errorf("paged order = %v\nwant %v", got, expected)
	}
	_, err := invoke(t, list, `{"after":"nonsense"}`)
	var invalid op.Invalid
	if !errors.As(err, &invalid) || invalid.Fields["After"] == "" {
		t.Errorf("a made-up cursor: err = %v, want Invalid on After", err)
	}
}

func TestListMarksUnhandled(t *testing.T) {
	box, database, _ := newBox(t)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	seed(t, database, "receipt", "mine", "queued", 0, 10, 10)
	seed(t, database, "invoice", "theirs", "queued", 0, 10, 20)
	list := operations(t, box, allow)["outbox.list"]
	handled := map[string]bool{}
	for _, entry := range listPage(t, list, `{}`).Items {
		handled[entry.Key] = entry.Handled
	}
	if !handled["mine"] || handled["theirs"] {
		t.Errorf("handled = %v, want only mine", handled)
	}
	got := keysOf(listPage(t, list, `{"kind":"invoice"}`))
	if !slices.Equal(got, []string{"theirs"}) {
		t.Errorf("kind=invoice lists %v", got)
	}
}

func TestListOmitsPayload(t *testing.T) {
	box, database, _ := newBox(t)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	seed(t, database, "receipt", "o1", "held", 1, 10, 10)
	page := listPage(t, operations(t, box, allow)["outbox.list"], `{}`)
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Items) != 1 {
		t.Fatalf("encoded = %s", encoded)
	}
	if _, has := decoded.Items[0]["payload"]; has {
		t.Errorf("encoded item has a payload: %s", encoded)
	}
	if decoded.Items[0]["owner"] != "u1" ||
		decoded.Items[0]["last_error"] != "earlier" {
		t.Errorf("encoded item = %s", encoded)
	}
}

func TestRetrySendsOnce(t *testing.T) {
	box, database, clk := newBox(t)
	rec := &recorder{}
	Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	id := seed(t, database, "receipt", "o1", "failed", 6, 10, 10)
	result, err := invoke(t, operations(t, box, allow)["outbox.retry"],
		fmt.Sprintf(`{"id":%d}`, id))
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := result.(Status); status.State != "sent" ||
		status.ID != id {
		t.Errorf("result = %+v", result)
	}
	if calls := rec.calls(); len(calls) != 1 || calls[0].Attempt != 7 {
		t.Errorf("sends = %+v, want one, attempt 7", calls)
	}
	row := rowOf(t, database, "o1")
	if row.State != "sent" || row.Attempts != 7 ||
		row.Finished != clk.Now().Unix() || row.Lease != 0 {
		t.Errorf("row = %+v", row)
	}
}

func TestRetryFailureNoBackoff(t *testing.T) {
	box, database, clk := newBox(t)
	rec := &recorder{reply: failWith(errors.New("relay down"))}
	Register(box, Kind[order]{Name: "receipt", Send: rec.send,
		Uncertain: Resend})
	retry := operations(t, box, allow)["outbox.retry"]
	id := seed(t, database, "receipt", "o1", "failed", 1, 10, 10)
	result, err := invoke(t, retry, fmt.Sprintf(`{"id":%d}`, id))
	if err != nil {
		t.Fatal(err)
	}
	row := rowOf(t, database, "o1")
	if status, _ := result.(Status); status.State != "failed" ||
		row.State != "failed" || row.Due != 10 || row.Attempts != 2 ||
		row.LastError != "relay down" ||
		row.Finished != clk.Now().Unix() {
		t.Errorf("plain error: result = %+v, row = %+v", result, row)
	}
	rec.reply = failWith(Uncertain(errors.New("connection lost")))
	if _, err := invoke(t, retry, fmt.Sprintf(`{"id":%d}`, id)); err != nil {
		t.Fatal(err)
	}
	if row := rowOf(t, database, "o1"); row.State != "held" ||
		row.Due != 10 || row.Attempts != 3 {
		t.Errorf("uncertain: row = %+v, want held, due unchanged", row)
	}
}

func TestRetryRefusesQueued(t *testing.T) {
	box, database, _ := newBox(t)
	rec := &recorder{}
	Register(box, Kind[order]{Name: "receipt", Send: rec.send})
	retry := operations(t, box, allow)["outbox.retry"]
	for _, state := range []string{"queued", "sending", "sent",
		"cancelled"} {
		id := seed(t, database, "receipt", state, state, 1, 10, 10)
		_, err := invoke(t, retry, fmt.Sprintf(`{"id":%d}`, id))
		var conflict op.Conflict
		if !errors.As(err, &conflict) || conflict.Message !=
			"only held or failed items can be retried" {
			t.Errorf("%s: err = %v", state, err)
		}
	}
	_, err := invoke(t, retry, `{"id":999}`)
	if !errors.As(err, &op.NotFound{}) {
		t.Errorf("unknown id: err = %v, want NotFound", err)
	}
	id := seed(t, database, "invoice", "theirs", "failed", 1, 10, 10)
	_, err = invoke(t, retry, fmt.Sprintf(`{"id":%d}`, id))
	if !errors.As(err, &op.Conflict{}) {
		t.Errorf("unregistered kind: err = %v, want Conflict", err)
	}
	if row := rowOf(t, database, "theirs"); row.State != "failed" ||
		len(rec.calls()) != 0 {
		t.Errorf("row = %+v, %d sends", row, len(rec.calls()))
	}
}

func TestCancelRefusesSending(t *testing.T) {
	box, database, _ := newBox(t)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	cancel := operations(t, box, allow)["outbox.cancel"]
	for _, state := range []string{"sending", "sent"} {
		id := seed(t, database, "receipt", state, state, 1, 10, 10)
		_, err := invoke(t, cancel, fmt.Sprintf(`{"id":%d}`, id))
		if !errors.As(err, &op.Conflict{}) {
			t.Errorf("%s: err = %v, want Conflict", state, err)
		}
		if row := rowOf(t, database, state); row.State != state {
			t.Errorf("%s: row = %+v", state, row)
		}
	}
	_, err := invoke(t, cancel, `{"id":999}`)
	if !errors.As(err, &op.NotFound{}) {
		t.Errorf("unknown id: err = %v, want NotFound", err)
	}
}

func TestCancelHeld(t *testing.T) {
	box, database, clk := newBox(t)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	cancel := operations(t, box, allow)["outbox.cancel"]
	for _, state := range []string{"held", "failed", "queued"} {
		id := seed(t, database, "receipt", state, state, 1, 10, 10)
		target := fmt.Sprintf(`{"id":%d}`, id)
		// The second call finds it cancelled and answers the same.
		for range 2 {
			result, err := invoke(t, cancel, target)
			if status, _ := result.(Status); err != nil ||
				status.State != "cancelled" || status.ID != id {
				t.Errorf("%s: result = %+v, err = %v", state, result, err)
			}
		}
		if row := rowOf(t, database, state); row.State != "cancelled" ||
			row.Finished != clk.Now().Unix() {
			t.Errorf("%s: row = %+v", state, row)
		}
	}
}

func TestCancelSignalsChanged(t *testing.T) {
	box, database, clk := newBox(t)
	Register(box, Kind[order]{Name: "receipt", Send: noSend[order]})
	due := clk.Now().Add(time.Hour).Unix()
	id := seed(t, database, "receipt", "later", "queued", 0, due, 10)
	box.pass(context.Background())
	<-box.Changed()
	_, err := invoke(t, operations(t, box, allow)["outbox.cancel"],
		fmt.Sprintf(`{"id":%d}`, id))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-box.Changed():
	default:
		t.Error("cancelling the only queued row did not signal Changed")
	}
	if next := box.NextDue(); !next.IsZero() {
		t.Errorf("NextDue = %v, want zero", next)
	}
}

// writer is a verifier that knows one write token.
type writer struct{}

func (writer) Verify(
	_ context.Context, request *http.Request,
) (rastrillo.Actor, error) {
	if request.Header.Get("Authorization") != "Bearer ops" {
		return rastrillo.Actor{}, api.ErrUnauthorized
	}
	return rastrillo.Actor{Subject: "ops", Agent: "Claude",
		Credential: "tok-ops", Access: rastrillo.Write}, nil
}

func TestOperationsThroughDoors(t *testing.T) {
	box, _, _ := newBox(t)
	descriptors := box.Operations(allow)
	for _, descriptor := range descriptors {
		if err := op.CheckFlags(descriptor); err != nil {
			t.Error(err)
		}
	}
	routes := []string{}
	for _, route := range api.Operations(descriptors...) {
		routes = append(routes, route.Method+" "+route.Pattern)
	}
	slices.Sort(routes)
	want := []string{"GET /api/v1/outbox/list",
		"POST /api/v1/outbox/cancel", "POST /api/v1/outbox/retry"}
	if !slices.Equal(routes, want) {
		t.Errorf("routes = %v, want %v", routes, want)
	}
	handler, err := mcp.New(mcp.Config{
		Gate: api.Gate{Verify: writer{}},
		Ctx:  func(*http.Request) *rastrillo.Ctx { return &rastrillo.Ctx{} },
		Authorize: func(
			context.Context, rastrillo.Actor, rastrillo.Operation,
		) error {
			return nil
		},
	}, descriptors...)
	if err != nil {
		t.Fatal(err)
	}
	if got := toolsListed(t, handler); !slices.Equal(got, []string{
		"outbox_cancel", "outbox_list", "outbox_retry"}) {
		t.Errorf("tools = %v", got)
	}
}

// toolsListed asks handler for tools/list, as the ops token's holder,
// and returns the names sorted.
func toolsListed(t *testing.T, handler http.Handler) []string {
	t.Helper()
	server := httptest.NewServer(handler)
	defer server.Close()
	request, err := http.NewRequestWithContext(t.Context(),
		http.MethodPost, server.URL, strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer ops")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("MCP-Protocol-Version", "2025-06-18")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Result struct {
			Tools []struct{ Name string } `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatalf("tools/list %d: %v: %s", response.StatusCode, err, body)
	}
	names := []string{}
	for _, tool := range answer.Result.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// TestRetryReportsRecoveredState: a retry whose Send outlives its lease,
// while another process settles the row as unknown, answers what the
// table holds, not the result it could not record.
func TestRetryReportsRecoveredState(t *testing.T) {
	boxes, database, clk := openBoxes(t, 2)
	started, release := make(chan struct{}), make(chan struct{})
	blocked := func(context.Context, Item[order]) error {
		close(started)
		<-release
		return nil
	}
	Register(boxes[0], Kind[order]{Name: "receipt", Send: blocked})
	Register(boxes[1], Kind[order]{Name: "receipt", Send: noSend[order]})
	id := seed(t, database, "receipt", "o1", "failed", 6, 10, 10)
	retry := operations(t, boxes[0], allow)["outbox.retry"]
	type answer struct {
		result any
		err    error
	}
	done := make(chan answer)
	go func() {
		result, err := retry.Invoke(context.Background(), operator(),
			json.RawMessage(fmt.Sprintf(`{"id":%d}`, id)))
		done <- answer{result, err}
	}()
	<-started
	clk.Advance(10 * time.Minute)
	drain(t, boxes[1])
	close(release)
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	row := rowOf(t, database, "o1")
	if status, _ := got.result.(Status); row.State != "held" ||
		status.State != "held" {
		t.Errorf("retry answered %+v, row = %+v; want both held",
			got.result, row)
	}
}

// A retry a person asked for is one attempt. If the process dies during
// it, the next one to recover the row must not start the kind's
// automatic retries, whatever its policy.
func TestRecoveredRetryIsHeld(t *testing.T) {
	boxes, database, clk := openBoxes(t, 2)
	crashed, next := boxes[0], boxes[1]
	rec := &recorder{}
	resend := Kind[order]{Name: "receipt", Send: rec.send,
		Uncertain: Resend, MaxAttempts: Forever}
	Register(crashed, resend)
	Register(next, resend)
	id := seed(t, database, "receipt", "o1", "failed", 6, 10, 10)
	_, claimed, err := crashed.claimRetry(context.Background(), id,
		crashed.kinds["receipt"])
	if err != nil || !claimed {
		t.Fatalf("claimed=%v err=%v", claimed, err)
	}
	clk.Advance(2 * time.Minute)
	drain(t, next)
	row := rowOf(t, database, "o1")
	if row.State != "held" || len(rec.calls()) != 0 {
		t.Fatalf("recovered retry = %+v after %d sends, want held and "+
			"unsent", row, len(rec.calls()))
	}
}

// A version that removed a kind cannot send its rows, but a send the
// old version left behind must not stay sending for ever: once its
// lease runs out it is held, unsent, for a person to cancel.
func TestExpiredSendOfRemovedKindIsHeld(t *testing.T) {
	boxes, database, clk := openBoxes(t, 2)
	old, current := boxes[0], boxes[1]
	Register(old, Kind[order]{Name: "receipt", Send: noSend[order]})
	Register(current, Kind[order]{Name: "other", Send: noSend[order]})
	id := seed(t, database, "receipt", "o1", "queued", 0, 0, 0)
	_, claimed, err := old.claim(context.Background(), []int64{})
	if err != nil || !claimed {
		t.Fatalf("claimed=%v err=%v", claimed, err)
	}
	clk.Advance(2 * time.Minute)
	drain(t, current)
	row := rowOf(t, database, "o1")
	if row.State != "held" || row.Attempts != 1 ||
		!strings.Contains(row.LastError, "no handler") {
		t.Fatalf("expired send of a removed kind = %+v, want held", row)
	}
	cancel := operations(t, current, allow)["outbox.cancel"]
	if _, err := invoke(t, cancel, fmt.Sprintf(`{"id":%d}`, id)); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if row := rowOf(t, database, "o1"); row.State != "cancelled" {
		t.Fatalf("after cancel: %+v", row)
	}
}
