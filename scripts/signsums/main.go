// signsums signs a release's SHA256SUMS for the in-app updater (internal/update).
//
//	go run ./scripts/signsums -keygen KEYFILE   new key pair: the private key goes to KEYFILE
//	                                            (mode 0600), the public key is printed
//	UPDATE_SIGNING_KEY=... go run ./scripts/signsums SHA256SUMS
//	                                            writes SHA256SUMS.sig
//
// The private key is the base64 Ed25519 seed; it lives only in the UPDATE_SIGNING_KEY secret of
// the GitHub repository (and offline with the maintainer). Never commit it.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

func main() {
	if err := signOrKeygen(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "signsums:", err)
		os.Exit(1)
	}
}

func signOrKeygen(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "-keygen":
		return keygen(args[1])
	case len(args) == 1:
		return sign(args[0])
	}
	return errors.New("usage: signsums -keygen KEYFILE | signsums SHA256SUMS")
}

func keygen(keyFile string) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	seed := base64.StdEncoding.EncodeToString(priv.Seed())
	if err := os.WriteFile(keyFile, []byte(seed+"\n"), 0o600); err != nil {
		return err
	}
	fmt.Println(base64.StdEncoding.EncodeToString(pub))
	return nil
}

func sign(sumsFile string) error {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("UPDATE_SIGNING_KEY")))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("UPDATE_SIGNING_KEY is missing or not a base64 Ed25519 seed")
	}
	sums, err := os.ReadFile(sumsFile)
	if err != nil {
		return err
	}
	sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), sums)
	return os.WriteFile(sumsFile+".sig", []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644)
}
