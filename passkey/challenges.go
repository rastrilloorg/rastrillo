package passkey

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"amadan.net/rastrillo/rastrillo/webauthn"
)

// begin mints, stores and returns a ceremony challenge for subject.
func (handlers *Handlers) begin(
	response http.ResponseWriter, subject, purpose string,
) {
	challenge, err := webauthn.NewChallenge()
	if err != nil {
		handlers.fail(response, "challenge", err)
		return
	}
	_, err = handlers.cfg.DB.Exec(`INSERT INTO passkey_challenges
		(challenge, subject, purpose, expires_at) VALUES (?, ?, ?, ?)`,
		hex.EncodeToString(challenge), subject, purpose,
		time.Now().Add(challengeTTL).UTC().Format(time.RFC3339))
	if err != nil {
		handlers.fail(response, "store challenge", err)
		return
	}
	writeChallenge(response, challenge)
}

func writeChallenge(response http.ResponseWriter, challenge []byte) {
	writeJSON(response, http.StatusOK, map[string]string{
		"challenge": base64.RawURLEncoding.EncodeToString(challenge),
	})
}

// challengeIn is the challenge the posted ceremony answers. It arrives
// inside clientDataJSON, where the authenticator's signature covers it.
func challengeIn(clientDataJSON []byte) ([]byte, error) {
	var clientData struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(clientDataJSON, &clientData); err != nil {
		return nil, errors.New("unreadable clientDataJSON")
	}
	challenge, err := base64.RawURLEncoding.DecodeString(
		clientData.Challenge)
	if err != nil || len(challenge) == 0 {
		return nil, errors.New("unreadable challenge")
	}
	return challenge, nil
}

// takeChallenge consumes the posted ceremony's challenge row — single
// use by construction (DELETE ... RETURNING) — and checks it was
// minted for this subject, this purpose, and hasn't expired.
func (handlers *Handlers) takeChallenge(
	clientDataJSON []byte, subject, purpose string,
) ([]byte, error) {
	challenge, err := challengeIn(clientDataJSON)
	if err != nil {
		return nil, err
	}
	var gotSubject, gotPurpose, expires string
	err = handlers.cfg.DB.QueryRow(`DELETE FROM passkey_challenges
		WHERE challenge = ? RETURNING subject, purpose, expires_at`,
		hex.EncodeToString(challenge)).Scan(
		&gotSubject, &gotPurpose, &expires)
	if err != nil {
		return nil, errors.New("unknown or already-used challenge")
	}
	ends, err := time.Parse(time.RFC3339, expires)
	if err != nil || time.Now().After(ends) {
		return nil, errExpired
	}
	if gotSubject != subject || gotPurpose != purpose {
		return nil, errors.New("challenge was minted for someone else")
	}
	return challenge, nil
}
