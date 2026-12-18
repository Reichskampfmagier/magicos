package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Пароль и ключ восстановления — заголовок LUKS2 в файле архива, через
// cryptsetup (udisks2 не умеет добавлять ключи). На файле root не нужен, и
// архив при этом может быть открыт: меняются только слоты ключей, данные не
// перешифровываются. Секреты — только через дескрипторы: текущий — fd 3
// (--key-file=/dev/fd/3), новый — stdin. Ни в аргументы, ни в окружение
// они не попадают.
//
// Слот пароля — тот, который открывает пароль; ключ восстановления — любой
// другой слот (он один). Удалить ключ — убрать все слоты, кроме слота
// пароля.

// Ключ восстановления: KeyGroups групп по KeyGroup знаков алфавита Crockford
// base32 (без I, L, O, U — их не спутать), через дефис. 32 знака — 160 бит.
const (
	KeyGroup  = 4
	KeyGroups = 8
	crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ" // алфавит, не секрет
)

// pbkdfPass, pbkdfKey — как растягивать новый пароль (Argon2id, время —
// как при создании) и новый ключ восстановления (Argon2id по умолчанию:
// ключ и так длинный и случайный). Переменные — чтобы тесты шли быстро.
var (
	pbkdfPass = []string{"--pbkdf", "argon2id", "--iter-time", strconv.Itoa(pbkdfTimeMs)}
	pbkdfKey  = []string{"--pbkdf", "argon2id"}
)

var (
	errKeyAsPass  = errors.New("that is the recovery key · enter the password")
	errKeyExists  = errors.New("recovery key already exists")
	errNoKey      = errors.New("no recovery key")
	errSamePass   = errors.New("same as the current password")
	errPassIsKey  = errors.New("password can't look like a recovery key")
	errSlotUnseen = errors.New("can't tell which key slot is the password")
)

// newRecoveryKey — случайный ключ «XXXX-XXXX-…».
func newRecoveryKey() ([]byte, error) {
	raw := make([]byte, KeyGroup*KeyGroups)
	defer clear(raw)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	key := make([]byte, 0, KeyGroups*(KeyGroup+1))
	for i, b := range raw {
		if i > 0 && i%KeyGroup == 0 {
			key = append(key, '-')
		}
		key = append(key, crockford[int(b)%len(crockford)]) // 256 делится на 32: без перекоса
	}
	return key, nil
}

// recoveryForm — набранное как ключ восстановления в точной записи:
// строчные — заглавными, O — 0, I и L — 1, пробелы и дефисы — как угодно.
// Не похоже на ключ — nil.
func recoveryForm(in []byte) []byte {
	var plain []byte
	for _, c := range bytes.ToUpper(in) {
		switch {
		case c == '-' || c == ' ':
			continue
		case c == 'O':
			c = '0'
		case c == 'I' || c == 'L':
			c = '1'
		}
		if !strings.ContainsRune(crockford, rune(c)) {
			clear(plain)
			return nil
		}
		plain = append(plain, c)
	}
	if len(plain) != KeyGroup*KeyGroups {
		clear(plain)
		return nil
	}
	key := make([]byte, 0, KeyGroups*(KeyGroup+1))
	for i, c := range plain {
		if i > 0 && i%KeyGroup == 0 {
			key = append(key, '-')
		}
		key = append(key, c)
	}
	clear(plain)
	return key
}

// looksLikeKey — набранное похоже на ключ восстановления.
func looksLikeKey(in []byte) bool {
	k := recoveryForm(in)
	defer clear(k)
	return k != nil
}

