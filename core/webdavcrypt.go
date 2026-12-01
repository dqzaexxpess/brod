package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"golang.org/x/crypto/argon2"
)

// Шифрование копии, уходящей в WebDAV. Копия содержит пароли и ключи собственных серверов, а WebDAV-сервер чужой (облако, NAS у друга),
// поэтому при заданной парольной фразе на сервер уходит не JSON копии, а конверт: AES-256-GCM, ключ из фразы через Argon2id со случайной
// солью. Фраза хранится в базе демона под webdav.passphrase (не входит ни в настройки, ни в копию, ни в отчёт) и на сервер не попадает.
// Без фразы поведение прежнее (открытый JSON).

const (
	setWebDAVPassphrase = "webdav.passphrase"

	backupEncVersion = 1
	backupEncAAD     = "brod-backup-enc-v1"

	// параметры Argon2id при шифровании; при расшифровке принимаются только значения не выше пределов (файл на сервере может быть подложен)
	argonTime    = 3
	argonMemKiB  = 64 * 1024
	argonThreads = 2
	argonMaxTime = 8
	argonMaxMem  = 256 * 1024
	argonMaxThr  = 8
)

// ErrNeedPassphrase — файл на сервере зашифрован, а парольной фразы нет (ни сохранённой, ни переданной).
var ErrNeedPassphrase = errors.New("копия на сервере зашифрована: нужна парольная фраза")

type backupEnvelope struct {
	Enc   int    `json:"brod_enc"`
	KDF   string `json:"kdf"`
	T     uint32 `json:"t"`
	M     uint32 `json:"m"` // КиБ
	P     uint8  `json:"p"`
	Salt  string `json:"salt"`
	Nonce string `json:"nonce"`
	CT    string `json:"ct"`
}

func deriveBackupKey(pass string, salt []byte, t, m uint32, p uint8) []byte {
	return argon2.IDKey([]byte(pass), salt, t, m, p, 32)
}

// encryptBackup шифрует копию фразой.
func encryptBackup(plain []byte, pass string) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher(deriveBackupKey(pass, salt, argonTime, argonMemKiB, argonThreads))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	env := backupEnvelope{
		Enc: backupEncVersion, KDF: "argon2id", T: argonTime, M: argonMemKiB, P: argonThreads,
		Salt:  base64.StdEncoding.EncodeToString(salt),
		Nonce: base64.StdEncoding.EncodeToString(nonce),
		CT:    base64.StdEncoding.EncodeToString(gcm.Seal(nil, nonce, plain, []byte(backupEncAAD))),
	}
	return json.Marshal(env)
}

// isEncryptedBackup — это конверт шифрования, а не открытая копия.
func isEncryptedBackup(body []byte) (backupEnvelope, bool) {
	var env backupEnvelope
	if json.Unmarshal(body, &env) != nil || env.Enc == 0 || env.CT == "" {
		return env, false
	}
	return env, true
}

// decryptBackup расшифровывает конверт; неверная фраза и повреждённый файл неразличимы (GCM не пройдёт проверку).
func decryptBackup(env backupEnvelope, pass string) ([]byte, error) {
	if env.Enc != backupEncVersion || env.KDF != "argon2id" {
		return nil, fmt.Errorf("%w: копия зашифрована неизвестным способом", ErrInvalid)
	}
	if env.T == 0 || env.T > argonMaxTime || env.M < 1024 || env.M > argonMaxMem || env.P == 0 || env.P > argonMaxThr {
		return nil, fmt.Errorf("%w: параметры шифрования копии вне допустимых", ErrInvalid)
	}
	salt, e1 := base64.StdEncoding.DecodeString(env.Salt)
	nonce, e2 := base64.StdEncoding.DecodeString(env.Nonce)
	ct, e3 := base64.StdEncoding.DecodeString(env.CT)
	if e1 != nil || e2 != nil || e3 != nil || len(salt) < 8 {
		return nil, fmt.Errorf("%w: файл копии повреждён", ErrInvalid)
	}
	blk, err := aes.NewCipher(deriveBackupKey(pass, salt, env.T, env.M, env.P))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("%w: файл копии повреждён", ErrInvalid)
	}
	plain, err := gcm.Open(nil, nonce, ct, []byte(backupEncAAD))
	if err != nil {
		return nil, fmt.Errorf("%w: неверная парольная фраза или файл копии повреждён", ErrInvalid)
	}
	return plain, nil
}
