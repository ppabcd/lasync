package update

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// PublicKey verifies release signatures (base64 Ed25519). Its private half is the
// UPDATE_SIGNING_KEY secret of the GitHub repository; see scripts/signsums.
const PublicKey = "yM9cR0Z+n/KOFrpGLRP9L6paFyDhXvHKgKWC0ZOWtMQ="

var publicKey = PublicKey // replaced in tests

// verifySums checks the signature over SHA256SUMS and returns the expected hash of name.
func verifySums(sums, sig []byte, name string) (string, error) {
	pub, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return "", errors.New("this build has no update key")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || !ed25519.Verify(pub, sums, raw) {
		return "", errors.New("the update's signature is not valid; not installing it")
	}
	return hashFor(sums, name)
}

// hashFor finds name in a sha256sum-style list ("<hex>  <name>").
func hashFor(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("%s is not listed in SHA256SUMS", name)
}

// checkFile compares a downloaded file with the expected SHA-256.
func checkFile(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return errors.New("the downloaded update is damaged (checksum mismatch); not installing it")
	}
	return nil
}
