package fileseal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Образец: тот же ключ выводит хаб (little_7o7/tests/file-seal.test.ts) — пароль, соль 00…0f, 1000 повторов.
const samplePub = "a9f9d47038769d205c38f4b33a36844aad74787c08c0192e9cdc39599c9ab132"

// sampleKEM — SHA-256 открытого ML-KEM-1024 того же образца (хаб считает тот же).
const sampleKEM = "b021706bb68425d4464ed84f4b4b9602a60ee7a4ce5def1704ef0ab60ff8f01b"

func sample(t *testing.T) Lock {
	t.Helper()
	salt, _ := hex.DecodeString("000102030405060708090a0b0c0d0e0f")
	l, err := LockOf("пароль-копий-2026", salt, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// v1 — тот же ключ без ML-KEM (прежний хаб): файлы L7-F-1.
func v1(t *testing.T) Lock {
	l := sample(t)
	l.KEM = nil
	return l
}

func TestSamePubAsHub(t *testing.T) {
	l := sample(t)
	kem := sha256.Sum256(l.KEM)
	if hex.EncodeToString(l.Pub) != samplePub || l.Valid() != nil || l.Tag() != samplePub[:12]+"-2" || v1(t).Tag() != samplePub[:12] {
		t.Fatal(hex.EncodeToString(l.Pub), l.Tag())
	}
	if len(l.KEM) != 1568 || hex.EncodeToString(kem[:]) != sampleKEM {
		t.Fatal("ML-KEM", len(l.KEM), hex.EncodeToString(kem[:]))
	}
}

func TestRoundTrip(t *testing.T) {
	for _, l := range []Lock{v1(t), sample(t)} {
		roundTrip(t, l)
	}
}

func roundTrip(t *testing.T, l Lock) {
	keys := &Keys{Password: "пароль-копий-2026"}
	for _, n := range []int{0, 1, 100, Chunk - 1, Chunk, Chunk + 1, 3*Chunk + 7, 2 * Chunk} {
		data := bytes.Repeat([]byte{byte(n)}, n)
		for i := range data {
			data[i] = byte(i * 7)
		}
		b, err := Bytes(data, l)
		if err != nil {
			t.Fatal(err)
		}
		want := magic
		if len(l.KEM) > 0 {
			want = magic2
		}
		if int64(len(b)) != l.Size(int64(n)) || !IsSealed(b) || !bytes.HasPrefix(b, []byte(want)) {
			t.Fatal("размер", n, len(b), l.Size(int64(n)))
		}
		got, err := Open(b, keys)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatal("не открылся", n, err)
		}
		// Читаем маленькими кусками — то же самое.
		r, _ := NewReader(bytes.NewReader(b), keys)
		var out bytes.Buffer
		buf := make([]byte, 999)
		for {
			k, err := r.Read(buf)
			out.Write(buf[:k])
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(out.Bytes(), data) {
			t.Fatal("по кускам", n)
		}
	}
}

func TestStreamWriterSmallWrites(t *testing.T) {
	l := sample(t)
	var b bytes.Buffer
	w, err := NewWriter(&b, l)
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 2*Chunk+5)
	for i := range data {
		data[i] = byte(i)
	}
	for i := 0; i < len(data); i += 1000 {
		_, _ = w.Write(data[i:min(i+1000, len(data))])
	}
	if err := w.Close(); err != nil || w.Close() != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Fatal("запись после Close")
	}
	got, err := Open(b.Bytes(), &Keys{Password: "пароль-копий-2026"})
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal(err)
	}
}

func TestDamagedAndWrongPassword(t *testing.T) {
	for _, l := range []Lock{v1(t), sample(t)} {
		damaged(t, l)
	}
}

