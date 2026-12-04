package totp

import "amadan.net/rastrillo/rastrillo/migrate"

func declare(set *migrate.Set) *migrate.Set {
	return set.Declare(migrate.Data{
		Name:   "totp_secrets",
		Key:    []string{"subject"},
		Kind:   migrate.Personal,
		Owner:  migrate.Subject("subject"),
		Erase:  migrate.EraseRow,
		Export: true,
	}).Declare(migrate.Data{
		Name: "totp_guesses",
		Key:  []string{"account"},
		Kind: migrate.Personal,
		NotAudited: "guess budgets; a wrong code is a security " +
			"event, not a change to anyone's data",
		Erase: migrate.EraseKeep,
		KeepReason: "a hash of the account, swept once its budget " +
			"is full again, within two hours",
	})
}
