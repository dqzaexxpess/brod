//go:build windows

package api

import "golang.org/x/sys/windows/svc"

// runningAsService сообщает, запущен ли демон службой Windows. Ошибку определения считаем «не служба»: ложное
// предупреждение лучше молчаливого нерабочего туннеля.
var runningAsService = func() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}
