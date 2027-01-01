package passkey

import (
	"errors"

	"amadan.net/rastrillo/rastrillo/internal/sqliteonly"
)

// refusal is why New cannot use cfg's sessions or database, if it cannot.
func (cfg Config) refusal() error {
	if err := sqliteonly.Check(cfg.DB, "passkey"); err != nil {
		return err
	}
	if cfg.Sessions == nil {
		return errors.New("rastrillo/passkey: Config.Sessions is required")
	}
	if cfg.DB == nil {
		return errors.New("rastrillo/passkey: Config.DB is required")
	}
	return nil
}
