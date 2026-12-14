package perftest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/budgetfile"
)

// advised is the framework's budget as an app without a weight * record
// gets it.
func advised() firstLoadBudget {
	budget := frameworkBudget
	budget.advisory = true
	return budget
}

// everyPageLine and pageLine put a weight * record on line 3 and a
// record for GET /orders on line 4 of a file recorded reads.
const (
	everyPageLine = "\n\nweight * %d the design\n"
	pageLine      = "\n\n\nweight GET /orders %d the table\n"
	bothLines     = "\n\nweight * %d the design\n" +
		"weight GET /orders %d the table\n"
)

// slicedOrders serves GET /orders linking a slice of size bytes.
func slicedOrders(size int) *httptest.Server {
	return site(map[string]string{"/orders": page(coreHref)},
		map[string][]byte{
			coreHref: commentSheet(size),
			bareCore: commentSheet(20000),
		})
}

// checkPages runs checkFirstLoad over GET of each path on server.
func checkPages(
	server *httptest.Server, budget firstLoadBudget, paths ...string,
) *fakeT {
	var targets []target
	for _, path := range paths {
		targets = append(targets, target{screen: "GET " + path,
			path: path, expect: http.StatusOK})
	}
	recorder := &fakeT{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		checkFirstLoad(recorder, noRedirects(), server.URL, targets, budget)
	}()
	<-done
	return recorder
}

// summaryOf is the summary line among lines, or "".
func summaryOf(lines []string) string {
	for _, line := range lines {
		if strings.HasPrefix(line, "first-load weight: ") {
			return line
		}
	}
	return ""
}

func TestAnOverweightPageIsReportedWhenAdvisory(t *testing.T) {
	lines := reported(t)
	server := slicedOrders(16500)
	defer server.Close()
	if recorder := checkOne(server, advised()); recorder.failed {
		t.Fatalf("an advisory walk failed: %q", recorder.errs)
	}
	said := strings.Join(*lines, "\n")
	for _, want := range []string{"GET /orders: ",
		"over its 16000-byte budget", "its largest files are"} {
		if !strings.Contains(said, want) {
			t.Errorf("the report %q does not say %q", said, want)
		}
	}
	want := "first-load weight: 1 of 1 pages over budget, " +
		"heaviest GET /orders at "
	if !strings.HasPrefix(summaryOf(*lines), want) {
		t.Errorf("the report %q has no summary starting %q", said, want)
	}
}

func TestTheSummaryNamesTheHeaviestPage(t *testing.T) {
	lines := reported(t)
	server := site(map[string]string{
		"/a": page(coreHref), "/b": page(selectHref),
	}, map[string][]byte{
		coreHref:   commentSheet(16500),
		selectHref: incompressible(26000),
		bareCore:   commentSheet(20000),
	})
	defer server.Close()
	if recorder := checkPages(server, advised(), "/a", "/b"); recorder.failed {
		t.Fatalf("an advisory walk failed: %q", recorder.errs)
	}
	summary := summaryOf(*lines)
	if !strings.Contains(summary, "2 of 2 pages") ||
		!strings.Contains(summary, "heaviest GET /b at ") {
		t.Errorf("got summary %q, want GET /b the heaviest of 2", summary)
	}
}

func TestNoSummaryWhenEveryPageFits(t *testing.T) {
	lines := reported(t)
	server := slicedOrders(12000)
	defer server.Close()
	checkOne(server, advised())
	if summary := summaryOf(*lines); summary != "" {
		t.Errorf("got summary %q with every page within budget", summary)
	}
}

func TestAnEveryPageRecordFailsAPageOverIt(t *testing.T) {
	server := slicedOrders(16500)
	defer server.Close()
	budget := recorded(t, frameworkBudget, fmt.Sprintf(everyPageLine, 16200))
	recorder := checkOne(server, budget)
	want := "the shared weight * limit in " + budgetfile.FileName +
		", line 3"
	if len(recorder.errs) != 1 || !strings.Contains(recorder.errs[0], want) {
		t.Errorf("got %q, want a failure citing %q", recorder.errs, want)
	}
}

func TestAnEveryPageRecordRaisesTheLimit(t *testing.T) {
	server := slicedOrders(16500)
	defer server.Close()
	budget := recorded(t, frameworkBudget, fmt.Sprintf(everyPageLine, 20000))
	if recorder := checkOne(server, budget); recorder.failed {
		t.Errorf("a page under weight * failed: %q", recorder.errs)
	}
}

// The live limit and live.js's allowance are the framework's; an app
// that writes its own number gets that number.
func TestAnEveryPageRecordIsFlatForALivePage(t *testing.T) {
	server := livePage(1900)
	defer server.Close()
	budget := recorded(t, liveBudget, fmt.Sprintf(everyPageLine, 1800))
	recorder := &fakeT{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		checkFirstLoad(recorder, noRedirects(), server.URL,
			[]target{{screen: "GET /jobs", path: "/jobs",
				expect: http.StatusOK}}, budget)
	}()
	<-done
	want := "the shared weight * limit"
	if len(recorder.errs) != 1 || !strings.Contains(recorder.errs[0], want) {
		t.Errorf("got %q, want a failure citing %q", recorder.errs, want)
	}
}

