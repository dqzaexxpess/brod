package main

import (
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"brod/killswitch"
	"brod/supervisor"
)

// newKillswitch — киллсвитч платформы: на Windows фильтры WFP. Включается настройкой killswitch.enabled (по умолчанию выключен).
func newKillswitch() supervisor.Killswitch { return &killswitch.WFP{} }

// newKillswitchTool — правила для разовых команд и подсказка, как снять их вручную. brodd.exe собран как оконное приложение и в консоль
// не пишет, поэтому для консоли есть та же команда в brodctl.
func newKillswitchTool() (ksTool, string) {
	return &killswitch.WFP{}, "вручную (консоль администратора): brodctl killswitch release; в крайнем случае — перезагрузка"
}

// systemDNSByEngine: DNS интерфейса туннеля задаёт сам движок (sing-tun, `auto_route`).
func systemDNSByEngine() bool { return true }

// announceStartupFailure: служба пишет в журнал событий сама; у запущенного вручную демона (zip без службы) нет консоли, поэтому причина
// записывается в файл в профиле пользователя (каталог состояния может быть недоступен именно из-за прав) и показывается окном сообщения.
func announceStartupFailure(msg string) {
	if ok, err := svc.IsWindowsService(); err == nil && ok {
		return
	}
	text := "Brod не запустился:\n\n" + msg + "\n\nЕсли Brod установлен как служба, откройте приложение Brod: демон уже работает. Запуск brodd.exe вручную нужен только без установки."
	if dir, err := os.UserCacheDir(); err == nil {
		dir = filepath.Join(dir, "Brod")
		if os.MkdirAll(dir, 0o700) == nil {
			_ = os.WriteFile(filepath.Join(dir, "brodd-start-error.txt"), []byte(time.Now().Format(time.RFC3339)+"\n"+msg+"\n"), 0o600)
		}
	}
	title, _ := windows.UTF16PtrFromString("Brod")
	body, _ := windows.UTF16PtrFromString(text)
	// окно модальное: у процесса без интерактивного рабочего стола (задача планировщика, не служба) оно никогда не закрылось бы, а brodd.lock остался бы
	// занятым. Ждём нажатия не дольше минуты, затем завершаемся в любом случае (файл с причиной уже записан выше)
	done := make(chan struct{})
	go func() {
		_, _ = windows.MessageBox(0, body, title, windows.MB_OK|windows.MB_ICONERROR)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Minute):
	}
}
