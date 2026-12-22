package names

import "strings"

// Policy is how a name is read before anybody corrects it. It comes
// from the language of the page the name was typed on (PolicyFor),
// never from the name.
type Policy struct {
	// Surnames is how many surname units the last name takes, counted
	// from the end. Less than one counts as one.
	Surnames int
	// FamilyFirst is true where the last name is written first.
	FamilyFirst bool
	// Given is where the first name sits after a last name that leads.
	Given GivenAt
}

// GivenAt is where the first name sits among the words after a last
// name that leads.
type GivenAt int

const (
	// GivenFirst is the word straight after the last name, and the rest
	// are middle names. Hungarian: Nagy Péter János is Péter.
	GivenFirst GivenAt = iota
	// GivenLast is the last word, and the words between are middle
	// names. Vietnamese: Nguyễn Văn An is An.
	GivenLast
	// GivenAll is every word after the last name, with no middle name.
	// Chinese, Japanese and Korean: Wang Xiao Ming is Xiao Ming.
	GivenAll
)

// DefaultPolicy is one surname unit at the end.
var DefaultPolicy = Policy{Surnames: 1}

// policies is everything this package assumes about how names are
// written, by language. No entry can be right for everybody: José María
// Olazábal has one surname and Antonia Alzamora Silmon has two. It buys
// a better first guess, and the other reading is one tap away.
var policies = map[string]Policy{
	"es":  {Surnames: 2},
	"pt":  {Surnames: 2},
	"hu":  {Surnames: 1, FamilyFirst: true, Given: GivenFirst},
	"vi":  {Surnames: 1, FamilyFirst: true, Given: GivenLast},
	"ja":  {Surnames: 1, FamilyFirst: true, Given: GivenAll},
	"ko":  {Surnames: 1, FamilyFirst: true, Given: GivenAll},
	"yue": {Surnames: 1, FamilyFirst: true, Given: GivenAll},
	"zh":  {Surnames: 1, FamilyFirst: true, Given: GivenAll},
}

// PolicyFor is the policy for a language tag. A regional tag reads as
// its language does (es-MX as es), and a language with no entry reads
// under DefaultPolicy.
func PolicyFor(locale string) Policy {
	base := strings.ToLower(strings.TrimSpace(locale))
	if end := strings.IndexAny(base, "-_"); end >= 0 {
		base = base[:end]
	}
	if policy, ok := policies[base]; ok {
		return policy
	}
	return DefaultPolicy
}
