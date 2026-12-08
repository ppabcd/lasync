package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestNewerComparesNumbersNotText(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.10.0", "1.2.0", true},
		{"1.0.1", "1.0.0", true},
		{"1.0.0", "1.0.0", false},
		{"0.9.9", "1.0.0", false},
		{"v2.0.0", "1.9.9", true},
		{"1.0.0", "dev", true},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestReleasePicksThisPlatformsInstaller(t *testing.T) {
	gr := ghRelease{Tag: "v1.2.0", Assets: []asset{
		{Name: "LaSync-1.2.0-mac.dmg"}, {Name: "LaSync-1.2.0-windows-setup.exe"},
		{Name: "lansync-1.2.0-linux-arm64.tar.gz"}, {Name: "lansync-1.2.0-linux-amd64.tar.gz"},
		{Name: "SHA256SUMS"}, {Name: "SHA256SUMS.sig"},
	}}
	for _, c := range [][3]string{
		{"darwin", "arm64", "LaSync-1.2.0-mac.dmg"},
		{"windows", "amd64", "LaSync-1.2.0-windows-setup.exe"},
		{"linux", "amd64", "lansync-1.2.0-linux-amd64.tar.gz"},
	} {
		r, err := fromGitHub(gr, c[0], c[1])
		if err != nil || r.asset.Name != c[2] || r.Version != "1.2.0" {
			t.Errorf("%s/%s: got %q %v", c[0], c[1], r.asset.Name, err)
		}
	}
}

func TestUnsignedReleaseIsRefused(t *testing.T) {
	gr := ghRelease{Tag: "v1.2.0", Assets: []asset{{Name: "LaSync-1.2.0-mac.dmg"}}}
	if _, err := fromGitHub(gr, "darwin", "arm64"); err == nil {
		t.Fatal("a release without SHA256SUMS.sig must not be installable")
	}
}

func TestSignatureAndHashAreBothChecked(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	publicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { publicKey = PublicKey })

	file := filepath.Join(t.TempDir(), "LaSync-1.2.0-mac.dmg")
	os.WriteFile(file, []byte("the real installer"), 0o644)
	h := sha256.Sum256([]byte("the real installer"))
	sums := []byte(fmt.Sprintf("%s  LaSync-1.2.0-mac.dmg\n", hex.EncodeToString(h[:])))
	sig := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums)))

	want, err := verifySums(sums, sig, "LaSync-1.2.0-mac.dmg")
	if err != nil || checkFile(file, want) != nil {
		t.Fatalf("a correctly signed release must verify: %v", err)
	}
	tampered := append([]byte("0"), sums[1:]...)
	if _, err := verifySums(tampered, sig, "LaSync-1.2.0-mac.dmg"); err == nil {
		t.Fatal("a changed SHA256SUMS must fail the signature")
	}
	os.WriteFile(file, []byte("something else"), 0o644)
	if checkFile(file, want) == nil {
		t.Fatal("a changed installer must fail the hash")
	}
}
