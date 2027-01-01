package passkey

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"time"

	"amadan.net/rastrillo/rastrillo/webauthn"
)

// Anyone may begin to sign in with a passkey, so a challenge for that is not
// stored: it says itself when it ends, and is sealed with a key of the app's.
// When a registered passkey has signed one it is written down as spent. What
// the other pairs hand out is stored when it is made, since only somebody
// signed in, or halfway there, can ask.

// discoverPurpose is what the discover pair calls its ceremony.
const discoverPurpose = "discover"

const (
	nonceSize  = 16
	sealedSize = nonceSize + 8 + sha256.Size
	// skew is how far the clocks of two of the app's processes may differ.
	skew = time.Minute
	// maxCredentialID is the longest id an authenticator may give.
	maxCredentialID = 1023
)

var (
	errNotOurs = errors.New("the challenge is not one this app made")
	errExpired = errors.New("challenge expired")
	errSpent   = errors.New("already-used challenge")
)

// seal is nonce, when the challenge ends, and the proof that the app said so.
func seal(key, nonce []byte, expires time.Time) []byte {
	body := binary.BigEndian.AppendUint64(
		slices.Clone(nonce), uint64(expires.Unix()))
	proof := hmac.New(sha256.New, key)
	proof.Write([]byte("rastrillo/passkey discover v1"))
	proof.Write(body)
	return proof.Sum(body)
}

// newSealed is a challenge that nothing is stored for.
func (handlers *Handlers) newSealed(ctx context.Context) ([]byte, error) {
	key, err := handlers.discoverKey(ctx)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return seal(key, nonce, handlers.now().Add(challengeTTL)), nil
}

// endOf is when a challenge that newSealed made ends, or why it is refused.
func (handlers *Handlers) endOf(
	ctx context.Context, challenge []byte,
) (time.Time, error) {
	if len(challenge) != sealedSize {
		return time.Time{}, errNotOurs
	}
	key, err := handlers.discoverKey(ctx)
	if err != nil {
		return time.Time{}, databaseError{err}
	}
	nonce := challenge[:nonceSize]
	expires := time.Unix(int64(binary.BigEndian.Uint64(
		challenge[nonceSize:])), 0)
	if !hmac.Equal(challenge, seal(key, nonce, expires)) {
		return time.Time{}, errNotOurs
	}
	now := handlers.now()
	// The app makes none that last longer, so this one was made by somebody
	// who read the key, in a backup say.
	if expires.After(now.Add(challengeTTL + skew)) {
		return time.Time{}, errNotOurs
	}
	if now.After(expires) {
		return time.Time{}, errExpired
	}
	return expires, nil
}

// spend records that a passkey has signed a sealed challenge, and is errSpent
// if one had already. The statement looks at the time again, by the clock
// Sweep goes by: a request can wait here until after its challenge has ended
// and been swept.
func (handlers *Handlers) spend(
	ctx context.Context, challenge []byte,
) error {
	expires, err := handlers.endOf(ctx, challenge)
	if err != nil {
		return err
	}
	done, err := handlers.cfg.DB.ExecContext(ctx, `INSERT OR IGNORE INTO
		passkey_discover_spent (challenge, expires)
		SELECT ?, ? WHERE unixepoch() <= ?`,
		hex.EncodeToString(challenge), expires.Unix(), expires.Unix())
	if err != nil {
		return databaseError{err}
	}
	if stored, err := done.RowsAffected(); err != nil {
		return databaseError{err}
	} else if stored == 0 {
		return errSpent
	}
	return nil
}

// credential is the one with id, and whose it is: subject's, unless subject
// is empty.
func (handlers *Handlers) credential(
	ctx context.Context, subject string, id []byte,
) (owner string, stored webauthn.Credential, err error) {
	if len(id) > maxCredentialID {
		return "", stored, errors.New("credential id is too long")
	}
	stored.ID = id
	err = handlers.cfg.DB.QueryRowContext(ctx, `SELECT subject, public_key,
		sign_count FROM passkey_credentials
		WHERE id = ? AND (subject = ? OR ? = '')`,
		hex.EncodeToString(id), subject, subject).
		Scan(&owner, &stored.PublicKey, &stored.SignCount)
	if errors.Is(err, sql.ErrNoRows) {
		return "", stored, errors.New("unknown credential")
	}
	if err != nil {
		return "", stored, databaseError{err}
	}
	return owner, stored, nil
}

