package crypto

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"testing"
)

// The corruption properties of the spec's section 7. A rejection oracle
// may speak only of a specified corruption of a fixed valid object: a
// fuzzer that edits freely can build another object that is valid in
// its own right, since anybody can seal to a public key. So these
// tests, and the fuzz targets seeded from them, flip one bit, cut the
// object short or add one byte, and nothing else.

const (
	flipABit = iota
	cutShort
	addAByte
	corruptionKinds
)

// corruptedV2 applies one specified corruption to a copy of valid. The
// result always differs from valid. It is false where the corruption
// does not exist: nothing can be flipped in or cut from no bytes.
func corruptedV2(
	valid []byte, kind uint8, position uint32, value byte,
) ([]byte, bool) {
	switch kind % corruptionKinds {
	case flipABit:
		if len(valid) == 0 {
			return nil, false
		}
		bit := int(position % uint32(len(valid)*8))
		changed := bytes.Clone(valid)
		changed[bit/8] ^= 1 << (bit % 8)
		return changed, true
	case cutShort:
		if len(valid) == 0 {
			return nil, false
		}
		return bytes.Clone(valid[:position%uint32(len(valid))]), true
	default:
		return append(bytes.Clone(valid), value), true
	}
}

func describeCorruptionV2(kind uint8, position uint32, value byte) string {
	switch kind % corruptionKinds {
	case flipABit:
		return fmt.Sprintf("bit %d flipped", position)
	case cutShort:
		return fmt.Sprintf("cut to %d bytes", position)
	default:
		return fmt.Sprintf("byte %02x added", value)
	}
}

// exhaustiveV2 says whether to try every corruption or a spread of
// them. Every one is close to a million opens and verifications, three
// and a half minutes of one core, so a plain go test takes a few
// hundred from each object, evenly, and RASTRILLO_CRYPTO_EXHAUSTIVE=1
// takes all.
func exhaustiveV2() bool {
	return os.Getenv("RASTRILLO_CRYPTO_EXHAUSTIVE") == "1"
}

// spreadV2 is the step between the corruptions tried out of total: 1
// when exhaustive, else an odd step that leaves about wanted of them.
// Odd, so that the bit flipped moves through all eight of a byte.
func spreadV2(total, wanted int) int {
	if exhaustiveV2() || total <= wanted {
		return 1
	}
	return (total / wanted) | 1
}

// eachCorruptionV2 calls try with every specified corruption of valid,
// or a spread of them, on as many goroutines as there are processors.
// It returns how many it tried.
func eachCorruptionV2(
	t *testing.T, valid []byte, try func(what string, changed []byte),
) int {
	t.Helper()
	type corruption struct {
		kind     uint8
		position uint32
		value    byte
	}
	var all []corruption
	bits := len(valid) * 8
	for bit := 0; bit < bits; bit += spreadV2(bits, 600) {
		all = append(all, corruption{flipABit, uint32(bit), 0})
	}
	for length := 0; length < len(valid); length += spreadV2(len(valid), 300) {
		all = append(all, corruption{cutShort, uint32(length), 0})
	}
	for value := 0; value < 256; value += spreadV2(256, 16) {
		all = append(all, corruption{addAByte, 0, byte(value)})
	}
	workers := runtime.GOMAXPROCS(0)
	done := make(chan struct{}, workers)
	for worker := range workers {
		go func() {
			defer func() { done <- struct{}{} }()
			for index := worker; index < len(all); index += workers {
				chosen := all[index]
				changed, ok := corruptedV2(valid, chosen.kind,
					chosen.position, chosen.value)
				if !ok {
					continue
				}
				try(describeCorruptionV2(chosen.kind, chosen.position,
					chosen.value), changed)
			}
		}()
	}
	for range workers {
		<-done
	}
	return len(all)
}

// openMustRefuseV2 holds OpenV2 to a corrupted envelope: unsupported if
// the corruption reached the tag, and the one opaque error otherwise.
func openMustRefuseV2(
	t *testing.T, key *BoxKey, vector goldenSealV2, aad, changed []byte,
	what string,
) {
	want := errOpenV2
	if len(changed) >= 2 && !hasTagV2(changed, SuiteSeal) {
		want = ErrUnsupportedV2
	}
	opened, err := OpenV2(key, vector.Context, aad, changed)
	if err != want || opened != nil {
		t.Errorf("%s, %s: OpenV2 gave %x and %v, want %v", vector.Name,
			what, opened, err, want)
	}
}

