package ui

import "amadan.net/rastrillo/fiesta/v2"

// AddressCSS returns Fiesta's address.css, the address search's rules,
// which a page links after its theme only when it shows field-address
// (pageComponentStylesheets).
func AddressCSS() []byte { return fiesta.AddressCSS() }

// AddressJS returns Fiesta's address.js, which draws field-address: it
// asks the app's own server for addresses, and fills in the form's boxes
// with the one a person chooses. Package addresses is the server's half.
func AddressJS() []byte { return fiestaScript("address.js") }
