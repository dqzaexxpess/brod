package core

import "log"

// warnFlag пишет в журнал сбой записи флага узла (закреплён, избранный): без флага собственный сервер выглядит обычным и пропадает из верха списка.
func warnFlag(err error) {
	if err != nil {
		log.Printf("флаг узла не записан: %v", err)
	}
}