// cryptsetup запускает cryptsetup с секретами: cur — в fd 3, next — в stdin
// (nil — нет). Код 2 — секрет не подошёл (errWrongPass).
func cryptsetup(cur, next []byte, args ...string) (string, error) {
	cmd := exec.Command("cryptsetup", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	feed := func(secret []byte) (*os.File, error) {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		go func() {
			w.Write(secret) // не больше PassLimit знаков: в буфер трубы влезает
			w.Close()
		}()
		return r, nil
	}
	if cur != nil {
		r, err := feed(cur)
		if err != nil {
			return "", err
		}
		defer r.Close()
		cmd.ExtraFiles = []*os.File{r}
	}
	if next != nil {
		r, err := feed(next)
		if err != nil {
			return "", err
		}
		defer r.Close()
		cmd.Stdin = r
	}
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ee.ExitCode() == 2 {
			return out.String(), errWrongPass
		}
		return out.String(), fmt.Errorf("cryptsetup: %s", firstLine(strings.TrimSpace(errb.String())))
	}
	return out.String(), err
}

// keySlots — занятые слоты ключей (из заголовка, без секретов).
func keySlots(archive string) ([]int, error) {
	out, err := cryptsetup(nil, nil, "luksDump", "--dump-json-metadata", archive)
	if err != nil {
		return nil, err
	}
	return parseSlots(out)
}

func parseSlots(dump string) ([]int, error) {
	var meta struct {
		Keyslots map[string]json.RawMessage `json:"keyslots"`
	}
	if err := json.Unmarshal([]byte(dump), &meta); err != nil {
		return nil, err
	}
	var slots []int
	for k := range meta.Keyslots {
		if n, err := strconv.Atoi(k); err == nil {
			slots = append(slots, n)
		}
	}
	return slots, nil
}

var slotRe = regexp.MustCompile(`Key slot (\d+) unlocked`)

// passSlot — какой слот открывает секрет pass.
func passSlot(archive string, pass []byte) (int, error) {
	out, err := cryptsetup(pass, nil, "open", "--test-passphrase", "--verbose", "--key-file=/dev/fd/3", archive)
	if err != nil {
		return -1, err
	}
	m := slotRe.FindStringSubmatch(out)
	if m == nil {
		return -1, errSlotUnseen
	}
	return strconv.Atoi(m[1])
}

// changePass — новый пароль вместо старого (тот же слот или новый —
// решает cryptsetup).
func changePass(archive string, old, pass []byte) error {
	if looksLikeKey(old) {
		return errKeyAsPass
	}
	if looksLikeKey(pass) {
		return errPassIsKey
	}
	if bytes.Equal(old, pass) {
		return errSamePass
	}
	args := append([]string{"luksChangeKey", "--batch-mode"}, pbkdfPass...)
	_, err := cryptsetup(old, pass, append(args, "--key-file=/dev/fd/3", archive, "-")...)
	return err
}

// addRecoveryKey — новый ключ восстановления; пароль pass подтверждает.
// Ключ уже есть — errKeyExists.
func addRecoveryKey(archive string, pass []byte) ([]byte, error) {
	if looksLikeKey(pass) {
		return nil, errKeyAsPass
	}
	slots, err := keySlots(archive)
	if err != nil {
		return nil, err
	}
	if len(slots) > 1 {
		return nil, errKeyExists
	}
	key, err := newRecoveryKey()
	if err != nil {
		return nil, err
	}
	args := append([]string{"luksAddKey", "--batch-mode"}, pbkdfKey...)
	if _, err := cryptsetup(pass, key, append(args, "--key-file=/dev/fd/3", archive, "-")...); err != nil {
		clear(key)
		return nil, err
	}
	return key, nil
}

// removeRecoveryKey — убрать все слоты, кроме слота пароля pass.
func removeRecoveryKey(archive string, pass []byte) error {
	if looksLikeKey(pass) {
		return errKeyAsPass
	}
	keep, err := passSlot(archive, pass)
	if err != nil {
		return err
	}
	slots, err := keySlots(archive)
	if err != nil {
		return err
	}
	if len(slots) < 2 {
		return errNoKey
	}
	for _, s := range slots {
		if s == keep {
			continue
		}
		if _, err := cryptsetup(pass, nil, "luksKillSlot", "--batch-mode", "--key-file=/dev/fd/3",
			archive, strconv.Itoa(s)); err != nil {
			return err
		}
	}
	return nil
}

// isLuks — файл — заголовок LUKS.
func isLuks(path string) bool {
	_, err := cryptsetup(nil, nil, "isLuks", path)
	return err == nil
}
