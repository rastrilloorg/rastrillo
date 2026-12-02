package outbox

import "amadan.net/rastrillo/rastrillo/migrate"

func declare(set *migrate.Set) *migrate.Set {
	return set.Declare(migrate.Data{
		Name:  "rastrillo_outbox",
		Key:   []string{"id"},
		Kind:  migrate.Personal,
		Owner: migrate.Subject("owner"),
		// Both can name people other than the owner: a payload holds
		// recipients and message text, and an SMTP error can echo one.
		Fields: []migrate.Field{
			{Name: "payload", Holds: migrate.HoldsFreeText,
				Erase: migrate.EraseRow},
			{Name: "last_error", Holds: migrate.HoldsFreeText,
				Erase: migrate.EraseRow},
		},
		NotAudited: "delivery bookkeeping; " +
			"the change that enqueued it is audited",
		Erase:  migrate.EraseRow,
		Export: false,
	})
}