func damaged(t *testing.T, l Lock) {
	h := l.headLen()
	data := make([]byte, 2*Chunk+10)
	b, _ := Bytes(data, l)
	keys := &Keys{Password: "пароль-копий-2026"}
	if _, err := Open(b, &Keys{Password: "не тот пароль"}); !errors.Is(err, ErrPassword) {
		t.Fatal("чужой пароль", err)
	}
	// Обрезан по границе куска: первые два куска (не «последние») — не откроется.
	cut := b[:h+2*(Chunk+tagSize)]
	if _, err := Open(cut, keys); !errors.Is(err, ErrDamaged) {
		t.Fatal("обрезанный", err)
	}
	// Испорчен байт в середине.
	bad := append([]byte(nil), b...)
	bad[h+Chunk+50] ^= 1
	if _, err := Open(bad, keys); !errors.Is(err, ErrDamaged) {
		t.Fatal("испорченный", err)
	}
	// Подменён заголовок (повторы) — проверка куска не сходится.
	bad = append([]byte(nil), b...)
	bad[h-1] ^= 1
	if _, err := Open(bad, keys); err == nil {
		t.Fatal("подменённый ключ файла")
	}
	// Куски переставлены.
	sw := append([]byte(nil), b[:h]...)
	sw = append(sw, b[h+Chunk+tagSize:h+2*(Chunk+tagSize)]...)
	sw = append(sw, b[h:h+Chunk+tagSize]...)
	sw = append(sw, b[h+2*(Chunk+tagSize):]...)
	if _, err := Open(sw, keys); !errors.Is(err, ErrDamaged) {
		t.Fatal("переставленные", err)
	}
	// Хвост после последнего куска не прочитается как часть файла: пустой лишний кусок — ошибка.
	if _, err := Open(append(append([]byte(nil), b...), make([]byte, 3)...), keys); err == nil {
		t.Fatal("лишний хвост")
	}
	for _, x := range [][]byte{nil, []byte("L7-DB-1\n"), b[:h-1], b[:h]} {
		if _, err := Open(x, keys); err == nil {
			t.Fatal("не файл", len(x))
		}
	}
	if _, err := Head([]byte("xx")); !errors.Is(err, ErrNotSealed) {
		t.Fatal(err)
	}
	if (Lock{}).Valid() == nil || (Lock{Pub: make([]byte, 32), Salt: make([]byte, 16), Iter: 10}).Valid() == nil {
		t.Fatal("неверный ключ принят")
	}
	if _, err := NewWriter(io.Discard, Lock{}); err == nil {
		t.Fatal("писать без ключа")
	}
	if _, err := Private("x", []byte("short"), 1000); err == nil {
		t.Fatal("короткая соль")
	}
	// Прежний пароль копий: файл открывается им, ключ помним.
	other, _ := LockOf("старый-пароль-копий", l.Salt, 1000)
	ob, _ := Bytes([]byte("old"), other)
	old := &Keys{Password: "старый-пароль-копий"}
	for i := 0; i < 2; i++ {
		if got, err := Open(ob, old); err != nil || string(got) != "old" {
			t.Fatal(err)
		}
	}
	if len(old.m) != 1 {
		t.Fatal("ключ не запомнен")
	}
}

func TestUpgrade(t *testing.T) {
	dir := t.TempDir()
	keys := &Keys{Password: "пароль-копий-2026"}
	data := bytes.Repeat([]byte("чек "), Chunk/2)
	old, _ := Bytes(data, v1(t))
	path := filepath.Join(dir, "Чек.jpg.l7")
	if err := os.WriteFile(path, old, 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	_ = os.Chtimes(path, at, at)
	// Без ML-KEM у ключа — переписывать не во что.
	if ok, err := Upgrade(path, keys, v1(t)); ok || err != nil {
		t.Fatal("без ML-KEM", ok, err)
	}
	if ok, err := Upgrade(path, keys, sample(t)); !ok || err != nil {
		t.Fatal("не переписан", err)
	}
	b, _ := os.ReadFile(path)
	if !bytes.HasPrefix(b, []byte(magic2)) {
		t.Fatal("остался L7-F-1")
	}
	if got, err := Open(b, keys); err != nil || !bytes.Equal(got, data) {
		t.Fatal("после перезаписи не открылся", err)
	}
	if st, _ := os.Stat(path); !st.ModTime().Equal(at) {
		t.Fatal("время записи", st.ModTime())
	}
	// Второй раз — уже L7-F-2; временных файлов не осталось.
	if ok, err := Upgrade(path, keys, sample(t)); ok || err != nil {
		t.Fatal("второй раз", ok, err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Fatal("лишние файлы", len(es))
	}
	// Файл под другим паролем копий не трогаем; пароль не тот — ошибка, файл цел.
	other, _ := LockOf("старый-пароль-копий", v1(t).Salt, 1000)
	other.KEM = nil
	ob, _ := Bytes([]byte("old"), other)
	op := filepath.Join(dir, "старый.xlsx.l7")
	_ = os.WriteFile(op, ob, 0o644)
	if ok, err := Upgrade(op, keys, sample(t)); ok || err != nil {
		t.Fatal("чужой пароль копий", ok, err)
	}
	_ = os.WriteFile(path, old, 0o644)
	if ok, err := Upgrade(path, &Keys{Password: "не тот"}, sample(t)); ok || !errors.Is(err, ErrPassword) {
		t.Fatal("не тот пароль", ok, err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, old) {
		t.Fatal("файл испорчен")
	}
}

func TestBadKEM(t *testing.T) {
	l := sample(t)
	l.KEM = l.KEM[:100]
	if l.Valid() == nil {
		t.Fatal("короткий ML-KEM принят")
	}
	if _, err := NewWriter(io.Discard, l); err == nil {
		t.Fatal("писать с неверным ML-KEM")
	}
}
