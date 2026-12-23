package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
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
// пароля. Слоты, занятые жетонами (tokens: FIDO2, TPM — systemd-cryptenroll),
// не наши: их не видно и они не удаляются.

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

const (
	errKeyAsPass  = plain("that is the recovery key · enter the password")
	errKeyExists  = plain("recovery key already exists")
	errNoKey      = plain("no recovery key")
	errSamePass   = plain("same as the current password")
	errPassIsKey  = plain("password can't look like a recovery key")
	errSlotUnseen = plain("can't tell which key slot is the password")
)

// newRecoveryKey — случайный ключ «XXXX-XXXX-…».
func newRecoveryKey() ([]byte, error) {
	raw := make([]byte, KeyGroup*KeyGroups)
	defer clear(raw)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	for i, b := range raw {
		raw[i] = crockford[int(b)%len(crockford)] // 256 делится на 32: без перекоса
	}
	return dashed(raw), nil
}

// dashed — знаки ключа группами через дефис.
func dashed(chars []byte) []byte {
	key := make([]byte, 0, KeyGroups*(KeyGroup+1))
	for i, c := range chars {
		if i > 0 && i%KeyGroup == 0 {
			key = append(key, '-')
		}
		key = append(key, c)
	}
	return key
}

// recoveryForm — набранное как ключ восстановления в точной записи:
// строчные — заглавными, O — 0, I и L — 1, пробелы и дефисы — как угодно.
// Не похоже на ключ — nil. Промежуточное затирается.
func recoveryForm(in []byte) []byte {
	chars := make([]byte, 0, KeyGroup*KeyGroups)
	defer func() { clear(chars[:cap(chars)]) }()
	for _, c := range in {
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		switch c {
		case '-', ' ':
			continue
		case 'O':
			c = '0'
		case 'I', 'L':
			c = '1'
		}
		if strings.IndexByte(crockford, c) < 0 || len(chars) == cap(chars) {
			return nil
		}
		chars = append(chars, c)
	}
	if len(chars) < cap(chars) {
		return nil
	}
	return dashed(chars)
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
	cmd := command(context.Background(), binCryptsetup, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	feed := func(secret []byte) (*os.File, error) {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		defer w.Close()
		if _, err := w.Write(secret); err != nil { // не больше PassLimit знаков: в буфер трубы влезает
			r.Close()
			return nil, err
		}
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
		return out.String(), fmt.Errorf("cryptsetup: %s", complaint(&errb, err))
	}
	return out.String(), err
}

// complaint — что сказала упавшая программа: первая строка её stderr, а
// промолчала — как она упала.
func complaint(stderr *bytes.Buffer, err error) string {
	if l := firstLine(strings.TrimSpace(stderr.String())); l != "" {
		return l
	}
	return err.Error()
}

// keySlots — занятые слоты ключей (из заголовка, без секретов), кроме слотов
// жетонов.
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
		Tokens   map[string]struct {
			Keyslots []string `json:"keyslots"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal([]byte(dump), &meta); err != nil {
		return nil, err
	}
	for _, t := range meta.Tokens {
		for _, k := range t.Keyslots {
			delete(meta.Keyslots, k)
		}
	}
	var slots []int
	for k := range meta.Keyslots {
		if n, err := strconv.Atoi(k); err == nil {
			slots = append(slots, n)
		}
	}
	slices.Sort(slots)
	return slots, nil
}

var slotRe = regexp.MustCompile(`Key slot (\d+) unlocked`)

// passSlot — какой слот открывает секрет pass.
func passSlot(archive string, pass []byte) (int, error) {
	test := []string{"open", "--test-passphrase", "--verbose", "--key-file=/dev/fd/3", archive}
	out, err := cryptsetup(pass, nil, test...)
	if err != nil {
		return -1, err
	}
	if m := slotRe.FindStringSubmatch(out); m != nil {
		return strconv.Atoi(m[1])
	}
	// cryptsetup сказал это другими словами — спросить про каждый слот.
	slots, err := keySlots(archive)
	if err != nil {
		return -1, err
	}
	for _, n := range slots {
		if _, err := cryptsetup(pass, nil, append(test, "--key-slot", strconv.Itoa(n))...); err == nil {
			return n, nil
		}
	}
	return -1, errSlotUnseen
}

// notTheKey — набран пароль, а не ключ восстановления (errKeyAsPass). Пароль
// бывает и похож на ключ — 32 знака из менеджера паролей, — поэтому решает
// заголовок: в слоте ключ лежит только в точной записи, и к нему всегда есть
// второй слот — пароля.
func notTheKey(archive string, pass []byte) error {
	key := recoveryForm(pass)
	if key == nil {
		return nil
	}
	defer clear(key)
	if bytes.Equal(key, pass) {
		slots, err := keySlots(archive)
		if err == nil && len(slots) > 1 {
			err = errKeyAsPass
		}
		return err
	}
	if _, err := passSlot(archive, pass); !errors.Is(err, errWrongPass) {
		return err // открывает как набрано — это пароль
	}
	if _, err := passSlot(archive, key); err == nil {
		return errKeyAsPass
	}
	return errWrongPass
}

// changePass — новый пароль вместо старого (тот же слот или новый —
// решает cryptsetup).
func changePass(archive string, old, pass []byte) error {
	if looksLikeKey(pass) {
		return errPassIsKey
	}
	if bytes.Equal(old, pass) {
		return errSamePass
	}
	if err := notTheKey(archive, old); err != nil {
		return err
	}
	args := append([]string{"luksChangeKey", "--batch-mode"}, pbkdfPass...)
	_, err := cryptsetup(old, pass, append(args, "--key-file=/dev/fd/3", archive, "-")...)
	return err
}

// addRecoveryKey — новый ключ восстановления; пароль pass подтверждает.
// Ключ уже есть — errKeyExists.
func addRecoveryKey(archive string, pass []byte) ([]byte, error) {
	if err := notTheKey(archive, pass); err != nil {
		return nil, err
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
	if err := notTheKey(archive, pass); err != nil {
		return err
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
	if !slices.Contains(slots, keep) {
		return errSlotUnseen // открыл слот жетона: какой из остальных — пароль, не видно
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