func TestAPageRecordBeatsTheEveryPageRecord(t *testing.T) {
	server := slicedOrders(16500)
	defer server.Close()
	budget := recorded(t, frameworkBudget,
		fmt.Sprintf(bothLines, 16200, 16400))
	recorder := checkOne(server, budget)
	want := "its record, " + budgetfile.FileName + " line 4"
	if len(recorder.errs) != 1 || !strings.Contains(recorder.errs[0], want) {
		t.Errorf("got %q, want a failure citing %q", recorder.errs, want)
	}
}

func TestAPageRecordStillFailsItsPageWhenAdvisory(t *testing.T) {
	server := slicedOrders(16500)
	defer server.Close()
	recorder := checkOne(server, recorded(t, advised(),
		fmt.Sprintf(pageLine, 16100)))
	want := "its record, " + budgetfile.FileName + " line 4"
	if len(recorder.errs) != 1 || !strings.Contains(recorder.errs[0], want) {
		t.Errorf("got %q, want a failure citing %q", recorder.errs, want)
	}
}

// With nothing failing by default, a record is the page's only limit,
// so a light page keeps it.
func TestARecordForALightPageIsKeptWhenAdvisory(t *testing.T) {
	server := slicedOrders(15000)
	defer server.Close()
	if recorder := checkOne(server, recorded(t, advised(),
		fmt.Sprintf(pageLine, 20000))); recorder.failed {
		t.Errorf("got %q, want the record kept", recorder.errs)
	}
}

func TestARecordUnderTheEveryPageLimitMustGo(t *testing.T) {
	server := slicedOrders(15000)
	defer server.Close()
	budget := recorded(t, frameworkBudget,
		fmt.Sprintf(bothLines, 20000, 21000))
	recorder := checkOne(server, budget)
	if len(recorder.errs) != 1 ||
		!strings.Contains(recorder.errs[0], "delete the record") ||
		!strings.Contains(recorder.errs[0], "20000") {
		t.Errorf("got %q, want the record deleted, within 20000",
			recorder.errs)
	}
}

func TestAnUnslicedPageIsToldHowToSliceWhenAdvisory(t *testing.T) {
	lines := reported(t)
	heavier := commentSheet(41000)
	server := site(map[string]string{"/orders": page(bareCore)},
		map[string][]byte{bareCore: heavier})
	defer server.Close()
	if recorder := checkOne(server, advised()); recorder.failed {
		t.Fatalf("an advisory walk failed: %q", recorder.errs)
	}
	said := strings.Join(*lines, "\n")
	if !strings.Contains(said, "over its 40000-byte budget") ||
		!strings.Contains(said, "PagesConfig.Assets") {
		t.Errorf("the report %q does not say how to slice", said)
	}
}

func TestAMissingHookFailsWhenAdvisory(t *testing.T) {
	server := slicedSite(
		`<button rst-btn>Save</button><article rst-card>Due</article>`)
	defer server.Close()
	recorder := checkOne(server, advised())
	if joined := strings.Join(recorder.errs, "\n"); !strings.Contains(
		joined, `{{needs "rst-card"}}`) {
		t.Errorf("got %q, want rst-card's failure", joined)
	}
}

func TestAnAppIsAdvisedUnlessItHasAWeightStarRecord(t *testing.T) {
	for records, advisory := range map[string]bool{
		"":                     true,
		"weight * 20000 why\n": false,
	} {
		file, err := budgetfile.Parse(strings.NewReader(records))
		if err != nil {
			t.Fatal(err)
		}
		budget := appBudget(file)
		if budget.advisory != advisory {
			t.Errorf("%q: advisory %v, want %v",
				records, budget.advisory, advisory)
		}
		if !advisory && budget.everyPage.Limit != 20000 {
			t.Errorf("%q: every page %+v, want 20000",
				records, budget.everyPage)
		}
	}
}

// A record stricter than weight * is the app asking more of one page,
// not a leftover: it stays, and holds the page.
func TestAStricterPageRecordIsKeptUnderEveryPage(t *testing.T) {
	server := slicedOrders(16500)
	defer server.Close()
	budget := recorded(t, frameworkBudget,
		fmt.Sprintf(bothLines, 24000, 18000))
	if recorder := checkOne(server, budget); recorder.failed {
		t.Errorf("got %q, want the stricter record kept", recorder.errs)
	}
}

func TestAPageOverAStricterRecordFails(t *testing.T) {
	server := slicedOrders(18500)
	defer server.Close()
	budget := recorded(t, frameworkBudget,
		fmt.Sprintf(bothLines, 24000, 18000))
	recorder := checkOne(server, budget)
	want := "its record, " + budgetfile.FileName + " line 4"
	if len(recorder.errs) != 1 || !strings.Contains(recorder.errs[0], want) {
		t.Errorf("got %q, want a failure citing %q", recorder.errs, want)
	}
}

