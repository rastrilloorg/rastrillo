package main

import (
	"os"
	"strings"
)

// devAddress is where dev serves an app told nowhere else: loopback,
// because dev is local development, and only there does mail.Logged
// print the sign-in links an app with no relay would have sent.
const devAddress = "127.0.0.1:8080"

// onLoopback is the app's arguments with -addr devAddress added, unless
// they or $PORT already say where to listen, or they run a subcommand
// other than serve (sidecar run takes no flags). Added last, because an
// app reads its flags after an optional leading "serve".
func onLoopback(appArgs []string) []string {
	if os.Getenv("PORT") != "" || len(appArgs) > 0 &&
		!strings.HasPrefix(appArgs[0], "-") && appArgs[0] != "serve" {
		return appArgs
	}
	for _, arg := range appArgs {
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if strings.HasPrefix(arg, "-") && (name == "addr" || name == "socket") {
			return appArgs
		}
	}
	return append(append([]string{}, appArgs...), "-addr", devAddress)
}
