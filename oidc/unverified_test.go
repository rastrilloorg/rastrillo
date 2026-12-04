package oidc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// entraClaims is a token as Entra sends it: no email_verified, and an
// email that the tenant's admin can set to any address.
func entraClaims(rig *beginRig, email string) map[string]any {
	claims := baseClaims(rig.f.issuer, testClientID, rig.nonce, rig.now)
	delete(claims, "email_verified")
	claims["sub"] = "tenant-a-directory-user"
	claims["tid"] = "tenant-a"
	claims["email"] = email
	return claims
}

// admitByAddress is Admit keyed on the address, as the docs used to
// describe it, and notes whom it admitted.
func admitByAddress(roll map[string]string, admitted *string) func(
	context.Context, Connection, Identity) (string, error) {
	return func(_ context.Context, _ Connection, id Identity) (string, error) {
		subject, ok := roll[id.Address]
		if !ok {
			return "", ErrNotAdmitted
		}
		*admitted = subject
		return subject, nil
	}
}

func TestUnverifiedEntraAddressIsNotAdmitted(t *testing.T) {
	roll := map[string]string{"bob@gmail.example": "u-bob"}
	var admitted string
	rig := newBeginRig(t, func(config *Config) {
		config.Admit = admitByAddress(roll, &admitted)
	})
	rig.f.setToken(rig.f.mint(t, entraClaims(rig, "bob@gmail.example")))
	response := httptest.NewRecorder()
	rig.router.ServeHTTP(response, rig.returnRequest(""))
	if admitted != "" || response.Code != http.StatusForbidden {
		t.Fatalf("an address the tenant's admin set, never said to be "+
			"verified, signed in as %q (%d); want a 403 before Admit",
			admitted, response.Code)
	}
}

func TestEntraAddressAtAnAllowedDomainIsAdmitted(t *testing.T) {
	roll := map[string]string{"ana@firm.example": "u-ana"}
	var admitted string
	rig := newBeginRig(t, func(config *Config) {
		config.Admit = admitByAddress(roll, &admitted)
		listed := config.Connections
		config.Connections = func(
			ctx context.Context, kind Kind, key ConnectionKey,
		) (Connection, bool, error) {
			conn, ok, err := listed(ctx, kind, key)
			conn.AllowedDomains = []string{"Firm.example"}
			return conn, ok, err
		}
	})
	rig.f.setToken(rig.f.mint(t, entraClaims(rig, "ana@firm.example")))
	response := httptest.NewRecorder()
	rig.router.ServeHTTP(response, rig.returnRequest(""))
	if admitted != "u-ana" || response.Code != http.StatusSeeOther {
		t.Fatalf("an address at the connection's own domain got %d, "+
			"admitted %q; want 303 as u-ana", response.Code, admitted)
	}
}

func TestAdmittedWantsAVerifiedAddressOrAnAllowedDomain(t *testing.T) {
	microsoft, _ := ProviderFor(Microsoft)
	firm := Connection{AllowedDomains: []string{"firm.example"}}
	tests := []struct {
		name     string
		conn     Connection
		identity Identity
		admitted bool
	}{
		{"unstated, no domains", Connection{},
			Identity{Address: "a@firm.example"}, false},
		{"unstated, another domain", firm,
			Identity{Address: "a@gmail.example"}, false},
		{"unstated, a subdomain", firm,
			Identity{Address: "a@x.firm.example"}, false},
		{"unstated, an allowed domain", firm,
			Identity{Address: "A@FIRM.example"}, true},
		{"asserted, no domains", Connection{}, Identity{
			Address: "a@gmail.example", AddressVerified: Asserted}, true},
		{"unstated, the tenant's verified domain", Connection{}, Identity{
			Address: "a@firm.example", DomainVerified: Asserted}, true},
		{"unstated, a domain the tenant has not verified", Connection{},
			Identity{Address: "a@gmail.example", DomainVerified: Denied},
			false},
	}
	for _, tt := range tests {
		err := Admitted(microsoft, tt.conn, tt.identity)
		if tt.admitted != (err == nil) ||
			(err != nil && !errors.Is(err, ErrNotAdmitted)) {
			t.Errorf("%s: Admitted = %v, want admitted %v",
				tt.name, err, tt.admitted)
		}
	}
}

// Entra's optional xms_edov claim says whether the tenant has verified
// the email's domain. That is about the domain, not the person, so it
// is DomainVerified and never AddressVerified, and it speaks for
// `email` only, never for a UPN.
func TestEntraDomainOwnerClaimIsKeptApartFromTheAddress(t *testing.T) {
	idp := newFakeIdP(t)
	now := time.Now()
	engine := testEngine(idp, now)
	metadata := discoverOrFatal(t, engine, idp.issuer)
	tests := []struct {
		name            string
		edit            func(map[string]any)
		address, domain Tristate
	}{
		{"owner verified", func(claims map[string]any) {
			claims["xms_edov"] = true
		}, Unstated, Asserted},
		{"owner not verified", func(claims map[string]any) {
			claims["xms_edov"] = "false"
		}, Unstated, Denied},
		{"no claim", func(map[string]any) {}, Unstated, Unstated},
		{"a UPN, not an email", func(claims map[string]any) {
			claims["xms_edov"] = true
			delete(claims, "email")
			claims["upn"] = "ana@firm.example"
		}, Unstated, Unstated},
		{"email_verified too", func(claims map[string]any) {
			claims["email_verified"] = false
			claims["xms_edov"] = true
		}, Denied, Asserted},
	}
	for _, tt := range tests {
		claims := baseClaims(idp.issuer, testClientID, "n", now)
		delete(claims, "email_verified")
		tt.edit(claims)
		id, err := engine.Verify(context.Background(), metadata,
			Connection{ClientID: testClientID}, idp.mint(t, claims), "n")
		if err != nil || id.AddressVerified != tt.address ||
			id.DomainVerified != tt.domain {
			t.Errorf("%s: address %v, domain %v, %v; want %v, %v",
				tt.name, id.AddressVerified, id.DomainVerified, err,
				tt.address, tt.domain)
		}
	}
}
