# 🤖 addresses

`amadan.net/rastrillo/rastrillo/addresses`

The server's half of the [address search](/docs/forms#addresses). The page asks these handlers, and they ask an address provider.

## New

```go
func New(options Options) (*Search, error)
```

Builds a search. It returns an error when `Provider` or `Allow` is nil.

```go
type Options struct {
	Provider Provider
	Allow    func(*http.Request) bool
	Language func(*http.Request) string
	Logger   *slog.Logger
}
```

- `Allow` says whether this request may ask the provider. False is answered with a 429.
- `Language` is the language to answer in. Without it, answers are in English.
- `Logger` hears of failures, never what somebody typed. Without it, `slog.Default` does.

Mount `Search.Suggest` and `Search.Details` behind the same sign-in as the form.

## Suggest and Details

```go
func (search *Search) Suggest(http.ResponseWriter, *http.Request)
func (search *Search) Details(http.ResponseWriter, *http.Request)
```

`Suggest` answers `GET ?q=&session=&country=` with five addresses at most. It doesn't ask the provider about fewer than three characters.

`Details` answers `GET ?id=&session=` with the chosen address.

Both send `Cache-Control: no-store`. When the provider fails the answer is a 502, and the page says that no address was found. The JSON is the contract in Fiesta's `spec/address-search.md`.

## Provider

```go
type Provider interface {
	Suggest(context.Context, Query) ([]Suggestion, error)
	Details(context.Context, Choice) (Address, error)
	Credit() string
}

type Query struct {
	Text, Session, Language, Country string
}

type Choice struct {
	ID, Session, Language string
}

type Suggestion struct {
	ID, Text string
}

type Address struct {
	Lines       []string
	Line1       string
	Line2       string
	City        string
	Region      string
	RegionCode  string
	Postcode    string
	Country     string
	CountryName string
}
```

`Session` is the page's token for a search and the choice that ends it, which a provider may bill as one. `Country` in a `Query` is the one already chosen in the form, or `""`.

`Lines` is the address as it goes on an envelope, and the rest is the same address in parts. Leave a part empty when you don't know it. `Country` is a two-letter code, and `RegionCode` a short form such as `ME`.

An `ID` may hold letters, digits, `-` and `_`, up to 512 characters.

`Credit` names the logo the provider's terms ask for. `"google"` shows the Google Maps logo under the list, and `""` shows none.

## Google

```go
func Google(key string) Provider
```

Finds addresses with Google's Places API (New). It sends the session token, so Google bills a search and its choice together. It gives up after 3 seconds. The key goes in a header, never in a URL, an error or a log.
