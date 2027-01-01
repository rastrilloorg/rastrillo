package roster

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/sqliteonly"
)

// Plan holds the account's plan name, lapse time and deadline from the
// last applied snapshot. An empty plan name and zero times mean no plan
// is stored.
type Plan struct {
	Name     string    // "" when the root named none
	LapsedAt time.Time // zero when it never lapsed or holds a paid plan
	Until    time.Time // zero when the plan has no deadline
}

// Effective is the plan an instance should enforce at now. At or after
// Until, the plan has stopped granting: it reads as no plan, lapsed at
// Until unless it had already lapsed before then. A newer roster can
// change the plan, but one that does not arrive must not keep a lapsed
// plan granting.
func (plan Plan) Effective(now time.Time) Plan {
	if plan.Until.IsZero() || now.Before(plan.Until) {
		return plan
	}
	lapsed := plan.Until
	if !plan.LapsedAt.IsZero() && plan.LapsedAt.Before(lapsed) {
		lapsed = plan.LapsedAt
	}
	return Plan{LapsedAt: lapsed}
}

// planOf reads the plan out of a snapshot, keeping LapsedAt's zero as the
// zero time rather than the Unix epoch.
func planOf(snapshot Snapshot) Plan {
	plan := Plan{Name: snapshot.Plan}
	if snapshot.LapsedAt != 0 {
		plan.LapsedAt = time.Unix(snapshot.LapsedAt, 0).UTC()
	}
	if snapshot.PlanUntil != 0 {
		plan.Until = time.Unix(snapshot.PlanUntil, 0).UTC()
	}
	return plan
}

// samePlan compares what Plan is read from, the stored integers.
func samePlan(left, right Snapshot) bool {
	return left.Plan == right.Plan && left.LapsedAt == right.LapsedAt &&
		left.PlanUntil == right.PlanUntil
}

// A root stamps LapsedAt from its own clock, which may run a little ahead
// of the one that stamped IssuedAt; a lapse further ahead is a bug.
const lapseSkew = 300

const maxPlanName = 64

// validPlan is an empty plan, or a name an app can use as a key: lower
// case letters, digits and inner hyphens, at most 64 characters.
func validPlan(name string) bool {
	if name == "" {
		return true
	}
	if len(name) > maxPlanName || name[0] == '-' ||
		name[len(name)-1] == '-' {
		return false
	}
	for index := range len(name) {
		character := name[index]
		if (character < 'a' || character > 'z') &&
			(character < '0' || character > '9') && character != '-' {
			return false
		}
	}
	return true
}

// validUntil allows any deadline, however far ahead, since a comp or a
// paid period can end years from now. A deadline needs a plan to end.
func validUntil(snapshot Snapshot) bool {
	return snapshot.PlanUntil >= 0 &&
		(snapshot.Plan != "" || snapshot.PlanUntil == 0)
}

// validLapse checks LapsedAt against IssuedAt. LapsedAt is checked to be
// non-negative first, so the subtraction cannot wrap.
func validLapse(snapshot Snapshot) bool {
	return snapshot.LapsedAt >= 0 &&
		snapshot.LapsedAt-lapseSkew <= snapshot.IssuedAt
}

// announcePlan calls OnPlan when the apply changed the recorded plan, its
// lapse or its deadline. The answer is flushed first, so the root has it
// however long the app's hook takes. Neither lock is held here, so a
// later apply's call can come first; that is why OnPlan carries no plan
// to act on.
func (receiver *Receiver) announcePlan(
	response http.ResponseWriter, change applied,
) {
	if receiver.onPlan == nil || samePlan(change.previous, change.recorded) {
		return
	}
	http.NewResponseController(response).Flush()
	receiver.onPlan()
}

// Plan returns the account's plan from the last applied snapshot, or the
// zero Plan if no applied snapshot named one.
func (receiver *Receiver) Plan(ctx context.Context) (Plan, error) {
	return StoredPlan(ctx, receiver.db)
}

// StoredPlan is Receiver.Plan for code that has no receiver, such as a
// command or the app's boot, reading the same row.
func StoredPlan(ctx context.Context, db *sql.DB) (Plan, error) {
	if err := sqliteonly.Check(db, "roster"); err != nil {
		return Plan{}, err
	}
	var snapshot Snapshot
	err := db.QueryRowContext(ctx,
		`SELECT plan, lapsed_at, plan_until FROM roster_state WHERE id = 1`,
	).Scan(&snapshot.Plan, &snapshot.LapsedAt, &snapshot.PlanUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return Plan{}, nil
	}
	return planOf(snapshot), err
}
