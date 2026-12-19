# Area A3: API, tokens, OAuth, MCP

The doors agents use: the JSON API, personal API tokens, grant tokens,
the OAuth server that connects an agent on a person's behalf, the OIDC
relying party, the MCP endpoint, identity assertions between origins,
and the S3 signer.

Look first at:

- **Token scope and audience.** `apitoken/`, `granttoken/`,
  `assertion/assertion.go`, `internal/wire/`: a token minted for one
  app, instance or person accepted for another; a read-only token that
  writes; revocation that a cached check misses; tokens compared in
  variable time or logged.
- **OAuth redirect and PKCE.** `oauth/authorize.go`,
  `oauth/redirect.go`, `oauth/token.go`, `oauth/token_refresh.go`,
  `oauth/clients.go`: redirect URI matching, client registration that
  lets anyone name any redirect, code reuse, PKCE that can be skipped or
  downgraded, refresh token rotation and theft detection, consent that
  can be clickjacked or skipped.
- **Outbound fetch (SSRF).** `oauth/fetch.go`, `oauth/metadata.go`,
  `oidc/discover.go`, `oidc/keys.go`: any URL a client or issuer
  supplies that the server then fetches; redirects; private and
  link-local addresses; DNS rebinding between check and connect;
  response size and time limits.
- **MCP tool authorization.** `mcp/`: every tool call goes through the
  same gate and policy as the API (`api/gate.go`), authority is checked
  again on the way out, and a tool cannot reach an operation the token
  does not cover.
- **The API itself.** `api/decode.go`, `api/tree.go`,
  `internal/generate/apigen/`: body and nesting limits, fields a caller
  can set that a page cannot, error bodies that leak.
- **OIDC.** `oidc/verify.go`, `oidc/ceremony.go`: state and nonce,
  issuer and audience checks, algorithm confusion.
- **S3 signing.** `internal/sigv4/`: keys built from input, signatures
  over the wrong bytes.
