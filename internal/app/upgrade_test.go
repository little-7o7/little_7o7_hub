package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/little-7o7/little_7o7_hub/internal/config"
	"github.com/little-7o7/little_7o7_hub/internal/fileseal"
)

// Старые файлы L7-F-1 переводятся на L7-F-2 (с ML-KEM), только пока окно «Файлы» открыто паролем копий.
func TestUpgradeOld(t *testing.T) {
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	_, lock := lockJSON(t)
	old := lock
	old.KEM = nil // прежний хаб: ключ без ML-KEM
	oj, _ := json.Marshal(old)
	f := &fakeHub{
		copy: sample(t), day: "2026-12-17", version: "1", sources: `{}`,
		projects: `{"lock":` + string(oj) + `,"projects":[{"slug":"sarpo","folder":"Sarpo Business","copy":false,"ok":true,"businesses":[{"id":7,"slug":"sarpotextile","name":"Sarpo Textile","kind":"shop","full":true,"ver":"v1","files":[{"key":"state","folder":"Excel","name":"Магазин.xlsx","refresh":false}]}]}]}`,
		answers:  map[string]string{"sarpo/excel?b=7&f=state": "excel-данные", "sarpo/items?arch=1&b=7": `{"groups":[]}`},
	}
	a, disk := newApp(t, f, &now)
	ctx := context.Background()
	a.tick(ctx)
	if err := a.SyncFiles(ctx); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(disk, "Little Hub", "Sarpo Business", "sarpotextile", "Excel", "Магазин.xlsx"+fileseal.Ext)
	v1, _ := os.ReadFile(path)
	if !bytes.HasPrefix(v1, []byte("L7-F-1\n")) {
		t.Fatal("ожидали L7-F-1")
	}
	// Хаб прислал ключ с ML-KEM — без пароля старое не трогаем.
	if err := a.Cfg.Update(func(x *config.Config) { x.Lock = &lock }); err != nil {
		t.Fatal(err)
	}
	a.upgradeOld()
	if b, _ := os.ReadFile(path); !bytes.Equal(b, v1) {
		t.Fatal("переписан без пароля")
	}
	if err := a.Unlock(copyPass); err != nil {
		t.Fatal(err)
	}
	a.upgradeOld()
	b, _ := os.ReadFile(path)
	if !bytes.HasPrefix(b, []byte("L7-F-2\n")) {
		t.Fatal("не переведён на L7-F-2")
	}
	if got, err := fileseal.Open(b, &fileseal.Keys{Password: copyPass}); err != nil || string(got) != "excel-данные" {
		t.Fatal("после перевода не открылся", err)
	}
	// Тем же паролем второй раз не обходим.
	_ = os.WriteFile(path, v1, 0o644)
	a.upgradeOld()
	if b, _ := os.ReadFile(path); !bytes.Equal(b, v1) {
		t.Fatal("обошли второй раз")
	}
}
