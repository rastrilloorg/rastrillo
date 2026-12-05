package op

import "errors"

// errPassOn is what refuseNull returns for a value it lets through, so
// that json decodes it as if refuseNull were not there. json v2 asks for
// errors.ErrUnsupported: go-json-experiment's own code does, and so does
// the standard library's encoding/json/v2, which go-json-experiment is
// an alias of unless the build sets GOEXPERIMENT=nojsonv2.
var errPassOn = errors.ErrUnsupported
