package bundle

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
)

const stickContext = "ArkNAS stick v1\n"

// Stick describes the image of a whole boot stick. What is signed is the text of it, so that
// nothing of it is read before the signature was checked.
type Stick struct {
	Version string `json:"version"`
	Build   int64  `json:"build"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

type signedStick struct {
	Text string    `json:"stick"`
	Sig  Signature `json:"signature"`
}

// SignStick makes the small file that belongs to an image.
func SignStick(s Stick, release ed25519.PrivateKey, serial uint32, cert []byte) ([]byte, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return json.Marshal(signedStick{string(b), Signature{serial, release.Public().(ed25519.PublicKey), cert, ed25519.Sign(release, append([]byte(stickContext), b...))}})
}

// VerifyStick checks that file.
func VerifyStick(file []byte, t Trust) (Stick, error) {
	var x signedStick
	var s Stick
	if len(file) > maxMeta || json.Unmarshal(file, &x) != nil {
		return s, errors.New("the signature can't be read")
	}
	if err := x.Sig.trusted(t); err != nil {
		return s, err
	}
	if !ed25519.Verify(x.Sig.Key, append([]byte(stickContext), x.Text...), x.Sig.FileSig) {
		return s, errors.New("the signature doesn't match")
	}
	if err := json.Unmarshal([]byte(x.Text), &s); err != nil {
		return s, err
	}
	if b, err := hex.DecodeString(s.SHA256); err != nil || len(b) != 32 || s.Size <= 0 || s.Size%512 != 0 {
		return s, errors.New("the description of the image is invalid")
	}
	return s, nil
}
