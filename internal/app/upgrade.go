package app

import (
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/little-7o7/little_7o7_hub/internal/disks"
	"github.com/little-7o7/little_7o7_hub/internal/fileseal"
)

// upgradeOld — пока окно «Файлы» открыто паролем копий, файлы L7-F-1 (только X25519) переписать в L7-F-2 (X25519 +
// ML-KEM-1024): программа пароля не знает, без него старый файл не прочитать (владелец 2026-12-17: «sdelay vse v
// novom shifrovanii»). Раскладка файлов в это время не идёт (filesBusy); тем же паролем второй раз не обходим.
func (a *App) upgradeOld() {
	keys := a.keysNow()
	cfg := a.Cfg.Get()
	if keys == nil || cfg.Lock == nil || len(cfg.Lock.KEM) == 0 {
		return
	}
	a.mu.Lock()
	if a.filesBusy || a.upgraded == keys {
		a.mu.Unlock()
		return
	}
	a.filesBusy = true
	a.mu.Unlock()
	n, bad := 0, 0
	defer func() {
		a.mu.Lock()
		a.filesBusy = false
		if bad == 0 {
			a.upgraded = keys // не удалось (файл занят) — ещё раз через 5 минут, пока пароль помним
		}
		a.mu.Unlock()
	}()
	_, active, err := disks.Check(cfg.Disks, a.Space)
	if err != nil {
		return
	}
	_ = filepath.WalkDir(disks.Root(active), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), fileseal.Ext) {
			return nil
		}
		switch ok, err := fileseal.Upgrade(p, keys, *cfg.Lock); {
		case err != nil:
			bad++
		case ok:
			n++
		}
		return nil
	})
	if n+bad > 0 {
		a.Logf(bad > 0, "Старые файлы переведены на новое шифрование (квантово-устойчивое): %d, не удалось: %d", n, bad)
	}
}
