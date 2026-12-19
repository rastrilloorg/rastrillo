package rastrillo

// For package rastrillo_test, whose tests run Serve with packages that
// import this one, such as outbox.
var (
	FakePush     = fakePush
	ServePushing = servePushing
)
