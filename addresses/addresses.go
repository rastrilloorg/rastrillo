// Package addresses is the server half of Fiesta's address search: a
// person types part of an address, chooses one, and the form's own boxes
// fill in. The page asks the app and the app asks the provider, so there
// is no outside script on the page and the provider's key never leaves
// the server. Fiesta's spec/address-search.md is the contract, and
// docs/site/reference/addresses.md has the whole story.
package addresses

import "context"

// Suggestion is one address a search found: the provider's id for it,
// and the line a person reads. An ID is letters, digits, "-" and "_", at
// most 512 of them; one with anything else in it is not offered.
type Suggestion struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Address is a chosen address, whole and in parts. Lines is what goes on
// an envelope. A part the provider does not know is empty.
type Address struct {
	Lines []string `json:"lines"`
	Line1 string   `json:"line1"`
	Line2 string   `json:"line2"`
	City  string   `json:"city"`
	// Region is a state, county or province, and RegionCode its short
	// form when it has one, such as ME for Maine.
	Region     string `json:"region"`
	RegionCode string `json:"region_code"`
	Postcode   string `json:"postcode"`
	// Country is an ISO 3166-1 alpha-2 code.
	Country     string `json:"country"`
	CountryName string `json:"country_name"`
}

// Query is one search. Session is the page's token for a search and the
// choice that ends it, which a provider may bill as one. Country is the
// one already chosen in the form, or "".
type Query struct {
	Text, Session, Language, Country string
}

// Choice is the suggestion somebody chose.
type Choice struct {
	ID, Session, Language string
}

// Provider finds addresses. Google returns one, and a test or another
// service can be one too.
type Provider interface {
	Suggest(ctx context.Context, query Query) ([]Suggestion, error)
	Details(ctx context.Context, choice Choice) (Address, error)
	// Credit names the credit the provider's terms ask for beside its
	// suggestions, or "" when they ask for none.
	Credit() string
}
