package api

// Utf8TextForTest открывает utf8Text тестам из внешнего пакета api_test.
func Utf8TextForTest(s string) string { return utf8Text(s) }

// SetRunningAsServiceForTest подменяет определение «запущен службой Windows»; возвращает функцию отката.
func SetRunningAsServiceForTest(v bool) (restore func()) {
	old := runningAsService
	runningAsService = func() bool { return v }
	return func() { runningAsService = old }
}