// The summary is the whole walk's: every page over its limit counts,
// and one that failed is told apart from one only reported.
func TestTheSummaryTellsFailedPagesFromReportedOnes(t *testing.T) {
	lines := reported(t)
	server := site(map[string]string{
		"/orders": page(selectHref), "/a": page(coreHref),
	}, map[string][]byte{
		coreHref:   commentSheet(16500),
		selectHref: incompressible(26000),
		bareCore:   commentSheet(20000),
	})
	defer server.Close()
	budget := recorded(t, advised(), fmt.Sprintf(pageLine, 25000))
	recorder := checkPages(server, budget, "/orders", "/a")
	if len(recorder.errs) != 1 {
		t.Errorf("got %q, want GET /orders failed by its record",
			recorder.errs)
	}
	summary := summaryOf(*lines)
	for _, want := range []string{"2 of 2 pages", "heaviest GET /orders at ",
		"1 failed because of a weight record, 1 only reported"} {
		if !strings.Contains(summary, want) {
			t.Errorf("got summary %q, want %q", summary, want)
		}
	}
	if strings.Contains(summary, "fails nothing") {
		t.Errorf("the summary of a failed walk says it passed: %q", summary)
	}
}

// staleSays checks a page of size bytes against records as an app's
// Screens does, and returns what it says of them. It fails nothing.
func staleSays(t *testing.T, size int, records string) string {
	t.Helper()
	lines := reported(t)
	file, err := budgetfile.Parse(strings.NewReader(records))
	if err != nil {
		t.Fatal(err)
	}
	server := slicedOrders(size)
	defer server.Close()
	if recorder := checkOne(server, appBudget(file)); recorder.failed {
		t.Errorf("a lighter page failed the app: %q", recorder.errs)
	}
	return strings.Join(*lines, "\n")
}

// A page that got lighter is good news, and must not break a build.
func TestAnAppsStaleRecordIsAdvice(t *testing.T) {
	said := staleSays(t, 9800, "weight GET /orders 20000 why\n")
	for _, want := range []string{"advice: ", "lower it to 1", "or delete it"} {
		if !strings.Contains(said, want) {
			t.Errorf("got %q, want %q", said, want)
		}
	}
	said = staleSays(t, 15000, fmt.Sprintf(bothLines, 20000, 21000))
	if !strings.Contains(said, "advice: ") ||
		!strings.Contains(said, "delete the record") {
		t.Errorf("got %q, want the looser record's deletion advised", said)
	}
}

// Deleting a record leaves the page to weight *, so it is offered only
// when the page fits there.
func TestDeletingIsNotOfferedWhenWeightStarWouldFail(t *testing.T) {
	said := staleSays(t, 12000, fmt.Sprintf(bothLines, 10000, 30000))
	if !strings.Contains(said, "lower it to 1") ||
		strings.Contains(said, "delete") {
		t.Errorf("got %q, want lowering alone", said)
	}
}

// Whatever a page is told to do with its record, doing it must leave a
// page that passes with nothing more to say: weight * or the shell's
// limit takes over when the record goes.
func TestWeightAdviceCanAlwaysBeFollowed(t *testing.T) {
	totals := []int{0, 1, 19, 30, 59, 61, 140, 900, 9000, 11000, 15500, 17000}
	for _, limit := range []int{20, 150, 10000, 16000} {
		for _, total := range totals {
			for _, allowed := range []int{10, 40, 100, 15000, 18000, 60000} {
				followWeightAdvice(t, total, limit, allowed, true)
				followWeightAdvice(t, total, limit, allowed, false)
			}
		}
	}
}

var adviceToFollow = regexp.MustCompile(
	`(?:lower it|raise its record) to (\d+)`)

// followWeightAdvice does what a page with a record is told to. A new
// limit must suit FirstLoad too, which is never advisory.
func followWeightAdvice(
	t *testing.T, total, limit, allowed int, advisory bool,
) {
	t.Helper()
	record := budgetfile.Weight{Limit: allowed, Line: 4}
	said := staleRecord("GET /", total, limit, record, advisory)
	if said == "" && total > allowed {
		room, basis := recordFor(total, limit)
		said = fmt.Sprintf(raiseRecordMsg, room, basis)
	}
	if said == "" {
		return
	}
	where := fmt.Sprintf("%d bytes, limit %d, record %d, advisory %v: "+
		"told %q", total, limit, allowed, advisory, said)
	if strings.Contains(said, "delete") && !advisory && total > limit {
		t.Errorf("%s, which then fails", where)
	}
	found := adviceToFollow.FindStringSubmatch(said)
	if found == nil {
		return
	}
	record.Limit, _ = strconv.Atoi(found[1])
	again := staleRecord("GET /", total, limit, record, false)
	if record.Limit < max(total, 1) || again != "" {
		t.Errorf("%s, then %q", where, again)
	}
}

// Fiesta 1.x layouts link fiesta.js by hand, and pageScripts loads it
// too, so the migration must drop the tag.
func TestTheSlicingAdviceDropsTheFiestaTag(t *testing.T) {
	if !strings.Contains(unslicedMsg, "fiesta.js") {
		t.Errorf("%q leaves fiesta.js loaded twice", unslicedMsg)
	}
}
