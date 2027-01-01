package mysqlpool

import (
	"context"
	"database/sql/driver"
)

// Supported lets the tests ask about servers nobody runs any more.
var Supported = supported

// Connect is what the pool does for a new connection from one of the
// driver's connectors.
func Connect(ctx context.Context, from driver.Connector) (driver.Conn, error) {
	return connector{from}.Connect(ctx)
}
