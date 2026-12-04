package oauth

import (
	"context"
	"database/sql"
	"encoding/hex"
	"time"
)

const deviceColumns = `hash, user_hash, client_id, client_name, resource,
  requested, expires_at, polled_at, status, connection`

func scanDevice(row *sql.Row) (Device, error) {
	var (
		device                   Device
		requested, until, status string
		polled                   sql.NullString
	)
	err := row.Scan(&device.Hash, &device.UserHash, &device.ClientID,
		&device.ClientName, &device.Resource, &requested, &until, &polled,
		&status, &device.Connection)
	if err != nil {
		return Device{}, notFound(err)
	}
	if device.Requested, err = parseAccess(requested); err != nil {
		return Device{}, err
	}
	if device.Expires, err = parseTime(until); err != nil {
		return Device{}, err
	}
	if polled.Valid {
		if device.Polled, err = parseTime(polled.String); err != nil {
			return Device{}, err
		}
	}
	device.Status = DeviceStatus(status)
	return device, nil
}

// deviceKept is how long an expired device request stays readable.
const deviceKept = 10 * time.Minute

func (store *sqlStore) SaveDevice(
	ctx context.Context, device Device, now time.Time,
) error {
	return store.write(ctx, func(tx *sql.Conn) error {
		// An expired request is kept a while longer, so a client still
		// polling is told it expired rather than that it never was.
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM oauth_devices WHERE expires_at <= ?`,
			formatTime(now.Add(-deviceKept))); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO oauth_devices (`+deviceColumns+`)
VALUES (?, ?, ?, ?, ?, ?, ?, NULL, ?, '')`,
			device.Hash, device.UserHash, device.ClientID, device.ClientName,
			device.Resource, device.Requested.String(),
			formatTime(device.Expires), string(DeviceWaiting))
		return err
	})
}

// waiting reads the request by column = key and refuses one that is no
// longer waiting or has expired at now.
func waiting(
	ctx context.Context, reader querier, column string, key []byte,
	now time.Time,
) (Device, error) {
	device, err := scanDevice(reader.QueryRowContext(ctx,
		`SELECT `+deviceColumns+` FROM oauth_devices WHERE `+column+` = ?`,
		key))
	if err != nil {
		return Device{}, err
	}
	if device.Status != DeviceWaiting || !device.Expires.After(now) {
		return Device{}, ErrNotFound
	}
	return device, nil
}

func (store *sqlStore) DeviceByUser(
	ctx context.Context, userHash []byte, now time.Time,
) (Device, error) {
	return waiting(ctx, store.db, "user_hash", userHash, now)
}

func (store *sqlStore) AnswerDevice(
	ctx context.Context, id, subject string, connection *Connection,
	now time.Time,
) (Device, error) {
	var device Device
	err := store.write(ctx, func(tx *sql.Conn) error {
		pending, err := readPending(ctx, tx, id, subject, now)
		if err != nil {
			return err
		}
		hash, err := hex.DecodeString(pending.Device)
		if err != nil || len(hash) == 0 {
			return ErrNotFound
		}
		if device, err = waiting(ctx, tx, "hash", hash, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM oauth_pending WHERE id = ?`, id); err != nil {
			return err
		}
		return settleDevice(ctx, tx, device.Hash, connection)
	})
	if err != nil {
		return Device{}, err
	}
	return device, nil
}

// settleDevice marks a device request denied, with no connection, or
// makes the connection and marks it approved with it.
func settleDevice(
	ctx context.Context, tx *sql.Conn, hash []byte, connection *Connection,
) error {
	if connection == nil {
		_, err := tx.ExecContext(ctx,
			`UPDATE oauth_devices SET status = ? WHERE hash = ?`,
			string(DeviceDenied), hash)
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO oauth_connections (`+connectionColumns+`)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
		connection.ID, connection.Subject, connection.ClientID,
		connection.ClientName, connection.ReturnHost,
		connection.Resource, connection.Access.String(),
		formatTime(connection.Created),
		formatTime(connection.LastUsed)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
UPDATE oauth_devices SET status = ?, connection = ? WHERE hash = ?`,
		string(DeviceApproved), connection.ID, hash)
	return err
}

func (store *sqlStore) PollDevice(
	ctx context.Context, hash []byte, clientID string, now time.Time,
) (Device, error) {
	var device Device
	err := store.write(ctx, func(tx *sql.Conn) error {
		var err error
		device, err = scanDevice(tx.QueryRowContext(ctx,
			`SELECT `+deviceColumns+` FROM oauth_devices WHERE hash = ?`,
			hash))
		if err != nil {
			return err
		}
		if device.ClientID != clientID {
			return ErrNotFound
		}
		status := device.Status
		if status == DeviceApproved {
			status = DeviceTaken
		}
		_, err = tx.ExecContext(ctx, `
UPDATE oauth_devices SET polled_at = ?, status = ? WHERE hash = ?`,
			formatTime(now), string(status), hash)
		return err
	})
	if err != nil {
		return Device{}, err
	}
	return device, nil
}
