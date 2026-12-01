package main

import (
	"fmt"
	"log"
	"os"
)

// fatal завершает демон при ошибке запуска. Кроме журнала в stderr ещё сообщает о причине пользователю, если stderr негде увидеть: brodd.exe на
// Windows собран как оконное приложение без консоли, и запуск из zip под пользователем, у которого нет доступа к каталогу состояния, раньше
// просто молча не стартовал (приёмка Windows №12, случай б1). См. announceStartupFailure.
func fatal(err error) { fatalf("%v", err) }

func fatalf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Print(msg)
	announceStartupFailure(msg)
	os.Exit(1)
}
