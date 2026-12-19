package oidc

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNotAdmitted is Admitted's refusal — see its doc comment.
var ErrNotAdmitted = errors.New("oidc: that address is not admitted here")

// Admitted applies the connection-level admission rules every provider
// this package supports needs, BEFORE an app's own Config.Admit ever
// runs — design D3, written in response to review finding 3 ("the rule
// for deriving the address is not in this document"). An app's Admit
// hook sees only identities that have already passed this.
//
// Four refusals, in order:
//
//   - No address at all. A provider is not obliged to release one.
//   - AddressVerified == Denied.
//   - AddressVerified == Unstated, at a domain not in
//     Connection.AllowedDomains and not DomainVerified. Entra never
//     sends email_verified, and its `email` is a directory attribute
//     the tenant's admin can set to anyone's address. A tenant's own
//     domains are its to vouch for. That admits the identity; it does
//     not say who held the address before, so it never makes the
//     address safe to link an existing account by.
//   - For Provider.NeedsHostedDomain (Google today): Identity.HostedDomain
//     absent, or not one of Connection.AllowedDomains. This is ips's
//     D88.11 turned into an unconditional check here rather than a
//     convention an app's own membership hook might forget to apply:
//     without it, the only thing standing between a stranger and a
//     connection whose issuer is shared by every Gmail account that has
//     ever existed is "is this address on our people list" — checked
//     against an address field the provider does not even vouch for in
//     the same way it vouches for hd.
func Admitted(provider Provider, conn Connection, id Identity) error {
	if id.Address == "" {
		return fmt.Errorf("%w: the provider released no address",
			ErrNotAdmitted)
	}
	if id.AddressVerified == Denied {
		return fmt.Errorf("%w: the provider says that address is not "+
			"verified", ErrNotAdmitted)
	}
	domain := id.Address[strings.LastIndex(id.Address, "@")+1:]
	vouched := conn.allows(domain) || id.DomainVerified == Asserted
	if id.AddressVerified == Unstated && !vouched {
		return fmt.Errorf("%w: the provider did not say that address "+
			"is verified, and its domain is not one this connection "+
			"accepts", ErrNotAdmitted)
	}
	if !provider.NeedsHostedDomain {
		return nil
	}
	if id.HostedDomain == "" {
		return fmt.Errorf("%w: that account carries no organisation "+
			"claim this connection can check", ErrNotAdmitted)
	}
	if !conn.allows(id.HostedDomain) {
		return fmt.Errorf("%w: that account's organisation is not one "+
			"this connection accepts", ErrNotAdmitted)
	}
	return nil
}

// allows reports whether domain is one of AllowedDomains, exactly: a
// subdomain is not its parent's to vouch for.
func (conn Connection) allows(domain string) bool {
	for _, allowed := range conn.AllowedDomains {
		if strings.EqualFold(strings.TrimSpace(allowed), domain) {
			return true
		}
	}
	return false
}

// domainVerified is Entra's optional xms_edov: whether the tenant has
// verified the domain of the token's `email`. It speaks for `email`
// alone, so an address taken from a UPN instead stays Unstated.
func domainVerified(cl claims) Tristate {
	email := strings.TrimSpace(cl.Email)
	if email == "" || address(cl) != email {
		return Unstated
	}
	return cl.EmailOwnerVerified.tristate()
}
