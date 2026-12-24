package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"time"

	rastrillo "amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/lookagain"
)

// afterBody reads the whole body before the handler runs, then checks
// the credential again, and answers the actor to run as. A client
// chooses how long its body takes, so the actor admitted at the
// headers may have been revoked or narrowed by the time it chooses
// the content. Reading here, not in Decode, holds however a handler or
// the MCP SDK reads, and the fresh actor is the one the handler, the
// policy and MCP's own Admit see. Only http.NoBody skips this: an
// HTTP/2 stream can say its length is 0 and stay open. On false the
// refusal has been answered.
func (gate Gate) afterBody(
	response http.ResponseWriter, request *http.Request,
	was rastrillo.Actor,
) (rastrillo.Actor, bool) {
	if request.Body == nil || request.Body == http.NoBody {
		return was, true
	}
	lookagain.Quiet(request) // identifyAgain is this door's second look
	data, readErr := readCapped(request)
	// Put back before the check too: a Verifier may read the body, to
	// check a signature over it.
	request.Body = io.NopCloser(bytes.NewReader(data))
	fresh, err := gate.identifyAgain(request, was)
	if err != nil {
		Refuse(response, request, err)
		return rastrillo.Actor{}, false
	}
	// Never dispatched: a handler decoding one value would take the
	// part that arrived and miss the error after it.
	if errors.Is(readErr, errTooLarge) {
		answer(response, "too_large")
		return rastrillo.Actor{}, false
	}
	if readErr != nil {
		invalid(response, msgNotObject, nil)
		return rastrillo.Actor{}, false
	}
	request.Body = io.NopCloser(bytes.NewReader(data))
	return fresh, true
}

var errTooLarge = errors.New("api: the request body is over the cap")

// readCapped reads the body whole, held to the cap here, on the bytes
// buffered, whatever a Before middleware put in the body's place.
func readCapped(request *http.Request) ([]byte, error) {
	// One below the largest, so limit+1 below cannot wrap round to a
	// negative limit, which would read nothing at all.
	limit := min(maxBodyFrom(request), math.MaxInt64-1)
	data, err := io.ReadAll(io.LimitReader(request.Body, limit+1))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || int64(len(data)) > limit {
		return nil, errTooLarge
	}
	return data, err
}

// identifyAgain is Recheck, or with a plain Verifier, Verify once
// more: the holder must be the same, and the agent's headers stand.
func (gate Gate) identifyAgain(
	request *http.Request, was rastrillo.Actor,
) (rastrillo.Actor, error) {
	deadline := time.Now().Add(gate.window())
	ctx, cancel := context.WithDeadline(request.Context(), deadline)
	defer cancel()
	var fresh rastrillo.Actor
	var err error
	if rechecker, rechecks := gate.Verify.(Rechecker); rechecks {
		fresh, err = rechecker.Recheck(ctx, request, was)
	} else {
		fresh, err = gate.Verify.Verify(ctx, request)
	}
	if err = settled(ctx, deadline, err); err != nil {
		return rastrillo.Actor{}, err
	}
	if err := sameHolder(was, fresh); err != nil {
		return rastrillo.Actor{}, err
	}
	fresh.Session, fresh.Harness = was.Session, was.Harness
	return fresh, nil
}
