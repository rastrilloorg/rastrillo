package action

import "fmt"

// refuseTwice panics on a method and pattern this table has already
// given chi. chi keeps the later handler without a word, so the earlier
// action would be listed, pass --check, and never run. It runs after
// chi has the route, so a pattern chi cannot parse gets chi's message.
// The key is what chi serves: the prefix joined to what chi was given,
// so a Route's "/admin" and "/admin/" are one, and parameter names are
// left out, because chi matches /tags/{id} and /tags/{name} alike.
func (routes *Routes) refuseTwice(method, path, inner string) {
	key := routeKey(method, routes.prefix+inner)
	earlier, found := routes.registered[key]
	if !found {
		routes.registered[key] = path
		return
	}
	panic(fmt.Sprintf("action: %s %q is registered twice; it was "+
		"registered before as %q. chi serves only the later one, so "+
		"the first would never run. Register each method and path once.",
		method, path, earlier))
}

func routeKey(method, pattern string) string {
	return method + " " + Path(pattern).shape()
}
