package accounts

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

func TestHashPassword(t *testing.T) {
	h, err := HashPassword("segredo longo")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("formato: %s", h)
	}
	h2, _ := HashPassword("segredo longo")
	if h == h2 {
		t.Fatal("sal repetida")
	}
	if ok, rehash, err := verifyPassword(h, "segredo longo"); !ok || rehash || err != nil {
		t.Fatalf("correcto: %v %v %v", ok, rehash, err)
	}
	if ok, _, _ := verifyPassword(h, "segredo longO"); ok {
		t.Fatal("aceptou un contrasinal incorrecto")
	}
}

// sftpgoArgon2id fai un hash coma o de SFTPGo (alexedwards/argon2id cos
// seus parámetros por defecto: 64 MiB, t=1, p=2).
func sftpgoArgon2id(pw string) string {
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(pw), salt, 1, 65536, 2, 32)
	b := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=1,p=2$%s$%s", b.EncodeToString(salt), b.EncodeToString(key))
}

func TestVerifyImportedHashes(t *testing.T) {
	bc, _ := bcrypt.GenerateFromPassword([]byte("contrasinal"), bcrypt.MinCost)
	bcY := "$2y$" + string(bc[4:])
	for name, h := range map[string]string{
		"bcrypt $2a$": string(bc),
		"bcrypt $2y$": bcY,
		"argon2id":    sftpgoArgon2id("contrasinal"),
	} {
		ok, rehash, err := verifyPassword(h, "contrasinal")
		if !ok || !rehash || err != nil {
			t.Errorf("%s: %v %v %v", name, ok, rehash, err)
		}
		if ok, _, _ := verifyPassword(h, "outro"); ok {
			t.Errorf("%s: aceptou un contrasinal incorrecto", name)
		}
	}
}

func TestVerifyBadHashes(t *testing.T) {
	good, _ := HashPassword("x")
	parts := strings.Split(good, "$")
	for _, h := range []string{
		"",
		"texto",
		"$pbkdf2-sha256$29000$abc$def",
		"$argon2id$v=18$" + strings.Join(parts[3:], "$"),
		"$argon2id$v=19$m=999999999,t=1,p=1$" + strings.Join(parts[4:], "$"),
		"$argon2id$v=19$m=19456,t=0,p=1$" + strings.Join(parts[4:], "$"),
		"$argon2id$v=19$m=19456,t=2,p=1$!!!$" + parts[5],
		"$argon2id$v=19$m=19456,t=2,p=1$" + parts[4],
	} {
		if ok, _, err := verifyPassword(h, "x"); ok || err == nil {
			t.Errorf("%q: ok=%v err=%v", h, ok, err)
		}
	}
}

func hashBcrypt(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.MinCost)
	return string(h), err
}
