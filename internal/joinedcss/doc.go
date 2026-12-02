// Package joinedcss holds the tests of how rastrillo.Assets serves
// Fiesta's stylesheets joined into one slice: core.css with
// extras.css and a page's shell file, under one URL. They are a
// package of their own so the root package's tests stay within its
// size budget; they need nothing but Assets' exported API.
package joinedcss
