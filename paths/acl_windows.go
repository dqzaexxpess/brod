package paths

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func currentSID() string {
	if u, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil {
		return u.User.Sid.String()
	}
	return ""
}

func runIcacls(args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "icacls.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("icacls %s: %w: %.200s", args[0], err, out)
	}
	return nil
}

// HardenFile закрывает файл (аккаунт WARP, база, токены) для остальных локальных пользователей: доступ только у SYSTEM, администраторов
// и учётной записи процесса. Сначала сбрасываются явные записи (чужой SID после запуска из zip), затем наследование отключается и
// выдаются права. Приложение Brod.exe эти файлы не читает, а ходит к демону через сокет в подкаталоге run.
func HardenFile(path string) error {
	if err := runIcacls(PrivateFileResetArgs(path)); err != nil {
		return err
	}
	return runIcacls(PrivateFileArgs(path, currentSID()))
}

// HardenDir закрывает каталог состояния: новые файлы и подкаталоги наследуют доступ только у SYSTEM, администраторов и процесса.
func HardenDir(path string) error { return runIcacls(PrivateDirArgs(path, currentSID())) }

// PruneDirGrants снимает с каталога лишние наследуемые разрешающие записи чужих SID (см. StaleGrants); возвращает число снятых SID.
// Вызывается после HardenDir. Сбой чтения или разбора ACL — ошибка и никаких изменений.
func PruneDirGrants(path string) (int, error) {
	tmp, err := os.MkdirTemp("", "brod-acl-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	save := filepath.Join(tmp, "acl.sddl")
	if err := runIcacls([]string{path, "/save", save}); err != nil {
		return 0, err
	}
	b, err := os.ReadFile(save)
	if err != nil {
		return 0, err
	}
	aces, ok := ParseDACL(DecodeSave(b))
	if !ok {
		return 0, fmt.Errorf("DACL каталога не разобран, записи оставлены")
	}
	remove, restore := StaleGrants(aces, currentSID())
	for i, sid := range remove {
		if err := runIcacls([]string{path, "/remove:g", "*" + sid}); err != nil {
			return i, err
		}
	}
	for _, sid := range restore {
		if err := runIcacls([]string{path, "/grant", "*" + sid + ":(RX)"}); err != nil {
			return len(remove), err
		}
	}
	return len(remove), nil
}
