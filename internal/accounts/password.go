package accounts

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// Parámetros de argon2id para os contrasinais novos: os mínimos de OWASP
// (19 MiB, 2 pasadas, 1 fío), pensados para servidores pequenos. Se se
// cambian, os hashes vellos seguen valendo e rehashéanse ao entrar.
const (
	argonMemory  = 19 * 1024 // KiB
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16

	// Límite para os hashes importados (SFTPGo usa 64 MiB): evita que un
	// hash con parámetros desmesurados esgote a memoria.
	maxArgonMemory = 256 * 1024
)

var errUnknownHash = errors.New("formato de hash descoñecido")

// hashSlots limita os cálculos de hash simultáneos: cada un de argon2id
// reserva argonMemory (ou o do hash importado).
var hashSlots = make(chan struct{}, 2)

func withSlot[T any](f func() T) T {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return f()
}

// HashPassword devolve o hash argon2id en formato PHC:
// $argon2id$v=19$m=19456,t=2,p=1$<sal>$<hash> (base64 sen recheo), o mesmo
// formato ca SFTPGo.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := withSlot(func() []byte {
		return argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	})
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword comproba password contra un hash de HashPassword (p. ex. o
// contrasinal dunha ligazón pública).
func VerifyPassword(hash, password string) bool {
	ok, _, err := verifyPassword(hash, password)
	return err == nil && ok
}

// verifyPassword comproba password contra hash. rehash indica que o hash é
// correcto pero non usa o algoritmo ou os parámetros actuais.
func verifyPassword(hash, password string) (ok, rehash bool, err error) {
	switch {
	case strings.HasPrefix(hash, "$argon2id$"):
		p, err := parseArgon2id(hash)
		if err != nil {
			return false, false, err
		}
		key := withSlot(func() []byte {
			return argon2.IDKey([]byte(password), p.salt, p.time, p.memory, p.threads, uint32(len(p.key)))
		})
		ok := subtle.ConstantTimeCompare(key, p.key) == 1
		current := p.memory == argonMemory && p.time == argonTime && p.threads == argonThreads &&
			len(p.salt) == argonSaltLen && len(p.key) == argonKeyLen
		return ok, ok && !current, nil
	case strings.HasPrefix(hash, "$2a$"), strings.HasPrefix(hash, "$2b$"), strings.HasPrefix(hash, "$2y$"):
		// bcrypt: o algoritmo por defecto de SFTPGo.
		err := withSlot(func() error { return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) })
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return false, false, nil
		}
		if err != nil {
			return false, false, err
		}
		return true, true, nil
	default:
		return false, false, errUnknownHash
	}
}

type argonParams struct {
	memory, time uint32
	threads      uint8
	salt, key    []byte
}

func parseArgon2id(hash string) (*argonParams, error) {
	// "", "argon2id", "v=19", "m=…,t=…,p=…", sal, hash
	parts := strings.Split(hash, "$")
	if len(parts) != 6 {
		return nil, errUnknownHash
	}
	var v int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return nil, fmt.Errorf("argon2id: versión non soportada %q", parts[2])
	}
	p := &argonParams{}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.time, &p.threads); err != nil {
		return nil, fmt.Errorf("argon2id: parámetros %q: %w", parts[3], err)
	}
	if p.memory == 0 || p.memory > maxArgonMemory || p.time == 0 || p.time > 16 || p.threads == 0 {
		return nil, fmt.Errorf("argon2id: parámetros fóra de rango %q", parts[3])
	}
	b64 := base64.RawStdEncoding
	var err error
	if p.salt, err = b64.DecodeString(parts[4]); err != nil || len(p.salt) < 8 {
		return nil, fmt.Errorf("argon2id: sal non válida")
	}
	if p.key, err = b64.DecodeString(parts[5]); err != nil || len(p.key) < 16 || len(p.key) > 128 {
		return nil, fmt.Errorf("argon2id: hash non válido")
	}
	return p, nil
}

// dummyHash úsase cando o usuario non existe, para que a resposta tarde o
// mesmo e non revele que nomes existen.
var dummyHash = func() string {
	h, err := HashPassword("syncply-usuario-inexistente")
	if err != nil {
		panic(err)
	}
	return h
}()
