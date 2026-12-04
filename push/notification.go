package push

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// wire is the verb's body. The field names are the wire.
type wire struct {
	DeviceToken string          `json:"device_token"`
	Topic       string          `json:"topic"`
	PushType    string          `json:"push_type"`
	Priority    int             `json:"priority"`
	CollapseID  string          `json:"collapse_id,omitempty"`
	Expiration  int64           `json:"expiration,omitempty"`
	APNsID      string          `json:"apns_id,omitempty"`
	Environment string          `json:"environment"`
	Payload     json.RawMessage `json:"payload"`
}

var (
	canonicalUUID = regexp.MustCompile(
		`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	// bundleID is the platform's rule for a bundle ID: dot-separated
	// parts of letters, digits and hyphens, at least two.
	bundleID = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
)

// body validates note and builds the request, refusing before any round
// trip what the platform would answer 400 to. No message here quotes
// the token or the payload.
func (note Notification) body() ([]byte, error) {
	if err := note.checkToken(); err != nil {
		return nil, err
	}
	if err := note.checkKind(); err != nil {
		return nil, err
	}
	if err := note.checkHeaders(); err != nil {
		return nil, err
	}
	payload, err := compactPayload(note.Payload)
	if err != nil {
		return nil, err
	}
	request := wire{
		DeviceToken: note.Token, Topic: note.Topic, PushType: note.PushType,
		Priority: note.Priority, CollapseID: note.CollapseID, APNsID: note.ID,
		Environment: note.Environment, Payload: payload,
	}
	if !note.Expiration.IsZero() {
		request.Expiration = note.Expiration.Unix()
	}
	return encodeWire(request)
}

// checkToken refuses a token that is not 1 to 1024 hex characters, an
// even number.
func (note Notification) checkToken() error {
	if note.Token == "" || len(note.Token) > maxTokenHex ||
		len(note.Token)%2 != 0 {
		return errors.New("rastrillo/push: the device token must be " +
			"1 to 1024 hex characters, an even number")
	}
	if _, err := hex.DecodeString(note.Token); err != nil {
		return errors.New("rastrillo/push: the device token is not hex")
	}
	return nil
}

// checkKind refuses a topic, push type or priority the platform would.
func (note Notification) checkKind() error {
	bundle := strings.TrimSuffix(note.Topic, liveActivitySuffix)
	if !bundleID.MatchString(bundle) || isLiveActivityTopic(bundle) {
		return errors.New("rastrillo/push: the topic is not a bundle ID, " +
			"or a bundle ID and .push-type.liveactivity")
	}
	switch note.PushType {
	case "alert", "background", "liveactivity":
	default:
		return fmt.Errorf("rastrillo/push: push type %q is not alert, "+
			"background or liveactivity", note.PushType)
	}
	if isLiveActivityTopic(note.Topic) != (note.PushType == "liveactivity") {
		return errors.New("rastrillo/push: a liveactivity push goes " +
			"to a topic ending .push-type.liveactivity, and no other does")
	}
	if note.Priority != 5 && note.Priority != 10 {
		return fmt.Errorf("rastrillo/push: priority %d is not 5 or 10",
			note.Priority)
	}
	if note.PushType == "background" && note.Priority == 10 {
		return errors.New("rastrillo/push: Apple refuses a " +
			"background push at priority 10; use 5")
	}
	return nil
}

// checkHeaders refuses a collapse id, id or environment the platform
// would.
func (note Notification) checkHeaders() error {
	if len(note.CollapseID) > maxCollapse {
		return fmt.Errorf("rastrillo/push: the collapse id is over %d "+
			"bytes", maxCollapse)
	}
	if note.ID != "" && !canonicalUUID.MatchString(note.ID) {
		return errors.New("rastrillo/push: the id must be a " +
			"lowercase UUID, or empty")
	}
	if note.Environment != "production" && note.Environment != "development" {
		return errors.New("rastrillo/push: the environment must be " +
			"production or development")
	}
	return nil
}

// compactPayload is the payload as sent: compacted, a JSON object, at
// most maxPayload bytes.
func compactPayload(raw []byte) ([]byte, error) {
	var payload bytes.Buffer
	if json.Compact(&payload, raw) != nil ||
		!bytes.HasPrefix(payload.Bytes(), []byte("{")) {
		// json.Compact's own error names a character of the payload.
		return nil, errors.New("rastrillo/push: the payload is not a JSON " +
			"object")
	}
	if payload.Len() > maxPayload {
		return nil, fmt.Errorf("rastrillo/push: the payload is %d bytes, "+
			"over Apple's %d", payload.Len(), maxPayload)
	}
	return payload.Bytes(), nil
}

// encodeWire is the request's JSON. Not json.Marshal: it rewrites <, >
// and & in the payload as \u003c and so on, the same JSON but up to six
// times the bytes, which could carry a payload that fits past the
// platform's 4096.
func encodeWire(request wire) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(request); err != nil {
		return nil, errors.New("rastrillo/push: the notification could not " +
			"be encoded")
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}
