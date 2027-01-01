package dialect

import (
	"database/sql/driver"
	"reflect"
)

// unmarked maps the drivers a MySQL or Postgres pool has when it was not
// opened by our packages, and their connectors, to the package that would
// have.
var unmarked = map[string]string{
	"mysql.MySQLDriver": "db/mysqlpool",
	"mysql.connector":   "db/mysqlpool",
	"stdlib.Driver":     "db/postgrespool",
	"stdlib.connector":  "db/postgrespool",
	"pq.Driver":         "db/postgrespool",
	"pq.Connector":      "db/postgrespool",
}

var (
	driverType    = reflect.TypeFor[driver.Driver]()
	connectorType = reflect.TypeFor[driver.Connector]()
)

// opener is the package that should have opened the pool that from is the
// driver of, if from is a server's driver or wraps one, as a tracing package
// does. What wraps has the other in a field, often one that only reflection
// can see. depth is how many more to look into, since one may have itself.
func opener(from reflect.Value, depth int) string {
	for from.Kind() == reflect.Interface || from.Kind() == reflect.Pointer {
		from = from.Elem()
	}
	if !from.IsValid() || depth == 0 {
		return ""
	}
	if found := unmarked[from.Type().String()]; found != "" {
		return found
	}
	if from.Kind() != reflect.Struct {
		return ""
	}
	for index := range from.NumField() {
		field := from.Field(index)
		if field.Kind() == reflect.Interface {
			field = field.Elem()
		}
		if !field.IsValid() || !opens(field.Type()) {
			continue
		}
		if found := opener(field, depth-1); found != "" {
			return found
		}
	}
	return ""
}

// opens says whether a value of this type, or a pointer to it, is a driver
// or a connector.
func opens(held reflect.Type) bool {
	pointer := reflect.PointerTo(held)
	return pointer.Implements(driverType) ||
		pointer.Implements(connectorType) ||
		held.Implements(driverType) || held.Implements(connectorType)
}
