# 🤖 names

`amadan.net/rastrillo/rastrillo/names`

Reads a person's name into parts, and reads a posted [name field](/docs/forms#names) back. It reads a name exactly as Fiesta's `name.js` does in the browser: the tests of both run the same tables, which Fiesta ships under `spec/`. If the two differed, a name nobody touched would be stored as corrected.

The name as typed is the record, and the parts are a reading of it. There is no list of surnames here. Only the language of the page decides which end the last name is at.

No native speaker has checked the longer Chinese, Cantonese, Korean, Vietnamese and Hungarian readings yet, so they may change.

## Parts

```go
type Parts struct {
	Prefix    string // Title: Dr, Prof
	Given     string // First name
	Middle    string
	Family    string // Last name
	Suffix    string // Jr, III, PhD
	Preferred string // Goes by
	Address   string
	Edited    bool
}

func (parts Parts) JSON() string
func FromJSON(name, raw string, policy Policy) Parts
```

`Edited` is true when a person corrected the reading. `JSON` is what to store beside the name. It is empty for empty parts. `FromJSON` reads it back, and reads the name instead when nothing is stored.

`Address` is how a greeting is inflected for this person: `AddressFeminine`, `AddressMasculine` or `AddressNeutral`. No reading sets it and the field doesn't ask for it, but a stored one is kept.

## FromValues

```go
func FromValues(values url.Values, base string) (string, Parts)
```

Reads a posted name field: the name to store, and its parts. `base` is the field's `Name`. Pass the request's `PostForm`, already parsed. It cuts nothing to length, so check that yourself if your column has a limit.

## Read and Parse

```go
type Reading struct {
	Parts     Parts
	Ambiguous bool
	Alt       Parts
}

func Read(full string, policy Policy) Reading
func Parse(full string) Parts
```

`Read` reads a name under a policy. It never fails. `Ambiguous` is true when the reading was a guess, and `Alt` is then the other likely one. `Parse` reads under `DefaultPolicy`.

## PolicyFor

```go
type Policy struct {
	Surnames    int
	FamilyFirst bool
	Given       GivenAt // GivenFirst, GivenLast or GivenAll
}

func PolicyFor(locale string) Policy
```

The policy for a language. `es-MX` reads as `es`, and a language with no entry reads under `DefaultPolicy`: first name first, one last name.

## Greet and FirstLast

```go
func Greet(name, raw string, policy Policy) string
func FirstLast(name, raw string, policy Policy) (first, last string)
```

`raw` is the stored JSON, or `""`. `Greet` is what to call somebody: what they go by, or else their first name, or else the whole name. `FirstLast` is for a system that insists on two names. Somebody with no last name has their whole name sent as `last`, and `first` is empty.

## Rebuild and Join

```go
func Rebuild(oldName string, old, next Parts, policy Policy) string
func Join(parts Parts) string
```

`Rebuild` writes edited parts back into a name, in the order the old one was in. `FromValues` calls it for a plain field. `Join` writes parts first name first.