// record keeps what an assertion that holds has used: a sealed challenge, if
// it was discover's, and the credential's counter. It goes on if whoever
// asked has gone.
func (handlers *Handlers) record(
	ctx context.Context, purpose string, challenge, credential []byte,
	assertion webauthn.Assertion,
) error {
	ctx = context.WithoutCancel(ctx)
	if purpose == discoverPurpose {
		if err := handlers.spend(ctx, challenge); err != nil {
			return err
		}
	}
	_, err := handlers.cfg.DB.ExecContext(ctx, `UPDATE passkey_credentials
		SET sign_count = ?, backup_state = ?, last_used_at = ?
		WHERE id = ?`, assertion.SignCount, boolInt(assertion.BackupState),
		time.Now().UTC().Format(time.RFC3339),
		hex.EncodeToString(credential))
	if err != nil {
		return databaseError{err}
	}
	return nil
}

// databaseError is one that is not the fault of whoever asked.
type databaseError struct{ error }

// refuseChallenge answers an error of challengeFor, credential or record.
// Anyone can ask and leave, and a query that stops for that is no failure.
// One that fails for another reason is, though they have left.
func (handlers *Handlers) refuseChallenge(
	response http.ResponseWriter, request *http.Request, err error,
) {
	var ours databaseError
	if errors.As(err, &ours) {
		if request.Context().Err() == context.Canceled &&
			errors.Is(ours.error, context.Canceled) {
			writeJSON(response, http.StatusServiceUnavailable,
				map[string]string{"error": "something went wrong"})
			return
		}
		handlers.fail(response, "check assertion", err)
		return
	}
	handlers.badRequest(response, request, err)
}

// challengeFor is the challenge a posted assertion answers, if it was made
// for subject and purpose. Every kind but discover's is used up by this.
func (handlers *Handlers) challengeFor(
	ctx context.Context, clientDataJSON []byte, subject, purpose string,
) ([]byte, error) {
	if purpose != discoverPurpose {
		return handlers.takeChallenge(clientDataJSON, subject, purpose)
	}
	challenge, err := challengeIn(clientDataJSON)
	if err != nil {
		return nil, err
	}
	_, err = handlers.endOf(ctx, challenge)
	return challenge, err
}

// discoverKey is the key all the app's processes seal with. The first to
// need it makes it. An error is not remembered, so the next request tries
// again.
func (handlers *Handlers) discoverKey(ctx context.Context) ([]byte, error) {
	handlers.keyLock.Lock()
	defer handlers.keyLock.Unlock()
	if handlers.key != nil {
		return handlers.key, nil
	}
	ctx = context.WithoutCancel(ctx)
	key, err := handlers.storedKey(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		if err := handlers.makeKey(ctx); err != nil {
			return nil, err
		}
		key, err = handlers.storedKey(ctx)
	}
	if err != nil {
		return nil, err
	}
	if len(key) != sha256.Size {
		return nil, errors.New("rastrillo/passkey: the key in " +
			"passkey_discover_key is not 32 bytes long")
	}
	handlers.key = key
	return key, nil
}

func (handlers *Handlers) storedKey(
	ctx context.Context,
) (key []byte, err error) {
	err = handlers.cfg.DB.QueryRowContext(ctx, `SELECT key
		FROM passkey_discover_key WHERE id = 1`).Scan(&key)
	return key, err
}

// makeKey stores a key, unless another process just has.
func (handlers *Handlers) makeKey(ctx context.Context) error {
	key, err := webauthn.NewChallenge()
	if err != nil {
		return err
	}
	_, err = handlers.cfg.DB.ExecContext(ctx, `INSERT INTO
		passkey_discover_key (id, key) VALUES (1, ?)
		ON CONFLICT (id) DO NOTHING`, key)
	return err
}

// beginDiscover hands a challenge to somebody nobody knows yet.
func (handlers *Handlers) beginDiscover(
	response http.ResponseWriter, request *http.Request,
) {
	challenge, err := handlers.newSealed(request.Context())
	if err != nil {
		handlers.fail(response, "challenge", err)
		return
	}
	writeChallenge(response, challenge)
}