// TestOpenV2RefusesEveryCorruptionOfEveryGoldenEnvelope is #419's fix
// stated as a property: no bit of a v2 envelope can change, and no
// byte go or come, and the envelope still open.
func TestOpenV2RefusesEveryCorruptionOfEveryGoldenEnvelope(t *testing.T) {
	golden := loadGoldenV2(t)
	tried := 0
	for _, vector := range golden.Seal {
		key := golden.boxKey(t, vector.Recipient)
		aad := unhex(t, vector.AAD)
		sealed := unhex(t, vector.Sealed)
		if _, err := OpenV2(key, vector.Context, aad, sealed); err != nil {
			t.Fatalf("%s: the envelope itself: %v", vector.Name, err)
		}
		tried += eachCorruptionV2(t, sealed,
			func(what string, changed []byte) {
				openMustRefuseV2(t, key, vector, aad, changed, what)
			})
	}
	t.Logf("%d corruptions of %d envelopes, all refused unless a line "+
		"above says otherwise (exhaustive: %v)", tried, len(golden.Seal),
		exhaustiveV2())
}

// TestVerifyV2RefusesEveryCorruptionOfEveryGoldenSignature: the same
// for a signature, for the message it signs and for the key's encoding.
func TestVerifyV2RefusesEveryCorruptionOfEveryGoldenSignature(
	t *testing.T,
) {
	golden := loadGoldenV2(t)
	tried := 0
	for _, vector := range golden.Sign {
		parts := signedPartsV2(t, golden, vector)
		if !VerifyV2(parts[keyPart], vector.Context, parts[messagePart],
			parts[signaturePart]) {
			t.Fatalf("%s: the signature itself is refused", vector.Name)
		}
		for part, name := range signedPartNamesV2 {
			tried += eachCorruptionV2(t, parts[part],
				func(what string, changed []byte) {
					tuple := parts
					tuple[part] = changed
					if VerifyV2(tuple[keyPart], vector.Context,
						tuple[messagePart], tuple[signaturePart]) {
						t.Errorf("%s, the %s with %s: VerifyV2 answered "+
							"true", vector.Name, name, what)
					}
				})
		}
	}
	t.Logf("%d corruptions of %d signatures, their messages and their "+
		"keys, all refused unless a line above says otherwise "+
		"(exhaustive: %v)", tried, len(golden.Sign), exhaustiveV2())
}

const (
	signaturePart = iota
	messagePart
	keyPart
	signedPartCount
)

var signedPartNamesV2 = [signedPartCount]string{
	"signature", "message", "key",
}

// signedPartsV2 is the three byte strings VerifyV2 takes for one golden
// signature, in the order of the constants above.
func signedPartsV2(
	t testing.TB, golden *goldenV2, vector goldenSignV2,
) [signedPartCount][]byte {
	t.Helper()
	return [signedPartCount][]byte{
		signaturePart: unhex(t, vector.Signature),
		messagePart:   unhex(t, vector.Message),
		keyPart:       golden.signKey(t, vector.Key).Public(),
	}
}

// TestVerifyV2RefusesEveryOtherContext: the last corruption of section
// 7's list, the wrong context, as the near misses of the right one.
func TestVerifyV2RefusesEveryOtherContext(t *testing.T) {
	golden := loadGoldenV2(t)
	for _, vector := range golden.Sign {
		parts := signedPartsV2(t, golden, vector)
		for _, context := range otherContextsV2(vector.Context) {
			if VerifyV2(parts[keyPart], context, parts[messagePart],
				parts[signaturePart]) {
				t.Errorf("%s: VerifyV2 answered true under context %q",
					vector.Name, context)
			}
		}
	}
}

// otherContextsV2 are contexts near context and never equal to it:
// each character in turn changed for the next printable one, a
// character dropped from either end and one added at either end.
func otherContextsV2(context string) []string {
	others := []string{context[1:], context[:len(context)-1]}
	if len(context) < maxContextV2 {
		others = append(others, context+"/", "/"+context)
	}
	for index := range len(context) {
		changed := []byte(context)
		changed[index] = 0x21 + (changed[index]-0x21+1)%(0x7e-0x21+1)
		others = append(others, string(changed))
	}
	return others
}
