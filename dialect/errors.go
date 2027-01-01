package dialect

import (
	"fmt"
	"reflect"
	"slices"
)

// Codes of SQLite's unique and primary key errors, Postgres's
// unique_violation, serialization_failure and deadlock_detected, and
// MySQL's ER_DUP_ENTRY and ER_LOCK_DEADLOCK.
var (
	duplicate = []string{"sqlite 2067", "sqlite 1555", "postgres 23505",
		"mysql 1062"}
	retryable = []string{"postgres 40001", "postgres 40P01", "mysql 1213"}
)

// Duplicate reports whether err, which is a driver's, says a row breaks a
// unique key. GORM may put gorm.ErrDuplicatedKey in its place, for which there
// is errors.Is.
func Duplicate(err error) bool { return has(err, duplicate) }

// Retryable reports whether err, or one that it wraps or joins, ended a
// transaction only because of another one, so that running it again can work.
// The rest of what is joined is then not asked about: return the first error
// of a transaction alone, as nothing after it counts.
func Retryable(err error) bool { return has(err, retryable) }

// has looks through everything err wraps, joined errors too.
func has(err error, codes []string) bool {
	if err == nil {
		return false
	}
	if slices.Contains(codes, code(err)) {
		return true
	}
	switch wraps := err.(type) {
	case interface{ Unwrap() error }:
		return has(wraps.Unwrap(), codes)
	case interface{ Unwrap() []error }:
		return slices.ContainsFunc(wraps.Unwrap(), func(each error) bool {
			return has(each, codes)
		})
	}
	return false
}

// code names a driver's error. Naming the drivers' types would link
// them. Postgres's and SQLite's errors have a method to ask; MySQL's has
// only a field, which is read by name.
func code(err error) string {
	switch asked := err.(type) {
	case interface{ SQLState() string }:
		return "postgres " + asked.SQLState()
	case interface{ Code() int }:
		return fmt.Sprintf("sqlite %d", asked.Code())
	}
	if fmt.Sprintf("%T", err) != "*mysql.MySQLError" {
		return ""
	}
	number := reflect.ValueOf(err).Elem().FieldByName("Number")
	if !number.IsValid() || !number.CanUint() {
		return ""
	}
	return fmt.Sprintf("mysql %d", number.Uint())
}
