package roster

import (
	"context"
	"database/sql"
	"errors"

	json "github.com/go-json-experiment/json"
)

// recorded is the receiver's own row. Contactless means the row holds only
// subjects, roles and grant IDs, as Config.RecordRolesOnly writes it, so a
// repair from it must keep the email and name the Store already has.
type recorded struct {
	Snapshot
	contactless bool
}

// roleOnly is a member as Config.RecordRolesOnly records it: enough to
// tell who to remove, what role each member has and which grants are
// active, and no contact.
type roleOnly struct {
	Subject string   `json:"sub"`
	Role    string   `json:"role"`
	Grants  []string `json:"grants,omitempty"`
}

// recordedMembers is the members column. Unless rolesOnly it is the
// members as signed, the same bytes as before RecordRolesOnly existed.
func recordedMembers(members []Member, rolesOnly bool) ([]byte, error) {
	if !rolesOnly {
		return json.Marshal(members)
	}
	stripped := make([]roleOnly, 0, len(members))
	for _, member := range members {
		stripped = append(stripped, roleOnly{
			Subject: member.Subject, Role: member.Role, Grants: member.Grants,
		})
	}
	return json.Marshal(stripped)
}

// lastApplied is the recorded snapshot's sequence, state, members, origin
// and plan, or sequence 0 and no members before the first. A repair
// records it again, so whatever it leaves out a repair would clear.
func (receiver *Receiver) lastApplied(ctx context.Context) (recorded, error) {
	var applied recorded
	var members string
	err := receiver.db.QueryRowContext(ctx,
		`SELECT sequence, state, members, origin, plan, lapsed_at,
		        plan_until
		 FROM roster_state WHERE id = 1`,
	).Scan(&applied.Sequence, &applied.State, &members, &applied.Origin,
		&applied.Plan, &applied.LapsedAt, &applied.PlanUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return recorded{Snapshot: Snapshot{
			State: Active, Members: []Member{},
		}}, nil
	}
	if err != nil {
		return recorded{}, err
	}
	err = json.Unmarshal([]byte(members), &applied.Members)
	if err != nil {
		return recorded{}, err
	}
	applied.contactless, err = contactless(members)
	return applied, err
}

// contactless reports whether a recorded member has no email field at
// all, which only RecordRolesOnly writes: Member always writes one.
func contactless(members string) (bool, error) {
	var fields []struct {
		Email *string `json:"email"`
	}
	if err := json.Unmarshal([]byte(members), &fields); err != nil {
		return false, err
	}
	for _, field := range fields {
		if field.Email == nil {
			return true, nil
		}
	}
	return false, nil
}
