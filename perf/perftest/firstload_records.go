package perftest

import (
	"fmt"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/budgetfile"
)

const (
	overSummaryMsg = "first-load weight: %d of %d pages over budget, " +
		"heaviest %s at %d bytes; %s; to set a limit that fails, add " +
		"`weight * <bytes> <reason>` to %s for every page, or " +
		"`weight GET /path <bytes> <reason>` for one"
	allReportedMsg  = "this is advice and fails nothing"
	someReportedMsg = "%d failed because of a weight record, " +
		"%d only reported"
	staleWeightUnderDefaultMsg = "%s line %d: %s weighs %d bytes, " +
		"within its %d-byte limit without a record: delete the record"
	staleWeightLowerMsg = "%s line %d: %s weighs %d bytes, under 60%% " +
		"of its record's %d-byte limit: lower it to %d: %s"
	orDeleteMsg         = ", or delete it"
	staleWeightLightMsg = "%s line %d: %s weighs %d bytes, too light " +
		"to need a limit: delete the record"
	staleAdviceMsg       = "advice: %s"
	staleWeightScreenMsg = "%s line %d: weight record for %s, which " +
		"is not a page the perf lane weighs: delete it"
)

// weightVerdict is how a page stands against its limit.
type weightVerdict int

const (
	withinLimit weightVerdict = iota
	overReported
	overFailed
)

// weightWalk counts what a walk of the app's pages found.
type weightWalk struct {
	weighed, reported, failed, heaviestTotal int
	heaviest                                 string
}

func (walk *weightWalk) add(
	screen string, total int, verdict weightVerdict,
) {
	walk.weighed++
	switch verdict {
	case withinLimit:
		return
	case overReported:
		walk.reported++
	case overFailed:
		walk.failed++
	}
	if total > walk.heaviestTotal {
		walk.heaviest, walk.heaviestTotal = screen, total
	}
}

// summarise says how many pages were over, when any was only reported:
// a page that failed has said so itself.
func (walk *weightWalk) summarise() {
	if walk.reported == 0 {
		return
	}
	outcome := allReportedMsg
	if walk.failed > 0 {
		outcome = fmt.Sprintf(someReportedMsg, walk.failed, walk.reported)
	}
	report(overSummaryMsg, walk.reported+walk.failed, walk.weighed,
		walk.heaviest, walk.heaviestTotal, outcome, budgetfile.FileName)
}

// reportStale fails a stale record, or only says it when advised.
func reportStale(t testing.TB, stale string, advised bool) {
	t.Helper()
	if advised {
		report(staleAdviceMsg, stale)
		return
	}
	t.Errorf("%s", stale)
}

// staleRecord says why a page's weight record should change, or is "":
// one well under its record lowers it, as a size record must, and a
// page back within the limit it would have without one needs none. A
// record stricter than that limit asks more of its page, and when
// advisory the limit fails nothing: either way the record stays.
// Deleting is offered only where the page would still pass.
func staleRecord(
	screen string, total, limit int, record budgetfile.Weight,
	advisory bool,
) string {
	room, basis := recordFor(total, limit)
	switch {
	case total <= limit && record.Limit > limit && !advisory:
		return fmt.Sprintf(staleWeightUnderDefaultMsg,
			budgetfile.FileName, record.Line, screen, total, limit)
	case total*10 >= record.Limit*6:
		return ""
	case room == 0:
		return fmt.Sprintf(staleWeightLightMsg, budgetfile.FileName,
			record.Line, screen, total)
	}
	lower := fmt.Sprintf(staleWeightLowerMsg, budgetfile.FileName,
		record.Line, screen, total, record.Limit, room, basis)
	if advisory || total <= limit {
		lower += orDeleteMsg
	}
	return lower
}

// recordFor is the weight record a page of total bytes should have, as
// every hint gives it, and what that is: room for a little growth, in round
// numbers unless those would leave so light a page's record stale, and
// never past the limit the page meets without one, as that record
// would be redundant.
func recordFor(total, limit int) (int, string) {
	room, basis := (total*11/10+99)/100*100, roundedMsg
	if total*10 < room*6 {
		room, basis = total*11/10, plusTenPercentMsg
	}
	if total <= limit && room > limit {
		return limit, withoutOneMsg
	}
	return room, basis
}
