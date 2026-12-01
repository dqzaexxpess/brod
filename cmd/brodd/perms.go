package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"

	"brod/paths"
)

// tightenStateFiles приводит обычные файлы каталога состояния к 0600. Часть файлов создают не мы: fakeip.db — движок,
// app-timing.log — приложение; они появляются с правами по umask (0664). Каталог закрыт 0700, наружу это не видно, но права
// должны быть едины. Вызывается при запуске: файлы, созданные во время работы, исправятся при следующем. На Windows — ACL через icacls: каталог закрывается отдельно (paths.HardenDir, в main до создания run), здесь файлы с /reset (paths.HardenFile) — снимает чужие явные SID; кроме признака киллсвитча, который читает приложение.
func tightenStateFiles(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if runtime.GOOS == "windows" {
			// ACL: только SYSTEM, администраторы и учётная запись службы (старые установки наследовали чтение для «Users» от %ProgramData%)
			if !paths.SkipHarden(e.Name()) {
				if err := paths.HardenFile(p); err != nil {
					log.Printf("права на файл состояния: %v", err)
				}
			}
			continue
		}
		if st, err := os.Stat(p); err == nil && st.Mode().Perm()&0o077 != 0 {
			_ = os.Chmod(p, 0o600)
		}
	}
}
